package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
// before this one, oldest first, each signed by a relay the note before it names. Evidence, outside the notes and
// checked on its own, is the first notice of the next tenure in a witnessed history of the deciding relay's mailbox:
// the last note's decision is inherited only when it is that notice, on a swarm whose relays stamp notices (notice.go).
//
// Next is the same of the tenure after that one: a skip of the next tenure's winner, or the tenure after a decided one
// (Then), is inherited only when Next shows it is the first notice of its tenure there.
type Bootstrap struct {
	Notes    []string        `json:"notes"`
	Evidence *NoticeEvidence `json:"evidence,omitempty"`
	Next     *NoticeEvidence `json:"next,omitempty"`
}

// Follow is a relay's follow note for a swarm, the notes it took the swarm up from, and the evidence of its decision of
// the next tenure, once a witnessed checkpoint of the deciding relay's mailbox covers that notice.
// Next is the evidence of its decision of the tenure after that one, a skip or a Then, likewise.
type Follow struct {
	Note     string          `json:"note"`
	Pedigree []string        `json:"pedigree,omitempty"`
	Evidence *NoticeEvidence `json:"evidence,omitempty"`
	Next     *NoticeEvidence `json:"next,omitempty"`
}

// Bootstrap is the bootstrap a relay after this one takes the swarm up from.
func (f Follow) Bootstrap() *Bootstrap {
	return &Bootstrap{Notes: append(append([]string{}, f.Pedigree...), f.Note), Evidence: f.Evidence, Next: f.Next}
}

// FollowView is what a reader of a follow note needs of it to check its decision against the mailbox it read: the
// tenure the note's relay follows, whether its decisions are inherited only on evidence (Firsts), and its decision
// of the next tenure, if any: the notice's id, the relay whose notice it was, and the index it claims in that relay's
// witnessed mailbox (-1 when it claims none).
type FollowView struct {
	Tenure  int
	Origin  string
	Firsts  bool
	Decided string
	By      string
	Claim   int64
}

// ViewFollow verifies a follow note under vkey and reads what FollowView names.
func ViewFollow(note, vkey string) (FollowView, error) {
	b, err := openFollow(note, vkey)
	if err != nil {
		return FollowView{}, err
	}
	v := FollowView{Tenure: b.Tenure, Origin: b.Origin, Firsts: b.Firsts, Claim: -1}
	if d := b.Decided; d != nil {
		v.Decided, v.By = d.Notice, d.By
		if d.Witnessed != nil {
			v.Claim = d.Witnessed.Index
		}
	}
	return v, nil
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
	// Firsts marks a note of a relay that stamps notice ordinals (notice.go): each decision names the relay whose
	// notice made it (By), and a successor inherits one only on the evidence that it is the first notice of its tenure
	// in that relay's witnessed mailbox. A note without it, a relay's before it stamped, is read as before.
	Firsts bool `json:"firsts,omitempty"`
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
		Skip: t.Skip, Then: t.Then, Prior: t.Prior, Relays: t.Relays, Firsts: t.stamps()}
	var evidence, next *NoticeEvidence
	if body.Firsts {
		body.Decided, evidence = r.claimLocked(swarm, t)
		next = r.nextLocked(swarm, t)
	}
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
	return Follow{Note: string(signed), Pedigree: pedigree, Evidence: evidence, Next: next}, true, nil
}

// nextOf is the trust's decision of the tenure after its decision of the next: a skip of that decision's winner, or
// the first notice of the tenure after it (Then), or nil.
func (t *trust) nextOf() *decision {
	d := t.Decided
	switch {
	case d == nil:
		return nil
	case t.Skip != nil:
		return t.Skip
	case t.Then != nil && t.Then.Tenure == d.Tenure+1:
		return t.Then
	}
	return nil
}

// nextLocked is the evidence of the decision nextOf names: for the relay's own, once a checkpoint of its mailbox the
// witness quorum cosigned covers that notice and its receipt makes it the first notice of its tenure; for one taken
// over from another relay's note, the evidence it was taken over with. Call with r.mu held.
func (r *Relay) nextLocked(swarm string, t *trust) *NoticeEvidence {
	n := t.nextOf()
	if n == nil {
		return nil
	}
	b, err := r.box(swarm)
	at, held := b.lookup(n.Notice)
	if err != nil || n.By != r.VKey() || !held {
		if e := t.NextEvidence; e != nil && n.By != "" && e.Relay == n.By && receiptID(e) == n.Notice {
			return e
		}
		return nil
	}
	rec, err := OpenReceipt(b.entries[at].Receipt, r.VKey())
	if err != nil || rec.Notice == nil || rec.Notice.Tenure != n.Tenure || rec.Notice.K != 0 {
		return nil
	}
	cp, size := r.witnessedLocked(swarm, t, b)
	if cp == nil || at >= size {
		return nil
	}
	e, err := evidenceOf(b, r.VKey(), at, cp, size)
	if err != nil {
		return nil
	}
	return e
}

// claimLocked is the decision of the next tenure as a follow note names it, and its evidence. The relay's own decision
// names it (By), and once a checkpoint of its mailbox the witness quorum cosigned covers the notice, and the notice's
// receipt makes it the first of its tenure there, claims that place (Witnessed) beside the evidence; a relay never
// claims a notice another of its tenure came before. A decision taken over from another relay's note carries that
// note's claim, and the evidence it was taken over with. Call with r.mu held.
func (r *Relay) claimLocked(swarm string, t *trust) (*decision, *NoticeEvidence) {
	d := t.Decided
	if d == nil {
		return nil, nil
	}
	out := *d
	b, err := r.box(swarm)
	at, own := b.lookup(d.Notice)
	if err != nil || d.By != "" && d.By != r.VKey() || !own {
		if e := t.Evidence; e != nil && d.By != "" && e.Relay == d.By && receiptID(e) == d.Notice {
			return &out, e
		}
		return &out, nil
	}
	out.By, out.Witnessed = r.VKey(), nil
	rec, err := OpenReceipt(b.entries[at].Receipt, r.VKey())
	if err != nil || rec.Notice == nil || rec.Notice.Tenure != d.Tenure || rec.Notice.K != 0 {
		return &out, nil
	}
	cp, n := r.witnessedLocked(swarm, t, b)
	if cp == nil || at >= n {
		return &out, nil
	}
	e, err := evidenceOf(b, r.VKey(), at, cp, n)
	if err != nil {
		return &out, nil
	}
	out.Witnessed = &noticeClaim{Index: at, Checkpoint: string(cp)}
	return &out, e
}

// witnessedLocked is the newest checkpoint of a swarm's mailbox the witness quorum cosigned, and its size: for a swarm
// whose policy names no witness, one the relay signs of the whole mailbox. Call with r.mu held.
func (r *Relay) witnessedLocked(swarm string, t *trust, b *mailbox) ([]byte, int64) {
	l := r.mailLogLocked(swarm)
	if _, keys, quorum := cosignersLocked(t); len(keys) > 0 && quorum > 0 {
		return l.witnessed, l.size
	}
	n := b.tree.Size()
	root, err := b.tree.Root(n)
	if err != nil {
		return nil, 0
	}
	cp, err := r.signer.Checkpoint(MailboxOrigin(r.VKey(), swarm), n, root)
	if err != nil {
		return nil, 0
	}
	return cp, n
}

// receiptID is the message id an evidence's receipt names, unchecked.
func receiptID(e *NoticeEvidence) string {
	text, _, _ := strings.Cut(e.Receipt, "\n\n")
	f := strings.Split(text, "\n")
	if len(f) < 4 {
		return ""
	}
	return f[3]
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
// the first by the genesis's relay, and all of this swarm. It returns the trust the last note's relay held, taken
// over with its decision of the next tenure: Inherited, deciding nothing until it follows a tenure of its own, when
// that note names this relay as the relay; else Replacing, deciding only an exit that names it, as a voted next relay
// or the backup, or a relay the post's proof shows named (a vote the note's relay never saw).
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
	var anchored []string // the key that signed each note
	mine := -1
	for i, note := range b.Notes {
		var err error
		opened := false
		for _, vkey := range signers {
			if body, err = openFollow(note, vkey); err == nil {
				opened = true
				anchored = append(anchored, vkey)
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
		members: map[string]seenKey{}, Stamps: body.Firsts}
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
	if r.inheritWitnessed(swarm, t, body, b.Notes, anchored, b.Evidence) {
		r.inheritNext(swarm, t, body, anchored, b.Next)
	}
	return t, nil
}

// inheritWitnessed keeps the decision of the next tenure that a note of a relay stamping notices names only when the
// bootstrap's evidence shows it is the first notice of that tenure in a witnessed history of the mailbox of the relay
// whose notice it was (By, a relay that signed a note of the bootstrap): the notice every member acted on. Else the
// decision isn't inherited, nor its skip or the tenure after it; when the evidence is of the note's own relay's
// mailbox and the decision was that relay's own, the witnessed first notice is inherited in its place, as far as the
// notice alone fixes it (builtDecision): the swarm's own order. A note that claims its decision is that first notice
// while the evidence shows another is a lie, kept as a portable proof (Fork with Note).
//
// A note of a relay from before ordinals (no firsts) is read as before, its decision on its word, as is a decision a
// relay took over from such a note (no By), which the note before it in the bootstrap, the one its relay took the swarm
// up from, gave so. Else a relay that stamps could lie on its word by disowning its decision: a note without firsts
// while the evidence shows an ordinal in that relay's own witnessed mailbox is that relay's, its decision its own; and
// a decision with no By that the note before didn't give names no deciding relay the successor can check, and isn't
// inherited.
//
// It says whether it checked the note so, rather than reading it on its word.
func (r *Relay) inheritWitnessed(swarm string, t *trust, body followBody, notes, anchored []string,
	ev *NoticeEvidence) bool {
	d, signer, note := body.Decided, anchored[len(anchored)-1], notes[len(notes)-1]
	var s *shownNotice
	why := "no evidence came with the note"
	if ev != nil {
		got, err := ev.open(swarm, body.Witnesses, body.Quorum)
		switch {
		case !slices.Contains(anchored, ev.Relay):
			why = "its evidence is of a relay that signed no note of the bootstrap"
		case err != nil:
			why = "its evidence: " + err.Error()
		case !got.first(body.Tenure + 1):
			why = fmt.Sprintf("its evidence isn't the first notice of tenure %d", body.Tenure+1)
		default:
			s = got
		}
	}
	stamps := s != nil && ev.Relay == signer
	switch {
	case !body.Firsts && !stamps:
		return false
	case d != nil && d.By == "" && !body.Firsts:
		own := *d
		own.By = signer
		d = &own
		t.Decided = d
	case d != nil && d.By == "" && givenBefore(notes, anchored, d):
		return false
	case d != nil && d.By == "":
		why = "it names no deciding relay, and the note its relay took the swarm up from didn't give it so"
	}
	if d != nil && s != nil && ev.Relay == d.By && s.fixes(d) {
		t.Evidence = ev
		return true
	}
	switch {
	case d != nil && s != nil && s.id == d.Notice:
		why = fmt.Sprintf("the first notice of tenure %d in the witnessed mailbox, %s, doesn't make it", d.Tenure, s.id)
	case d != nil && s != nil:
		why = fmt.Sprintf("the first notice of tenure %d in the witnessed mailbox is %s, not the decision's %s",
			d.Tenure, s.id, d.Notice)
	}
	t.Decided, t.Skip, t.Then, t.Evidence = nil, nil, nil, nil
	if d != nil {
		t.taken = fmt.Sprintf("the note's decision of tenure %d isn't inherited: %s", d.Tenure, why)
	}
	if d != nil && d.By == signer && d.Witnessed != nil && ev != nil && ev.Relay == signer {
		if f := (&Fork{Swarm: swarm, Relay: signer, Checkpoint: ev.Checkpoint, Note: note, Entry: ev}); f.Check() == nil {
			t.lie = f
		}
	}
	if stamps && (d == nil || d.By == signer || d.By == "") {
		built, err := r.builtDecision(t, swarm, s, ev)
		if err != nil {
			t.taken += fmt.Sprintf("; nor the first notice in its place: %v", err)
			return true
		}
		t.Decided, t.Evidence = built, ev
		t.taken += fmt.Sprintf("; the first notice of tenure %d in the witnessed mailbox, %s, is, in its place",
			built.Tenure, built.Notice)
	}
	return true
}

// inheritNext keeps the note's decision of the tenure after the next one (a skip of the next tenure's winner, or a
// Then) only when the bootstrap's evidence ev shows it is the first notice of that tenure in a witnessed history of the
// mailbox of the relay whose notice it was, as inheritWitnessed keeps the decision of the next: a skip is the relay
// before's order, which the members may have taken, and a note's word on it wedged a relay that a takeover made the
// swarm's (docs/rules-5/red-team-relay.md). Else it isn't inherited; when ev shows a skip of the inherited decision's
// winner as the first notice of that tenure in the note's own relay's mailbox, that skip is, in its place. A Then after
// a skip, the tenure after that, is never inherited: a relay that follows it is either still the replacement, which
// follows the takeover the members sign by its certificate, or one the takeover made the swarm's, which orders it
// from its own mailbox (follow).
func (r *Relay) inheritNext(swarm string, t *trust, body followBody, anchored []string, ev *NoticeEvidence) {
	d, n := t.Decided, t.nextOf()
	if d == nil {
		t.Skip, t.Then = nil, nil
		return
	}
	signer := anchored[len(anchored)-1]
	var s *shownNotice
	why := "no evidence of it came with the note"
	if ev != nil {
		got, err := ev.open(swarm, body.Witnesses, body.Quorum)
		switch {
		case !slices.Contains(anchored, ev.Relay):
			why = "its evidence is of a relay that signed no note of the bootstrap"
		case err != nil:
			why = "its evidence: " + err.Error()
		case !got.first(d.Tenure + 1):
			why = fmt.Sprintf("its evidence isn't the first notice of tenure %d", d.Tenure+1)
		default:
			s = got
		}
	}
	if n != nil && s != nil && ev.Relay == n.By && s.fixes(n) {
		if n == t.Skip {
			t.Then = nil
		}
		t.NextEvidence = ev
		return
	}
	if n != nil && s != nil {
		why = fmt.Sprintf("the first notice of tenure %d in the witnessed mailbox is %s", n.Tenure, s.id)
	}
	t.Skip, t.Then, t.NextEvidence = nil, nil, nil
	if n != nil {
		t.taken = strings.TrimPrefix(t.taken+fmt.Sprintf("; the note's decision of tenure %d isn't inherited: %s",
			n.Tenure, why), "; ")
	}
	if s != nil && ev.Relay == signer && d.Handoff && (n == nil || n.By == signer || n.By == "") {
		if skip, err := r.builtSkip(t, swarm, s, ev); err == nil {
			t.Skip, t.NextEvidence = skip, ev
			t.taken = strings.TrimPrefix(t.taken+fmt.Sprintf("; the first notice of tenure %d in the witnessed "+
				"mailbox, the skip %s, is, in its place", skip.Tenure, skip.Notice), "; ")
		}
	}
}

// givenBefore says whether d, a decision with no deciding relay named, is one the last note's relay took over as it
// was: the note before it in the bootstrap, which that relay took the swarm up from, gave it, naming none either.
func givenBefore(notes, anchored []string, d *decision) bool {
	if len(notes) < 2 {
		return false
	}
	prev, err := openFollow(notes[len(notes)-2], anchored[len(anchored)-2])
	e := prev.gave(d)
	return err == nil && e != nil && e.By == ""
}
