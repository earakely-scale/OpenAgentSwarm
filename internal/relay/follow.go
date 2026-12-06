package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A relay takes a swarm up at a later tenure (docs/rules-5/relay-replacement.md) from the relay before it: every relay
// signs, per swarm, a follow note of what it follows (the tenure, its host and log, the newest tick it verified, the
// witness rule, the standbys, the next tenure's decision, and the relays that tick's policy names), and serves it with
// the notes it took the swarm up from itself, its pedigree. A new relay checks the pedigree from the genesis's relay
// on, each note signed by a relay the note before it names, the last naming this relay, and then follows as the
// relay before it would: it takes over that relay's decision of the next tenure, if any. Named only as the backup
// (or as a voted next relay the takeover hasn't applied, while that relay is lost), it takes the swarm up as the
// replacement relay: it decides only an exit that names it, the relay replacement the quorum signs.

// FollowHeader starts a follow note's text.
const FollowHeader = "oas-relay-follow/v1"

// MaxPedigree bounds how many relays a swarm may have had before a relay takes it up, and MaxFollowNote one note's
// size: a bootstrap carries the pedigree and the last relay's note.
const (
	MaxPedigree   = 32
	MaxFollowNote = 16 << 10
)

// ErrNeedBootstrap refuses a post to a swarm whose genesis names another relay, when the relay holds nothing of the
// swarm and the post carries no bootstrap (HTTP 409): send the follow note of the relay before, with its pedigree.
var ErrNeedBootstrap = errors.New("the relay hasn't taken this swarm up yet: send the follow note of the relay before")

// Bootstrap is what takes a relay to a swarm at a later tenure: follow notes from the genesis's relay to the relay
// before this one, oldest first, each signed by a relay the note before it names.
type Bootstrap struct {
	Notes []string `json:"notes"`
}

// Follow is a relay's follow note for a swarm and the notes it took the swarm up from.
type Follow struct {
	Note     string   `json:"note"`
	Pedigree []string `json:"pedigree,omitempty"`
}

// Bootstrap is the bootstrap a relay after this one takes the swarm up from.
func (f Follow) Bootstrap() *Bootstrap {
	return &Bootstrap{Notes: append(append([]string{}, f.Pedigree...), f.Note)}
}

// relayRef names a relay as a policy does.
type relayRef struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	VKey string `json:"vkey"`
}

// policyRelays are the relays a policy names: the relay, a voted change waiting for the next takeover, and the backup.
type policyRelays struct {
	Relay  *relayRef `json:"relay,omitempty"`
	Next   *relayRef `json:"next_relay,omitempty"`
	Backup *relayRef `json:"backup_relay,omitempty"`
}

// names says how p names vkey: as the relay or a voted next relay ("relay"), only as the replacement ("backup"), or not
// at all (""). A next relay that is empty (a voted removal) names nothing.
func (p policyRelays) names(vkey string) string {
	switch {
	case p.Relay != nil && p.Relay.VKey == vkey, p.Next != nil && p.Next.VKey == vkey && vkey != "":
		return "relay"
	case p.Backup != nil && p.Backup.VKey == vkey:
		return "backup"
	}
	return ""
}

// vkeys are the relays p names, any of which may sign the next note of a pedigree.
func (p policyRelays) vkeys() []string {
	var out []string
	for _, r := range []*relayRef{p.Relay, p.Next, p.Backup} {
		if r != nil && r.VKey != "" {
			out = append(out, r.VKey)
		}
	}
	return out
}

// followBody is a follow note's content.
type followBody struct {
	Swarm     string       `json:"swarm"`
	Rules     int          `json:"rules"`
	Tenure    int          `json:"tenure"`
	Host      *standby     `json:"host,omitempty"`
	Base      *logBase     `json:"base,omitempty"`
	Origin    string       `json:"origin"`
	Newest    *Anchor      `json:"newest"`
	Witnesses []string     `json:"witnesses,omitempty"`
	Quorum    int          `json:"quorum,omitempty"`
	Standbys  []standby    `json:"standbys,omitempty"`
	Decided   *decision    `json:"decided,omitempty"`
	Skip      *decision    `json:"skip,omitempty"`
	Then      *decision    `json:"then,omitempty"`
	Prior     *prior       `json:"prior,omitempty"`
	Relays    policyRelays `json:"relays"`
}

// named is every relay the note's relay found the swarm's policy naming: at its newest tick, and at the base of the
// next tenure it decided (and of a skip of it, or of the tenure after it), whose takeover applies a voted change waiting
// there.
func (b followBody) named() policyRelays {
	all := []*policyRelays{&b.Relays}
	for _, d := range []*decision{b.Decided, b.Skip, b.Then} {
		if d != nil && d.Relays != nil {
			all = append(all, d.Relays)
		}
	}
	var out policyRelays
	for _, p := range all {
		for _, pair := range []struct{ to, from **relayRef }{{&out.Relay, &p.Relay}, {&out.Next, &p.Next},
			{&out.Backup, &p.Backup}} {
			if *pair.to == nil && *pair.from != nil && (*pair.from).VKey != "" {
				*pair.to = *pair.from
			}
		}
	}
	return out
}

// Follow returns the relay's follow note for a swarm, signed now, with its pedigree; ok is false when the relay hasn't
// verified a checkpoint of the swarm's log.
func (r *Relay) Follow(swarm string) (Follow, bool, error) {
	if !swarmIDRe.MatchString(swarm) {
		return Follow{}, false, errors.New("not a swarm id")
	}
	r.mu.Lock()
	t, err := r.trustLocked(swarm)
	if err != nil || t == nil || t.Origin == "" || t.Newest == nil {
		r.mu.Unlock()
		return Follow{}, false, err
	}
	body := followBody{Swarm: swarm, Rules: t.rules, Tenure: t.Tenure, Host: t.Host, Base: t.Base, Origin: t.Origin,
		Newest: t.Newest, Witnesses: t.Witnesses, Quorum: t.Quorum, Standbys: t.Standbys, Decided: t.Decided,
		Skip: t.Skip, Then: t.Then, Prior: t.Prior, Relays: t.Relays}
	pedigree := append([]string{}, t.Pedigree...)
	r.mu.Unlock()
	canonical, err := proto.Canonical(body)
	if err != nil {
		return Follow{}, false, err
	}
	signed, err := r.signer.SignNote(FollowHeader + "\n" + string(canonical) + "\n")
	if err != nil {
		return Follow{}, false, err
	}
	return Follow{Note: string(signed), Pedigree: pedigree}, true, nil
}

// openFollow verifies a follow note under vkey and reads it.
func openFollow(note, vkey string) (followBody, error) {
	var b followBody
	if len(note) > MaxFollowNote {
		return b, errors.New("a follow note is over 16 KiB")
	}
	text, err := tlog.OpenNote([]byte(note), vkey)
	if err != nil {
		return b, err
	}
	body, ok := strings.CutPrefix(text, FollowHeader+"\n")
	if !ok {
		return b, errors.New("not a follow note")
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(body, "\n")), &b); err != nil {
		return b, fmt.Errorf("a follow note's body: %v", err)
	}
	return b, nil
}

// bootstrap checks a bootstrap for a swarm whose genesis g gave: each note signed by a relay the one before names,
// the first by the genesis's relay, and all of this swarm. It returns the trust the last note's relay held, taken over
// with its decision of the next tenure: Inherited, deciding nothing until it follows a tenure of its own, when that note
// names this relay as the relay; else Replacing, deciding only an exit that names it, as a voted next relay or the
// backup, or a relay the post's proof shows named (a vote the note's relay never saw).
func (r *Relay) bootstrap(swarm string, g *trust, b *Bootstrap) (*trust, error) {
	if b == nil || len(b.Notes) == 0 {
		return nil, errors.New("an empty bootstrap")
	}
	if len(b.Notes) > MaxPedigree+1 {
		return nil, fmt.Errorf("a bootstrap of %d notes, past the %d relays a swarm may have had", len(b.Notes),
			MaxPedigree+1)
	}
	var gw genesisWire
	var m proto.Message
	json.Unmarshal(g.Genesis, &m)
	if a, ok := m.Action(); ok {
		a.Decode(&gw)
	}
	if gw.Policy.Relay == nil || gw.Policy.Relay.VKey == "" {
		return nil, errors.New("the swarm's genesis names no relay to start a pedigree from")
	}
	signers := []string{gw.Policy.Relay.VKey}
	var body followBody
	mine := -1
	for i, note := range b.Notes {
		var err error
		opened := false
		for _, vkey := range signers {
			if body, err = openFollow(note, vkey); err == nil {
				opened = true
				if vkey == r.VKey() {
					mine = max(mine, body.Tenure)
				}
				break
			}
		}
		switch {
		case !opened:
			return nil, fmt.Errorf("follow note %d isn't signed by a relay the one before names: %v", i, err)
		case body.Swarm != swarm:
			return nil, fmt.Errorf("follow note %d is of swarm %s", i, body.Swarm)
		case body.Origin == "" || body.Newest == nil:
			return nil, fmt.Errorf("follow note %d is of a relay that verified no checkpoint", i)
		}
		signers = body.named().vkeys()
	}
	// The last note need not name this relay: a vote that named it may have passed after the last tick the note's
	// relay verified, which learns ticks only from posts, and that relay may be lost before a post reached it. The post's
	// own proof then shows it, a checkpoint of the log the note's relay followed, checked under that relay's trust (its
	// host's key, its origin, its witnesses) as that relay would have checked it, whose tick's policy names this relay:
	// verifyProof refuses any other, and the relay keeps the bootstrap only with a post it admitted.
	named := body.named()
	t := &trust{Genesis: g.Genesis, Mapped: true, Origin: body.Origin, Newest: body.Newest, Witnesses: body.Witnesses,
		Quorum: body.Quorum, WitnessURLs: g.WitnessURLs, Standbys: body.Standbys, Tenure: body.Tenure, Host: body.Host,
		Base:   body.Base,
		Relays: body.Relays, Pedigree: append([]string{}, b.Notes...), rules: g.rules, hostKey: g.hostKey,
		members: map[string]seenKey{}}
	if t.Host != nil {
		t.hostKey = t.Host.Key
	}
	// The relay before's decision is taken over either way, so this relay follows the swarm to where that relay
	// would have; it decides nothing more (Inherited), or only a replacement that names it (Replacing). A voted next
	// relay is the replacement relay while the relay that orders the takeover is lost (formal/relay's Rp under
	// "staged"): it decides the replacement the members post it then, and no notice the relay before orders.
	t.Decided, t.Skip, t.Then, t.Prior = body.Decided, body.Skip, body.Then, body.Prior
	t.Inherited = named.Relay != nil && named.Relay.VKey == r.VKey()
	t.Replacing, t.mine = !t.Inherited, mine
	return t, nil
}
