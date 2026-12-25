package relay

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// DefaultMaxProofLag is how far, in rounds, the tick a membership proof is against may trail the newest tick the
// relay verified for the swarm: 10 minutes. A member removed, or a key rotated away, at a tick the relay has verified is
// admitted at most this long after on an older proof.
const DefaultMaxProofLag = 200

// MaxProof is the room a post's body has for a membership proof: a checkpoint, one tick, an inclusion proof and two
// map proofs.
const MaxProof = 256 << 10

var (
	// ErrNeedGenesis refuses a post for a swarm the relay holds no genesis for, when the post carries none (HTTP 428).
	ErrNeedGenesis = errors.New("the relay doesn't know this swarm yet: send its genesis")
	// ErrNeedProof refuses a post to a swarm whose members prove membership when the post carries no proof, or one that
	// doesn't verify or is older than the relay takes (HTTP 401). A fresh proof may pass.
	ErrNeedProof = errors.New("needs a membership proof")
	// ErrForbidden refuses a post whose proof verifies but shows the author isn't a current member under the key it
	// signed with, or that the swarm doesn't name this relay (HTTP 403).
	ErrForbidden = errors.New("not admitted")
)

// Submission is a post: the signed message, the swarm's genesis when the relay may not hold it yet, and for a rules-4
// swarm the proof that the author is a current member.
type Submission struct {
	Message   proto.Message  `json:"message"`
	Genesis   *proto.Message `json:"genesis,omitempty"`
	Proof     *Proof         `json:"proof,omitempty"`
	Bootstrap *Bootstrap     `json:"bootstrap,omitempty"`
}

// Proof shows, from the swarm's log alone, that a message's author is a current member under the key it signed with,
// and that the swarm's policy names this relay: a final checkpoint (signed by the host's key, the genesis's until the
// swarm changes host, and cosigned by the swarm's witnesses), a clock.tick inside it with its inclusion proof, and the
// tick's map root's proofs of the author's members/<id> leaf and the policy leaf. The checkpoint's signatures vouch for
// everything in the log, so the relay checks no drand signature.
//
// A notice of the next tenure (host.failure or host.move) also carries Moving and Electorate: the moving and electorate
// leaves of the state at its base, found or absent, proved against the state root its base note names, and, where a
// rules-5 committee's handoff froze the log there, its handoff leaf. A proof of the log of a tenure that an exit at a
// rules-5 base began carries Exit, the exit's certificate.
type Proof struct {
	Checkpoint string                `json:"checkpoint"`
	Tick       TickProof             `json:"tick"`
	Member     Leaf                  `json:"member"`
	Policy     Leaf                  `json:"policy"`
	Base       *BaseProof            `json:"base,omitempty"`
	Host       *Leaf                 `json:"host,omitempty"`
	Moving     *Leaf                 `json:"moving,omitempty"`
	Electorate *Leaf                 `json:"electorate,omitempty"`
	Handoff    *Leaf                 `json:"handoff,omitempty"`
	BasePolicy *Leaf                 `json:"base_policy,omitempty"`
	Exit       *exitcert.Certificate `json:"exit,omitempty"`
	// BaseNote, beside Exit, is the checkpoint of the exit's base the host before signed: a relay that replaces a lost
	// one reads the state root it checks the certificate against there, for an exit another relay ordered.
	BaseNote string `json:"base_note,omitempty"`
}

// BaseProof is what a bridge whose swarm changed host adds to a proof, so the relay can follow it to the new host: the
// size of the base the current tenure's host carried over, and the RFC 6962 proof that the checkpoint's tree extends
// it. The proof's Host is then the tick's host_key leaf.
type BaseProof struct {
	Size        int64          `json:"size"`
	Consistency []sumtlog.Hash `json:"consistency"`
}

// TickProof is a clock.tick entry: its log index, its message as logged, and its RFC 6962 inclusion proof in the
// checkpoint's tree.
type TickProof struct {
	Index     int64           `json:"index"`
	Message   json.RawMessage `json:"message"`
	Inclusion []sumtlog.Hash  `json:"inclusion"`
}

// Leaf is one leaf of a state map with its proof against the map's root: a tick's, or the one a checkpoint names
// (docs/protocol.md, The state map).
type Leaf struct {
	Key   string          `json:"key"`
	Found bool            `json:"found"`
	Value json.RawMessage `json:"value,omitempty"`
	Proof smt.Proof       `json:"proof"`
}

// Anchor is a verified tick: the checkpoint size that covered it, its log index, its round and its leaf hash (hex), by
// which a later proof may name the same tick under a later tenure's checkpoint.
type Anchor struct {
	Size  int64  `json:"size"`
	Tick  int64  `json:"tick"`
	Round uint64 `json:"round"`
	Leaf  string `json:"leaf,omitempty"`
}

func (a *Anchor) before(b Anchor) bool {
	return a == nil || a.Round < b.Round || (a.Round == b.Round && a.Tick < b.Tick)
}

// trust is what the relay holds about a swarm: from its genesis, the rules, host key and witnesses; whether a map root
// has verified (a relay requiring proofs takes a swarm on older rules from then on), and the log origin of the first
// proof that did, the only one it takes from then on; the newest tick it verified, with the witness rule and standbys
// that tick's policy names; the tenure it follows, with that tenure's host and base once an exit or move changed host,
// and the next tenure's target once a notice decided it; and each member key it verified, with the round of the tick
// that showed it.
type trust struct {
	Genesis   json.RawMessage `json:"genesis"`
	Mapped    bool            `json:"mapped,omitempty"`
	Origin    string          `json:"origin,omitempty"`
	Newest    *Anchor         `json:"newest,omitempty"`
	Witnesses []string        `json:"witnesses,omitempty"`
	Quorum    int             `json:"quorum,omitempty"`
	// WitnessURLs are where the witnesses a verified policy named serve, by key: the relay has them cosign the
	// swarm's mailbox (mailbox.go).
	WitnessURLs map[string]string `json:"witness_urls,omitempty"`
	Standbys    []standby         `json:"standbys,omitempty"`
	Tenure      int               `json:"tenure,omitempty"`
	Host        *standby          `json:"host,omitempty"`
	Base        *logBase          `json:"base,omitempty"`
	Decided     *decision         `json:"decided,omitempty"`
	Skip        *decision         `json:"skip,omitempty"`
	Prior       *prior            `json:"prior,omitempty"`
	// Then is the tenure after a decided one, Skip's if there is one and else Decided's, decided while the relay waits
	// to follow that tenure's target: by the first notice of it that checks as it would once the relay follows the
	// target, its base note a checkpoint of the target's log (From). Bridges that follow the target take that notice
	// as the next tenure's first, whoever's proof it was posted with, so it decides the next tenure once the relay
	// follows the target too.
	Then *decision `json:"then,omitempty"`
	// Relays are the relays the newest tick's policy names; Pedigree the follow notes this relay took the swarm up
	// from (follow.go), none for the genesis's relay. A relay that took the swarm up from another's note decides nothing
	// until it follows a tenure of its own (Inherited), or, taken up as the replacement of a lost relay, decides only
	// an exit that names it (Replacing).
	Relays    policyRelays `json:"relays,omitempty"`
	Pedigree  []string     `json:"pedigree,omitempty"`
	Inherited bool         `json:"inherited,omitempty"`
	Replacing bool         `json:"replacing,omitempty"`
	// Evidence is the evidence of a Decided taken over from another relay's note (notice.go), which this relay's own
	// note passes on.
	Evidence *NoticeEvidence `json:"evidence,omitempty"`
	// NextEvidence is the same of a decision of the tenure after (a skip, or a Then) taken over so.
	NextEvidence *NoticeEvidence `json:"next_evidence,omitempty"`
	// Stamps marks a swarm whose genesis is on rules 4 or before once a proof the relay verified named a committee in
	// its policy leaf: from then on the relay stamps notice ordinals and its notes say firsts, as for a swarm born on
	// rules 5 (stamps). It never clears.
	Stamps bool `json:"stamps,omitempty"`
	// Own are the decisions this relay's own notices made, the first of each tenure, with the log their base is in.
	// A relay taken up from another's note keeps them across the bootstraps that take it elsewhere, and holds one again
	// when it is back at the tenure before it (restoreOwn): a note a relay that lies made up can take such a relay away,
	// and the bootstrap that brings it back must not cost the decisions the members acted on in its mailbox.
	Own []ownDecision `json:"own,omitempty"`

	rules   int
	hostKey string
	members map[string]seenKey
	// taken, on a trust a bootstrap gives, is what checking the last note's decision found: why it wasn't inherited,
	// and a proof that the note lies about it, which the relay keeps once it takes the swarm up so.
	taken string
	lie   *Fork
	// mine, on a trust a bootstrap gives, is the latest tenure of a note this relay signed among the bootstrap's, or -1.
	mine int
}

// standby is a standby as a swarm's policy names it, and as an exit statement names its target.
type standby struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Key  string `json:"key"`
	VKey string `json:"vkey"`
}

// logBase is where a tenure's log begins: the size and root (base64, as an exit statement writes it) of the log its
// host carried over.
type logBase struct {
	Size int64  `json:"size"`
	Root string `json:"root"`
}

// decision is the next tenure as the first notice in the swarm's mailbox that the relay could check names it: its
// target and base, and the notice's message id. The relay takes the target's log once a proof shows its checkpoint
// extends the base, and the current host's until then. An exit's notice at a base on rules 5 sets Certify, with the
// state root the base names: then the proof must also carry the exit's certificate, checked against that root.
//
// Under a rules-5 committee, Handoff marks a host.move from a handoff's frozen log, whose winner the members may skip
// if it never serves: the trust's Skip is then the tenure after, decided by the first notice that skips the winner,
// unless a notice before it showed the winner served (Served, that notice's id). The relay follows whichever target
// serves first.
type decision struct {
	Tenure    int     `json:"tenure"`
	Target    standby `json:"target"`
	Base      logBase `json:"base"`
	Notice    string  `json:"notice"`
	Certify   bool    `json:"certify,omitempty"`
	StateRoot string  `json:"state_root,omitempty"`
	Handoff   bool    `json:"handoff,omitempty"`
	Served    string  `json:"served,omitempty"`
	Relay     string  `json:"relay,omitempty"`
	// Relays are the relays the policy at the base names, when the notice's post proved its policy leaf: the takeover
	// applies a voted change waiting there, so the relay after this one is among them.
	Relays *policyRelays `json:"relays,omitempty"`
	// Carried marks a takeover a relay that replaces a lost one follows by its certificate alone, with no notice of
	// its own: an exit the lost relay ordered and the members signed there (carried).
	Carried bool `json:"carried,omitempty"`
	// From, on a trust's Then, is the origin of the log of the decided tenure it comes after.
	From string `json:"from,omitempty"`
	// By is the note key of the relay whose own notice decided it ("" when a relay took it over from a note that
	// didn't say), and Witnessed, in a follow note, that relay's claim that the notice is the first of its tenure in
	// its witnessed mailbox (notice.go).
	By        string       `json:"by,omitempty"`
	Witnessed *noticeClaim `json:"witnessed,omitempty"`
}

// ownDecision is a decision this relay's own notice made, and the origin of the log its base is in.
type ownDecision struct {
	D   decision `json:"d"`
	Log string   `json:"log"`
}

// maxOwn bounds the own decisions a trust keeps: the newest tenures'.
const maxOwn = 4

// stamps says whether the relay stamps notice ordinals for the swarm (notice.go), says firsts in its notes and keeps
// only a notice that decides a tenure it holds no decision of: a swarm born on rules 5, or one whose proofs named a
// committee since.
func (t *trust) stamps() bool { return t.rules >= 5 || t.Stamps }

// mine says whether d is a decision this relay's own notice made.
func mine(d *decision, me string) bool { return d != nil && d.By == me && !d.Carried }

// waiting says whether the relay holds the swarm only as another relay's note left it: taken up from a note
// (Inherited or Replacing), and holding no decision its own notice made. Nothing such a relay holds is in its own
// mailbox, so a member's proof it can't place is no reason to keep it: the note may be one a relay that lies made up,
// at any tenure, of a log no member holds.
func (t *trust) waiting(me string) bool {
	return (t.Inherited || t.Replacing) && !mine(t.Decided, me) && !mine(t.Skip, me) && !mine(t.Then, me)
}

// places says whether a proof's checkpoint is of a log the relay follows or decided, read unchecked.
func (t *trust) places(swarm string, p *Proof) bool {
	if p == nil {
		return true
	}
	origin, _, _ := strings.Cut(p.Checkpoint, "\n")
	return t.Origin != "" && origin == t.Origin || t.decides(swarm, p)
}

// keepOwn records d, a decision the relay's own notice made, its base in the log origin log, unless it holds one of
// that tenure already.
func (t *trust) keepOwn(d *decision, log string) {
	if t.ownAt(d.Tenure) {
		return
	}
	own := append(append([]ownDecision(nil), t.Own...), ownDecision{D: *d, Log: log})
	slices.SortFunc(own, func(a, b ownDecision) int { return a.D.Tenure - b.D.Tenure })
	t.Own = own[max(0, len(own)-maxOwn):]
}

// ownAt says whether the relay holds an own decision of tenure k.
func (t *trust) ownAt(k int) bool {
	return slices.ContainsFunc(t.Own, func(o ownDecision) bool { return o.D.Tenure == k })
}

// ownOf is the relay's own decision of tenure k whose base is in the log origin log, or nil.
func (t *trust) ownOf(k int, log string) *decision {
	for _, o := range t.Own {
		if o.D.Tenure == k && o.Log == log {
			d := o.D
			return &d
		}
	}
	return nil
}

// restoreOwn takes the relay's own decisions over into t, a trust a bootstrap of swarm gives, and holds again the one
// of the tenure after t's when its base is in the log t follows: the relay's own decision is never replaced, unless it
// gives way to the note's handoff the swarm may have taken instead (yields). Its own decision of the tenure after that,
// a skip of the decision's winner or a Then from the decided log, comes back too.
func (t *trust) restoreOwn(own []ownDecision, swarm, me string) {
	t.Own = append([]ownDecision(nil), own...)
	t.holdOwn(swarm, me, nil, true)
}

// holdOwn holds the relay's own decision of the tenure after the one t follows, as restoreOwn says, unless t follows a
// takeover by its certificate alone (carried) from a base past that decision's, which the decision was checked against
// another of; and its skip of that tenure's winner, and with then its Then.
func (t *trust) holdOwn(swarm, me string, carried *decision, then bool) {
	if t.Origin == "" {
		return
	}
	if o := t.ownOf(t.Tenure+1, t.Origin); o != nil && !t.Decided.same(o) &&
		(t.Decided == nil || !o.yields(t.Decided, me)) && (carried == nil || o.Base.Size > carried.Base.Size) {
		t.Decided, t.Skip, t.Then, t.Evidence, t.NextEvidence = o, nil, nil, nil, nil
	}
	d := t.Decided
	if d == nil {
		return
	}
	if s := t.ownOf(t.Tenure+2, t.Origin); s != nil && d.Handoff && s.Base == d.Base && !t.Skip.same(s) {
		t.Skip, t.Then, t.NextEvidence = s, nil, nil
	}
	if th := t.ownOf(t.Tenure+2, d.origin(swarm)); then && th != nil && t.Skip == nil && !t.Then.same(th) {
		th.From, t.Then = d.origin(swarm), th
	}
}

// decidedUpTo is the latest tenure the relay holds a decision of: the one it follows, or a decided one after it.
func (t *trust) decidedUpTo() int {
	n := t.Tenure
	for _, d := range []*decision{t.Decided, t.Skip, t.Then} {
		if d != nil && d.Tenure > n {
			n = d.Tenure
		}
	}
	return n
}

// prior is the host before a handoff's winner the relay followed, and its log's origin: an exit that skips the
// winner's tenure starts from the frozen log that host signed. Newest is the newest tick the relay verified before it
// followed the winner, the freshness of a proof of that skip's log (check): the winner's ticks, which the skip drops,
// may be newer than the skip's log's own by more than a proof may trail.
type prior struct {
	Key    string  `json:"key"`
	Origin string  `json:"origin"`
	Newest *Anchor `json:"newest,omitempty"`
}

// lostExit is the decision of the next tenure that the relay took the swarm up with as the replacement of a lost relay,
// when a replacement that names this relay decides that tenure in its place: an exit the lost relay ordered, whose
// takeover needs the quorum's certificate, as the replacement's does. Its notice is the lost relay's first, and the
// members that find that relay lost sign the first replacement here instead (formal/relay's Rp decides by its first
// replacement, whatever the lost relay decided); two statements of one tenure can't both gather the quorum, and should
// the exit gather it after all from signatures carried here, the relay follows its takeover by its certificate
// (carried). Nil for any other decision: a handoff's move, whose target needs no signatures and which a replacement
// names at the same base, stays the tenure's.
func (t *trust) lostExit(me string) *decision {
	if d := t.Decided; t.Replacing && d != nil && d.Relay != me && d.Certify && !d.Handoff {
		return d
	}
	return nil
}

// fits says whether a proof of the log of the tenure d decided shows what following that log takes: that the log
// extends d's base, and for an exit at a rules-5 base, d's certificate. The proof is checked in full after.
func (d *decision) fits(swarm string, p *Proof) bool {
	return p.Base != nil && p.Base.Size == d.Base.Size &&
		(!d.Certify || p.Exit != nil && p.Exit.Statement == d.statement(swarm))
}

// same says whether d and e are one decision: the same notice deciding the same tenure.
func (d *decision) same(e *decision) bool {
	return d != nil && e != nil && d.Notice == e.Notice && d.Tenure == e.Tenure
}

// statement is the exit statement the decision stands for.
func (d *decision) statement(swarm string) exitcert.Statement {
	return exitcert.Statement{Swarm: swarm, Tenure: d.Tenure, BaseSize: d.Base.Size, BaseRoot: d.Base.Root,
		Target: exitcert.Standby(d.Target), Relay: d.Relay}
}

// origin is the log origin the target signs the decided tenure under.
func (d *decision) origin(swarm string) string {
	return fmt.Sprintf("%s/s/%s/%d", d.Target.Name, swarm, d.Tenure)
}

type seenKey struct {
	member string
	round  uint64
}

// verdict is what a checked post changes in the swarm's trust once it is kept; succeeds is the decision whose
// target's log the proof is of, which switches the relay to that log.
type verdict struct {
	origin    string
	anchor    Anchor
	witnesses []string
	quorum    int
	wurls     map[string]string
	standbys  []standby
	relays    policyRelays
	key       string
	seen      seenKey
	succeeds  *decision
	committee bool // the tick's policy names a committee
}

// genesisWire is the part of a swarm.genesis the relay reads.
type genesisWire struct {
	Kind    string     `json:"oas"`
	Rules   int        `json:"rules"`
	HostKey string     `json:"host_key"`
	Policy  policyWire `json:"policy"`
}

// policyWire is the part of the policy leaf, and of a genesis's policy, the relay reads.
type policyWire struct {
	Relay       *relayRef `json:"relay"`
	NextRelay   *relayRef `json:"next_relay"`
	BackupRelay *relayRef `json:"backup_relay"`
	Standbys    []standby `json:"standbys"`
	Witnesses   []struct {
		URL  string `json:"url"`
		VKey string `json:"vkey"`
	} `json:"witnesses"`
	WitnessQuorum int             `json:"witness_quorum"`
	Committee     json.RawMessage `json:"committee"`
}

// urls are where the policy's witnesses serve, by key.
func (p policyWire) urls() map[string]string {
	out := map[string]string{}
	for _, w := range p.Witnesses {
		if w.URL != "" {
			out[w.VKey] = w.URL
		}
	}
	return out
}

func (p policyWire) rule() ([]string, int) {
	var vkeys []string
	for _, w := range p.Witnesses {
		vkeys = append(vkeys, w.VKey)
	}
	q := p.WitnessQuorum
	if q == 0 {
		q = len(vkeys)
	}
	return vkeys, q
}

// trustFromGenesis checks a genesis message against the self-certifying swarm id and reads what the relay needs.
func trustFromGenesis(swarm string, g proto.Message) (*trust, error) {
	if _, err := proto.Verify(g); err != nil {
		return nil, fmt.Errorf("the genesis doesn't verify: %w", err)
	}
	id, canonical, err := proto.ID(g)
	if err != nil {
		return nil, err
	}
	if proto.SwarmIDFromGenesis(id) != swarm {
		return nil, errors.New("the genesis is another swarm's")
	}
	t, err := readGenesis(canonical)
	if err != nil {
		return nil, err
	}
	t.Witnesses, t.Quorum = genesisRule(canonical)
	var gw genesisWire
	if a, ok := g.Action(); ok && a.Decode(&gw) == nil && gw.Rules >= 3 {
		t.WitnessURLs = gw.Policy.urls()
	}
	return t, nil
}

// readGenesis reads a genesis's rules and host key; the witnesses come from the trust file or genesisRule.
func readGenesis(canonical []byte) (*trust, error) {
	var m proto.Message
	if err := json.Unmarshal(canonical, &m); err != nil {
		return nil, err
	}
	act, ok := m.Action()
	var g genesisWire
	if !ok || act.Decode(&g) != nil || g.Kind != "swarm.genesis" {
		return nil, errors.New("not a swarm.genesis")
	}
	if _, err := proto.ParseDIDKey(g.HostKey); err != nil {
		return nil, fmt.Errorf("the genesis's host key: %w", err)
	}
	return &trust{Genesis: canonical, rules: g.Rules, hostKey: g.HostKey, members: map[string]seenKey{}}, nil
}

// genesisRule is the witness rule a genesis names: its witnesses' keys and quorum.
func genesisRule(canonical []byte) ([]string, int) {
	var m proto.Message
	json.Unmarshal(canonical, &m)
	act, _ := m.Action()
	var g genesisWire
	act.Decode(&g)
	if g.Rules < 3 {
		return nil, 0 // software before rules 3 ignored a genesis's witnesses
	}
	return g.Policy.rule()
}

// needsProof says whether the swarm's posts need a membership proof: it began on rules 4, or the relay requires proofs
// of every swarm.
func (r *Relay) needsProof(t *trust) bool { return r.RequireProofs || t.rules >= 4 }

// check decides whether a post signed by meta's author and key, of the action kind, is admitted to a swarm the relay
// holds t for, from its cache or the proof, and returns what admitting it teaches the relay. t is a copy the caller
// won't change; cached is the key's entry in its member cache, if any. It runs without the relay's lock.
func (r *Relay) check(t trust, cached *seenKey, swarm string, meta proto.Meta, kind string, p *Proof) (*verdict, error) {
	lag := uint64(orDefault(r.MaxProofLag, DefaultMaxProofLag))
	fresh := func(round uint64) bool { return t.Newest == nil || round+lag >= t.Newest.Round }
	if !r.needsProof(&t) {
		// Posts without proofs, even once the swarm moved onto rules 4 by vote: a proof can't tell that from a log its
		// host made up, alone where the genesis names no witness or under a fresh origin its witnesses cosign, and
		// switched to proofs the relay would refuse members who have none to give.
		return nil, nil
	}
	if t.rules < 4 && !t.Mapped && p == nil {
		return nil, fmt.Errorf("%w: this relay takes posts only from members who prove membership against a "+
			"rules-4 state map, and this swarm began on rules %d", ErrForbidden, max(t.rules, 1))
	}
	// A proof is worth verifying for a key the relay holds when it claims a newer tick, or may be of the log of the
	// tenure a notice decided, which moves the relay to that log.
	worth := p != nil && (p.claimsPast(t.Newest) || (p.Base != nil && t.Decided != nil) ||
		(p.Base != nil && p.Exit != nil && t.Replacing))
	if cached != nil && cached.member == meta.Author && fresh(cached.round) && !worth {
		return nil, nil
	}
	if p == nil {
		return nil, fmt.Errorf("%w: this swarm's members prove membership, and the relay holds no recent proof "+
			"for %s's key", ErrNeedProof, meta.Author)
	}
	v, err := r.verifyProof(t, swarm, meta, kind, p)
	if err != nil {
		return nil, err
	}
	since := t.Newest
	if d := v.succeeds; d != nil && t.Prior != nil && t.Prior.Newest != nil && t.Base != nil &&
		d.Base.Size <= t.Base.Size && t.Newest != nil && t.Newest.Tick >= d.Base.Size {
		// A proof of the log of a skip of the handoff's winner the relay follows, once it verified a tick of the
		// winner's: the skip starts from the frozen log and drops the winner's ticks, so the proof trails the newest
		// tick the relay verified before it followed the winner.
		since = t.Prior.Newest
	}
	if since != nil && v.anchor.Round+lag < since.Round {
		return nil, fmt.Errorf("%w: the proof is against a tick at round %d, and the relay has verified the swarm "+
			"up to round %d; send one against a tick at round %d or later", ErrNeedProof, v.anchor.Round,
			since.Round, since.Round-lag)
	}
	return v, nil
}

// claimsPast says whether the proof's tick claims a round past a, unchecked: only then is a proof worth verifying
// for a key the relay already holds.
func (p *Proof) claimsPast(a *Anchor) bool {
	var m proto.Message
	if json.Unmarshal(p.Tick.Message, &m) != nil {
		return false
	}
	var tick struct {
		Round uint64 `json:"round"`
	}
	act, ok := m.Action()
	if !ok || act.Decode(&tick) != nil {
		return false
	}
	return a.before(Anchor{Tick: p.Tick.Index, Round: tick.Round})
}

// standbyPost marks a key the relay admitted as a standby the policy names, in its cache of member keys, so the cache
// never admits that key's later posts as a member's.
const standbyPost = "standby "

// verifyProof checks a membership proof for a post by meta's author and key, and returns what it shows. Its cost is
// bounded: one host signature and one per witness, the tick's signature, an inclusion proof of at most 63 hashes and
// two map proofs of at most 256 each. A host.move, the standby a passed move names announcing it, is admitted from a
// key the policy leaf names as a standby instead of a member's: the same checkpoint, tick and policy leaf prove it.
func (r *Relay) verifyProof(t trust, swarm string, meta proto.Meta, kind string, p *Proof) (*verdict, error) {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: the proof %s", ErrNeedProof, fmt.Sprintf(format, a...))
	}
	cp, next, err := r.checkCheckpoint(t, swarm, []byte(p.Checkpoint))
	// A takeover by a certificate is followed when the relay decided no takeover of that log, or another statement of
	// it: the same target may take one tenure over from two bases, and only one of them gathers the quorum.
	if c := r.carried(t, swarm, p); c != nil && (err != nil || next != nil && !next.fits(swarm, p)) {
		tc := t
		tc.Decided = c
		cp, next, err = r.checkCheckpoint(tc, swarm, []byte(p.Checkpoint))
	}
	if err != nil {
		return nil, bad("%v", err)
	}
	hostKey, from := t.hostKey, int64(0)
	if t.Base != nil {
		from = t.Base.Size
	}
	if next != nil {
		if err := extendsBase(p.Base, cp, next.Base); err != nil {
			return nil, bad("%v", err)
		}
	}
	if p.Tick.Index < 0 || p.Tick.Index >= cp.Size {
		return nil, bad("names tick %d, outside the checkpoint's %d entries", p.Tick.Index, cp.Size)
	}
	if len(p.Tick.Inclusion) > 63 {
		return nil, bad("has an inclusion proof longer than a tree's")
	}
	var tm proto.Message
	if err := json.Unmarshal(p.Tick.Message, &tm); err != nil {
		return nil, bad("tick isn't a message: %v", err)
	}
	_, canonical, err := proto.ID(tm)
	if err != nil {
		return nil, bad("tick: %v", err)
	}
	leaf := tlog.LeafFor(canonical)
	if err := tlog.CheckInclusion(p.Tick.Inclusion, cp.Size, cp.Root, p.Tick.Index, leaf); err != nil {
		return nil, bad("tick isn't entry %d of the checkpoint's tree", p.Tick.Index)
	}
	// The tick is the next tenure's own, after the host.exit that begins it; or the tenure the relay follows, after the
	// host.exit that began it, also under the next tenure's checkpoint; or a tick the relay verified, under any
	// checkpoint it takes: its newest, or the newest before it followed a handoff's winner. A tenure may log no tick of
	// its own (a quiet one, or one whose term was over when it began), and members then prove against the newest tick
	// before it.
	own := next != nil && p.Tick.Index >= next.Base.Size
	verified := func(a *Anchor) bool {
		return a != nil && a.Leaf != "" && a.Tick == p.Tick.Index && a.Leaf == hex.EncodeToString(leaf)
	}
	newest := verified(t.Newest) || t.Prior != nil && verified(t.Prior.Newest)
	signer := hostKey
	switch {
	case own:
		signer = next.Target.Key
	case p.Tick.Index > from || from == 0:
		signer = t.hostKey
	case newest:
		// Whoever signed it: the newest tick before a skip's frozen log may be a host's before the one that signed that
		// log, when that one's tenure logged none.
		signer = ""
	case next != nil && t.Prior != nil && next.Base.Size <= from && p.Tick.Index < next.Base.Size:
		// A skip of the winner the relay followed starts from the frozen log the host before the winner signed: a tick
		// before it is that host's.
		signer = t.Prior.Key
	default:
		// Entry from is the host.exit that began the tenure: ticks before it are the previous host's.
		return nil, bad("names tick %d, from before the tenure began at entry %d", p.Tick.Index, from)
	}
	tmeta, err := proto.Verify(tm)
	if err != nil || (signer != "" && tmeta.Key != signer) || tmeta.Swarm != swarm {
		return nil, bad("tick isn't signed by the swarm's host key for this swarm")
	}
	var tick struct {
		Round uint64 `json:"round"`
		Root  string `json:"root"`
	}
	act, ok := tm.Action()
	if !ok || act.Kind != "clock.tick" || act.Decode(&tick) != nil {
		return nil, bad("names entry %d, which isn't a clock.tick", p.Tick.Index)
	}
	root, err := smt.ParseRoot(tick.Root)
	if err != nil {
		return nil, bad("tick carries no state map root (%s), which only rules 4 has", tick.Root)
	}
	var pol policyWire
	if err := verifyLeaf(root, "policy", p.Policy, &pol); err != nil {
		return nil, bad("%v", err)
	}
	relays := policyRelays{Relay: pol.Relay, Next: pol.NextRelay, Backup: pol.BackupRelay}
	early := (next != nil && p.Tick.Index < next.Base.Size) || (next == nil && t.Base != nil && p.Tick.Index < t.Base.Size)
	if how := relays.names(r.VKey()); how == "" || how == "backup" && !t.Replacing && !early {
		// A relay named only as the backup takes posts once it took the swarm up as the replacement of a lost relay,
		// and, once the replacement made it the relay, proofs against a tick from before that takeover.
		return nil, fmt.Errorf("%w: the swarm's policy at the tick at round %d doesn't name this relay", ErrForbidden,
			tick.Round)
	}
	if next != nil {
		if own {
			var host string
			if p.Host == nil {
				return nil, bad("is of the next tenure's log and carries no host_key leaf")
			}
			if err := verifyLeaf(root, "host_key", *p.Host, &host); err != nil {
				return nil, bad("%v", err)
			}
			if host != next.Target.Key {
				return nil, bad("tick's state names host %s, not %s, which the next tenure moves to", host,
					next.Target.Name)
			}
		}
		if next.Certify {
			// Checked last: only the target can sign this checkpoint, so only the target can make the relay check a
			// certificate, and only while the decision waits.
			if p.Exit == nil {
				return nil, bad("is of the log of tenure %d, which an exit at a rules-5 base began, and carries no "+
					"exit certificate", next.Tenure)
			}
			if p.Exit.Statement != next.statement(swarm) {
				return nil, bad("carries the exit certificate of another statement than the one tenure %d was "+
					"decided by", next.Tenure)
			}
			if _, _, err := exitcert.Verify(*p.Exit, next.statement(swarm), next.StateRoot); err != nil {
				return nil, bad("carries an exit certificate that doesn't check against the state at the base: %v", err)
			}
		}
	}
	ws, q := pol.rule()
	wu := pol.urls()
	a := Anchor{Size: cp.Size, Tick: p.Tick.Index, Round: tick.Round, Leaf: hex.EncodeToString(leaf)}
	committee := len(pol.Committee) > 0 && string(pol.Committee) != "null"
	if kind == "host.move" {
		for _, sb := range pol.Standbys {
			if sb.Key == meta.Key {
				return &verdict{origin: cp.Origin, anchor: a, witnesses: ws, quorum: q, wurls: wu, standbys: pol.Standbys,
					relays: relays, key: meta.Key, seen: seenKey{standbyPost + meta.Author, tick.Round},
					succeeds: next, committee: committee}, nil
			}
		}
		return nil, fmt.Errorf("%w: a host.move comes from a standby, and the swarm's policy at the tick at round %d "+
			"names none with key %s", ErrForbidden, tick.Round, meta.Key)
	}
	var mem struct {
		ID      string `json:"id"`
		Key     string `json:"key"`
		Left    bool   `json:"left"`
		Removed bool   `json:"removed"`
	}
	if err := verifyLeaf(root, "members/"+meta.Author, p.Member, &mem); err != nil {
		if errors.Is(err, errAbsent) {
			return nil, fmt.Errorf("%w: %s isn't a member of the swarm at the tick at round %d", ErrForbidden,
				meta.Author, tick.Round)
		}
		return nil, bad("%v", err)
	}
	switch {
	case mem.ID != meta.Author:
		return nil, bad("member leaf is %q's", mem.ID)
	case mem.Removed:
		return nil, fmt.Errorf("%w: %s was removed from the swarm by the tick at round %d", ErrForbidden, meta.Author,
			tick.Round)
	case mem.Left:
		return nil, fmt.Errorf("%w: %s left the swarm by the tick at round %d", ErrForbidden, meta.Author, tick.Round)
	case mem.Key != meta.Key:
		return nil, fmt.Errorf("%w: the message is signed with %s, and %s's key at the tick at round %d is %s",
			ErrForbidden, meta.Key, meta.Author, tick.Round, mem.Key)
	}
	return &verdict{origin: cp.Origin, anchor: a, witnesses: ws, quorum: q, wurls: wu, standbys: pol.Standbys,
		relays: relays, key: meta.Key, seen: seenKey{meta.Author, tick.Round}, succeeds: next,
		committee: committee}, nil
}

// extendsBase checks that a checkpoint's tree extends a tenure's base, by the consistency proof a proof carries.
func extendsBase(b *BaseProof, cp *tlog.Checkpoint, base logBase) error {
	if b == nil || b.Size != base.Size {
		return fmt.Errorf("is of the next tenure's log and doesn't show it extends the base of %d entries the "+
			"tenure began with", base.Size)
	}
	raw, err := base64.StdEncoding.DecodeString(base.Root)
	var root sumtlog.Hash
	if err != nil || len(raw) != len(root) {
		return errors.New("is of a tenure whose base root doesn't parse")
	}
	copy(root[:], raw)
	if cp.Size <= base.Size || len(b.Consistency) > 2*63 ||
		tlog.CheckConsistency(b.Consistency, cp.Size, cp.Root, base.Size, root) != nil {
		return fmt.Errorf("has a checkpoint of %d entries that doesn't extend the base of %d the tenure began with",
			cp.Size, base.Size)
	}
	return nil
}

// checkCheckpoint verifies a checkpoint of the swarm's log: its origin names the swarm, the host signed it (as the note
// key named for the origin's host), and the witnesses the relay holds for the swarm cosigned it. The host is the one
// the relay follows, under the origin it pinned; or, for a checkpoint under the origin of the tenure a notice decided,
// that tenure's target, and then it returns the decision.
func (r *Relay) checkCheckpoint(t trust, swarm string, raw []byte) (*tlog.Checkpoint, *decision, error) {
	if len(raw) > 16<<10 {
		return nil, nil, errors.New("checkpoint is over 16 KiB")
	}
	text, _, ok := strings.Cut(string(raw), "\n")
	name, rest, found := strings.Cut(text, "/s/")
	if !ok || !found || !strings.HasPrefix(rest, swarm+"/") {
		return nil, nil, errors.New("checkpoint's origin doesn't name this swarm")
	}
	key, whose, next := t.hostKey, "the swarm's host key", (*decision)(nil)
	if d := t.Decided; d != nil && text == d.origin(swarm) {
		key, whose, next = d.Target.Key, "the key of "+d.Target.Name+", which the next tenure moves to", d
	} else if d := t.Skip; d != nil && text == d.origin(swarm) {
		key, whose, next = d.Target.Key, "the key of "+d.Target.Name+", which the tenure after the next moves to", d
	}
	// A witness cosigns the first checkpoint of any log the host lists, under any note name for its key, so the host
	// could have a log it makes up witnessed under another origin.
	if next == nil && t.Origin != "" && text != t.Origin {
		return nil, nil, fmt.Errorf("checkpoint is of the log %s, and the relay follows the swarm's log %s", text,
			t.Origin)
	}
	pub, err := proto.ParseDIDKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("checkpoint's host key: %w", err)
	}
	vkey, err := note.NewEd25519VerifierKey(name, pub)
	if err != nil {
		return nil, nil, fmt.Errorf("checkpoint's origin: %w", err)
	}
	cp, err := tlog.ParseCheckpoint(raw, vkey, t.Witnesses...)
	if err != nil {
		return nil, nil, fmt.Errorf("checkpoint doesn't verify under %s: %w", whose, err)
	}
	if n := tlog.Cosigners(raw, t.Witnesses); n < t.Quorum {
		return nil, nil, fmt.Errorf("checkpoint has %d of the %d witness cosignatures the swarm's policy needs", n,
			t.Quorum)
	}
	return cp, next, nil
}

// noticeWire is the part of a host.failure or host.move notice the relay reads.
type noticeWire struct {
	Statement struct {
		Swarm    string  `json:"swarm"`
		Tenure   int     `json:"tenure"`
		BaseSize int64   `json:"base_size"`
		BaseRoot string  `json:"base_root"`
		Target   standby `json:"target"`
		Relay    string  `json:"relay,omitempty"`
	} `json:"statement"`
	BaseNote string `json:"base_note"`
}

// decide checks a notice of the next tenure, in a post the relay admitted, against what it holds, as a bridge checks
// the relay's notices: the base note is a final checkpoint of the log it follows (the host's key, the pinned origin,
// the witness quorum) of the statement's size and root, past the tenure's own base; the target is a standby the policy
// of the newest tick it verified names; a host.move comes from its target's key; and the state at the base, by the
// moving leaf the post proves against the state root the base note names, has a host.move to the target taken effect
// for a host.move, and none to another standby for a host.failure, since the rules log no exit but to a move's
// standby once it has. It returns nil for a post that is no notice, and the reason for a notice that doesn't decide.
// The first notice that checks decides, as it does for every bridge.
func (r *Relay) decide(t trust, swarm, id string, meta proto.Meta, m proto.Message, p *Proof) (*decision, error) {
	a, ok := m.Action()
	if !ok || (a.Kind != "host.failure" && a.Kind != "host.move") {
		return nil, nil
	}
	var n noticeWire
	if err := a.Decode(&n); err != nil {
		return nil, fmt.Errorf("it doesn't parse: %v", err)
	}
	x := n.Statement
	prior := t.skipsFromPrior(a.Kind, x.BaseSize, x.BaseRoot)
	switch {
	case t.Inherited:
		return nil, errors.New("the relay took the swarm up from the relay before it, which decided the next tenure")
	case x.Relay != "" && x.Relay != r.VKey():
		return nil, errors.New("it replaces the relay with another, which alone orders it")
	case t.Replacing && (x.Relay == "" || a.Kind != "host.failure"):
		return nil, errors.New("the relay took the swarm up as the replacement of a lost relay, and orders only an " +
			"exit that names it")
	case x.Swarm != swarm || x.Tenure != t.Tenure+1:
		return nil, fmt.Errorf("it is for tenure %d of %s, and the relay follows tenure %d of this swarm", x.Tenure,
			x.Swarm, t.Tenure)
	case prior && x.Target.Key == t.hostKey:
		return nil, errors.New("an exit from the frozen log the host's tenure began at can't go to that host")
	case !prior && (t.Base != nil && x.BaseSize <= t.Base.Size || x.BaseSize < 1):
		return nil, fmt.Errorf("its base of %d entries isn't past the tenure's own", x.BaseSize)
	case a.Kind == "host.move" && meta.Key != x.Target.Key:
		return nil, errors.New("a host.move comes from the standby it names")
	case !slices.Contains(t.Standbys, x.Target):
		return nil, fmt.Errorf("the policy of the newest tick the relay verified names no standby %s", x.Target.Name)
	case t.Origin == "":
		return nil, errors.New("the relay has verified no checkpoint of the swarm's log yet")
	}
	cp, err := r.baseCheckpoint(t, swarm, n.BaseNote, prior)
	if err != nil {
		return nil, fmt.Errorf("its base note: %v", err)
	}
	if cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, errors.New("its base note isn't of the statement's base")
	}
	if err := movingAtBase(cp, p, a.Kind == "host.move", x.Target); err != nil {
		return nil, err
	}
	certified, err := electorateAtBase(cp, p)
	if err != nil {
		return nil, err
	}
	d := &decision{Tenure: x.Tenure, Target: x.Target, Base: logBase{Size: x.BaseSize, Root: x.BaseRoot}, Notice: id,
		Relay: x.Relay, By: r.VKey()}
	if certified && a.Kind == "host.failure" {
		d.Certify, d.StateRoot = true, mustStateRoot(cp)
	}
	// A replacement stands for the handoff it takes over, so a skip may follow it as it follows a winner's host.move.
	d.Handoff = (a.Kind == "host.move" || x.Relay != "") && handoffAtBase(cp, p)
	d.Relays = relaysAtBase(cp, p)
	return d, nil
}

// skipsFromPrior says whether a notice of the next tenure may start from the base of the current one: under a rules-5
// committee, the relay followed a handoff's winner, and an exit that skips the winner's tenure starts from the frozen
// log the host before it signed, as bridges that skipped the winner take it.
func (t *trust) skipsFromPrior(kind string, size int64, root string) bool {
	return t.Prior != nil && kind == "host.failure" && t.Base != nil && size == t.Base.Size && root == t.Base.Root
}

// baseCheckpoint checks a notice's base note: a checkpoint of the log the relay follows (checkCheckpoint), or, for an
// exit that skips the current host's tenure (skipsFromPrior), of the log of the host before it.
func (r *Relay) baseCheckpoint(t trust, swarm, raw string, prior bool) (*tlog.Checkpoint, error) {
	if !prior {
		cp, _, err := r.checkCheckpoint(t, swarm, []byte(raw))
		return cp, err
	}
	text, _, _ := strings.Cut(raw, "\n")
	name, _, _ := strings.Cut(text, "/s/")
	if text != t.Prior.Origin {
		return nil, fmt.Errorf("it is of the log %s, and the tenure began at a checkpoint of %s", text, t.Prior.Origin)
	}
	pub, err := proto.ParseDIDKey(t.Prior.Key)
	if err != nil {
		return nil, fmt.Errorf("the previous host's key: %w", err)
	}
	vkey, err := note.NewEd25519VerifierKey(name, pub)
	if err != nil {
		return nil, err
	}
	cp, err := tlog.ParseCheckpoint([]byte(raw), vkey, t.Witnesses...)
	if err != nil {
		return nil, fmt.Errorf("it doesn't verify under the previous host's key: %w", err)
	}
	if n := tlog.Cosigners([]byte(raw), t.Witnesses); n < t.Quorum {
		return nil, fmt.Errorf("it has %d of the %d witness cosignatures the swarm's policy needs", n, t.Quorum)
	}
	return cp, nil
}

// carried is the takeover of the next tenure a proof shows by its exit's certificate, for a relay that took the swarm
// up as the replacement of a lost one: an exit the lost relay ordered, which the members signed there and posted here
// again (the relay model's Carry). It follows such a takeover whichever relay ordered it, since two exits of one tenure
// can't both have the quorum, once the proof shows the certificate's base by a checkpoint of the log it follows, whose
// state root the certificate is checked against. Nil for any other proof.
func (r *Relay) carried(t trust, swarm string, p *Proof) *decision {
	if !t.Replacing || p == nil || p.Exit == nil || p.BaseNote == "" {
		return nil
	}
	x := p.Exit.Statement
	target := standby(x.Target)
	if x.Swarm != swarm || x.Tenure != t.Tenure+1 || x.Relay != "" && x.Relay != r.VKey() ||
		!slices.Contains(t.Standbys, target) || t.Base != nil && x.BaseSize <= t.Base.Size {
		return nil
	}
	view := t
	view.Decided, view.Skip = nil, nil
	cp, _, err := r.checkCheckpoint(view, swarm, []byte(p.BaseNote))
	if err != nil || cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil
	}
	root, err := cp.StateRoot()
	if err != nil || root == "" {
		return nil
	}
	return &decision{Tenure: x.Tenure, Target: target, Base: logBase{Size: x.BaseSize, Root: x.BaseRoot}, Certify: true,
		StateRoot: root, Relay: x.Relay, Carried: true}
}

// relaysAtBase reads the relays the policy at a notice's base names, from the policy leaf its post proves against the
// state root its base note names, or nil when it proves none.
func relaysAtBase(cp *tlog.Checkpoint, p *Proof) *policyRelays {
	root, err := smt.ParseRoot(mustStateRoot(cp))
	if err != nil || p == nil || p.BasePolicy == nil {
		return nil
	}
	var pol policyWire
	if verifyLeaf(root, "policy", *p.BasePolicy, &pol) != nil {
		return nil
	}
	return &policyRelays{Relay: pol.Relay, Next: pol.NextRelay, Backup: pol.BackupRelay}
}

// handoffAtBase says whether a notice's post proves the handoff leaf of the state at its base found: a rules-5
// committee's handoff froze the log there.
func handoffAtBase(cp *tlog.Checkpoint, p *Proof) bool {
	root, err := smt.ParseRoot(mustStateRoot(cp))
	if err != nil || p == nil || p.Handoff == nil {
		return false
	}
	var h json.RawMessage
	return verifyLeaf(root, "handoff", *p.Handoff, &h) == nil
}

// decideSkip reads a notice posted while a handoff's winner's host.move decides the next tenure and the relay hasn't
// followed the winner, as bridges read it: a notice whose base note is a checkpoint of the winner's tenure (its key and
// origin, the witness quorum) shows the winner served, and nothing after it skips the winner; else the first
// host.failure of the tenure after, from the same frozen log, to a standby other than the winner and the host it
// leaves, decides that tenure. It returns the skip, or whether the notice shows the winner served, or why neither.
func (r *Relay) decideSkip(t trust, swarm, id string, meta proto.Meta, m proto.Message, p *Proof) (*decision, bool,
	error) {
	d := t.Decided
	a, ok := m.Action()
	if !ok || (a.Kind != "host.failure" && a.Kind != "host.move") {
		return nil, false, nil
	}
	var n noticeWire
	if err := a.Decode(&n); err != nil {
		return nil, false, fmt.Errorf("it doesn't parse: %v", err)
	}
	if cp, next, err := r.checkCheckpoint(t, swarm, []byte(n.BaseNote)); err == nil && next == d &&
		cp.Size > d.Base.Size && meta.Key != d.Target.Key {
		return nil, true, nil
	}
	x := n.Statement
	switch {
	case t.Inherited || x.Relay != "" && x.Relay != r.VKey() || t.Replacing && x.Relay == "":
		return nil, false, errors.New("the relay doesn't order this skip")
	case a.Kind != "host.failure" || x.Swarm != swarm || x.Tenure != t.Tenure+2:
		return nil, false, fmt.Errorf("tenure %d is decided, and only an exit of tenure %d may skip it", d.Tenure,
			d.Tenure+1)
	case x.BaseSize != d.Base.Size || x.BaseRoot != d.Base.Root:
		return nil, false, errors.New("it doesn't start from the frozen log the winner's tenure would")
	case x.Target == d.Target:
		return nil, false, errors.New("it names the winner it would skip")
	case !slices.Contains(t.Standbys, x.Target):
		return nil, false, fmt.Errorf("the policy of the newest tick the relay verified names no standby %s",
			x.Target.Name)
	}
	cp, _, err := r.checkCheckpoint(t, swarm, []byte(n.BaseNote))
	if err != nil {
		return nil, false, fmt.Errorf("its base note: %v", err)
	}
	if cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, false, errors.New("its base note isn't of the statement's base")
	}
	if err := movingAtBase(cp, p, false, x.Target); err != nil {
		return nil, false, err
	}
	certified, err := electorateAtBase(cp, p)
	if err != nil {
		return nil, false, err
	}
	s := &decision{Tenure: x.Tenure, Target: x.Target, Base: d.Base, Notice: id, Relay: x.Relay,
		Relays: relaysAtBase(cp, p), By: r.VKey()}
	if certified {
		s.Certify, s.StateRoot = true, mustStateRoot(cp)
	}
	return s, false, nil
}

// decideNext checks a notice of the tenure after prev, a decided tenure the relay doesn't follow yet (no post has
// proved its target's log), as it would once it follows the target: decide on the trust following it. A bridge that
// follows the target takes the first such notice that checks as the next tenure's, whatever log the proof it was
// posted with is of, so the relay takes it too once it follows the target (Then). It returns nil for a post that is
// no notice of that tenure, and the reason for one that doesn't decide.
func (r *Relay) decideNext(t trust, prev *decision, swarm, id string, meta proto.Meta, m proto.Message,
	p *Proof) (*decision, error) {
	a, ok := m.Action()
	var n noticeWire
	if !ok || (a.Kind != "host.failure" && a.Kind != "host.move") || a.Decode(&n) != nil ||
		n.Statement.Tenure != prev.Tenure+1 {
		return nil, nil
	}
	view := t
	view.follow(prev, swarm, t.Relays, r.VKey())
	d, err := r.decide(view, swarm, id, meta, m, p)
	if d != nil {
		d.From = prev.origin(swarm)
	}
	return d, err
}

// provesBase refuses a notice of the next tenure whose base note names a state root while its post lacks the moving or
// the electorate leaf of the state there, or carries one that doesn't verify against that root. Such a notice is
// refused rather than kept: bridges, which don't see a post's proof, would take it as the tenure's first notice while
// the relay couldn't, and the two would follow different notices. One whose base note doesn't check out is kept and
// decides nothing, for bridges as for the relay.
func (r *Relay) provesBase(t trust, swarm string, m proto.Message, p *Proof) error {
	a, ok := m.Action()
	var n noticeWire
	if !ok || (a.Kind != "host.failure" && a.Kind != "host.move") || !r.needsProof(&t) || a.Decode(&n) != nil ||
		n.Statement.Swarm != swarm {
		return nil
	}
	x := n.Statement
	// A notice of the tenure after a decided one is a notice too, which decides it once the relay follows the decided
	// target (Then); under a rules-5 committee, so is an exit that skips a handoff's winner: of the tenure after the
	// winner's, or, once the relay followed the winner, of the next from the base the winner's tenure began at.
	prior := t.skipsFromPrior(a.Kind, x.BaseSize, x.BaseRoot)
	after := t.Decided != nil && x.Tenure == t.Tenure+2
	if x.Tenure != t.Tenure+1 && !after && (t.Skip == nil || x.Tenure != t.Skip.Tenure+1) {
		return nil
	}
	skip := after && t.Decided.Handoff && x.BaseSize == t.Decided.Base.Size
	cp, err := r.baseCheckpoint(t, swarm, n.BaseNote, prior)
	if err != nil {
		return nil
	}
	raw, err := cp.StateRoot()
	root, perr := smt.ParseRoot(raw)
	if err != nil || raw == "" || perr != nil {
		return nil
	}
	leaves := map[string]*Leaf{}
	keys := []string{"moving", exitcert.SummaryKey}
	if p != nil {
		leaves["moving"], leaves[exitcert.SummaryKey], leaves["handoff"] = p.Moving, p.Electorate, p.Handoff
	}
	if prior || skip {
		keys = append(keys, "handoff")
	}
	for _, key := range keys {
		l := leaves[key]
		if l == nil {
			return fmt.Errorf("%w: a notice of the next tenure proves the %s leaf of the state at its base, found or "+
				"absent, against the state root its base note names", ErrNeedProof, key)
		}
		var v json.RawMessage
		if err := verifyLeaf(root, key, *l, &v); err != nil && !errors.Is(err, errAbsent) {
			return fmt.Errorf("%w: the notice's %v", ErrNeedProof, err)
		}
	}
	return nil
}

// electorateAtBase reads the electorate leaf of the state at a notice's base, found or absent, against the state root
// its base note names, and says whether the base runs rules 5, where the state map always holds it. A notice that
// doesn't prove it decides nothing, so that no notice hides an exit from the certificate rules 5 needs.
func electorateAtBase(cp *tlog.Checkpoint, p *Proof) (bool, error) {
	root, err := smt.ParseRoot(mustStateRoot(cp))
	if err != nil {
		return false, fmt.Errorf("its base note's state root: %v", err)
	}
	if p == nil || p.Electorate == nil {
		return false, errors.New("its post doesn't prove the electorate leaf of the state at its base, which shows " +
			"whether an exit there needs a certificate")
	}
	var sum exitcert.Summary
	switch err := verifyLeaf(root, exitcert.SummaryKey, *p.Electorate, &sum); {
	case errors.Is(err, errAbsent):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("its electorate leaf: %v", err)
	}
	return true, nil
}

// mustStateRoot is the state root a base note names; movingAtBase has checked it names one.
func mustStateRoot(cp *tlog.Checkpoint) string {
	raw, _ := cp.StateRoot()
	return raw
}

// movingAtBase checks the moving leaf of the state at a notice's base against the state root its base note names: a
// move to the target that has taken effect for a host.move, and no move, one to the target, or a rules-5 committee's
// handoff (its handoff leaf found) for a host.failure.
// Only the state after the base's entries shows a passed move, which takes effect after the last tick that could.
func movingAtBase(cp *tlog.Checkpoint, p *Proof, move bool, target standby) error {
	raw, err := cp.StateRoot()
	if err != nil || raw == "" {
		return errors.New("its base note names no state root, so the relay can't tell whether a move took effect by " +
			"the base")
	}
	root, err := smt.ParseRoot(raw)
	if err != nil {
		return fmt.Errorf("its base note's state root: %v", err)
	}
	if p == nil || p.Moving == nil {
		return errors.New("its post doesn't prove the moving leaf of the state at its base")
	}
	var moving standby
	switch err := verifyLeaf(root, "moving", *p.Moving, &moving); {
	case errors.Is(err, errAbsent) && move:
		return fmt.Errorf("the state at its base moves to no standby, and a host.move needs its move to %s taken "+
			"effect there", target.Name)
	case errors.Is(err, errAbsent):
		return nil
	case err != nil:
		return fmt.Errorf("its moving leaf: %v", err)
	case moving != target && !move && p.Handoff != nil:
		// A rules-5 committee's handoff: an exit may skip the member it froze the log for, to any member, the host it
		// leaves among them.
		var h struct {
			From string `json:"from"`
		}
		if err := verifyLeaf(root, "handoff", *p.Handoff, &h); err != nil {
			return fmt.Errorf("its handoff leaf: %v", err)
		}
	case moving != target:
		return fmt.Errorf("the state at its base moves to %s, not %s", moving.Name, target.Name)
	}
	return nil
}

var errAbsent = errors.New("the map holds no such leaf")

// verifyLeaf checks a leaf's proof against root and decodes its value into v; errAbsent when the proof shows the key
// holds nothing.
func verifyLeaf(root smt.Hash, key string, l Leaf, v any) error {
	if l.Key != key {
		return fmt.Errorf("proves leaf %q, not %q", l.Key, key)
	}
	var value []byte
	if l.Found {
		var err error
		if value, err = proto.Canonical(l.Value); err != nil {
			return fmt.Errorf("leaf %s: %v", key, err)
		}
	}
	if err := smt.Verify(root, key, l.Found, value, l.Proof); err != nil {
		return fmt.Errorf("leaf %s doesn't verify against the state root", key)
	}
	if !l.Found {
		return errAbsent
	}
	return json.Unmarshal(value, v)
}

// keep records a kept post's verdict in the swarm's trust, and says whether what is saved on disk changed. A verdict
// on the log of the tenure a notice decided moves the relay to that log: its host, origin, base and newest tick, with
// the member cache emptied, since keys verified on the previous host's log may be from past the base.
func (t *trust) keep(v *verdict, swarm, me string) bool {
	if v == nil {
		return false
	}
	// A swarm voted onto a committee from an older genesis: notices are stamped from here on (stamps).
	stamped := v.committee && !t.Stamps
	t.Stamps = t.Stamps || v.committee
	urls := false
	for k, u := range v.wurls {
		if t.WitnessURLs[k] != u {
			urls = true
		}
	}
	if urls {
		// A new map: a trust's copy (trustView) may share the old one.
		m := map[string]string{}
		for k, u := range t.WitnessURLs {
			m[k] = u
		}
		for k, u := range v.wurls {
			m[k] = u
		}
		t.WitnessURLs = m
	}
	// A post's proof is checked against the trust as it was when the post came in, outside the relay's lock, and other
	// posts may have moved the relay on since. A relay replacing a lost one may have replaced the decision the proof was
	// checked against (lostExit): a takeover the proof showed by the quorum's certificate, checked against the state root
	// at its base, still moves it as a carried one does, since two statements of one tenure can't both gather the
	// quorum. A takeover the proof shows by its certificate alone moves it only while that is still the next tenure, and
	// as the decision of it a notice made meanwhile: following it again once another post had would undo the decision
	// made since of the tenure after, and the next notice would decide it again.
	d := v.succeeds
	if d != nil && d.Certify && !d.Carried && t.Replacing && !d.same(t.Decided) && !d.same(t.Skip) {
		d = &decision{Tenure: d.Tenure, Target: d.Target, Base: d.Base, Certify: true, StateRoot: d.StateRoot,
			Relay: d.Relay, Relays: d.Relays, Carried: true}
	}
	if d != nil && d.Carried && t.Decided != nil && d.statement(swarm) == t.Decided.statement(swarm) {
		d = t.Decided
	}
	if d != nil && (d.same(t.Decided) || d.same(t.Skip) || d.Carried && d.Tenure == t.Tenure+1) {
		a := v.anchor
		t.follow(d, swarm, v.relays, me)
		t.Mapped, t.Newest = true, &a
		t.Witnesses, t.Quorum, t.Standbys, t.Relays = v.witnesses, v.quorum, v.standbys, v.relays
		t.members = map[string]seenKey{v.key: v.seen}
		return true
	}
	if t.Origin != "" && v.origin != t.Origin {
		return urls || stamped
	}
	changed := !t.Mapped || t.Origin == "" || stamped
	t.Mapped, t.Origin = true, v.origin
	if t.Newest.before(v.anchor) {
		a := v.anchor
		t.Newest, t.Witnesses, t.Quorum, t.Standbys, t.Relays = &a, v.witnesses, v.quorum, v.standbys, v.relays
		changed = true
		if t.Replacing && v.relays.Relay != nil && v.relays.Relay.VKey == me {
			// A newer tick's policy names this relay the swarm's: the takeover that made it so was followed on a proof
			// against a tick from before it, which named it only the backup. It orders every notice from here.
			t.Replacing = false
		}
	}
	if have, ok := t.members[v.key]; !ok || have.round < v.seen.round {
		t.members[v.key] = v.seen
	}
	return changed || urls
}

// follow moves the trust to the tenure d decided, with relays the policy names there. Following a handoff's winner, a
// skip of its tenure decided meanwhile still decides the next one, from the frozen log the host before it signed; else
// the next tenure's first notice, if one came while the relay waited (Then), decides it. A Then that comes after the
// skip is kept for when the relay follows the skip's target.
func (t *trust) follow(d *decision, swarm string, relays policyRelays, me string) {
	var after *decision
	var before *prior
	if d.same(t.Decided) && d.Handoff {
		before, after = &prior{Key: t.hostKey, Origin: t.Origin, Newest: t.Newest}, t.Skip
	}
	// The relay the takeover leaves the swarm on is the replacement's, else by the policy at the decision's base, when
	// its notice's post proved it: the proof's tick may be from before an earlier takeover that made this relay the
	// swarm's, in a tenure that logged none of its own, and name it only the backup.
	leaves := d.Relay
	if b := d.Relays; leaves == "" && b != nil && b.Next != nil && b.Next.VKey != "" {
		leaves = b.Next.VKey
	} else if leaves == "" && b != nil && b.Next == nil && b.Relay != nil {
		leaves = b.Relay.VKey
	}
	then := t.Then
	if then != nil && d.Carried && then.Base.Size <= d.Base.Size {
		// Checked against the decided takeover of the same log from an earlier base: its base isn't past this tenure's.
		then = nil
	}
	if then != nil && then.By != me && (t.Inherited || t.Replacing) &&
		(leaves == me || relays.Relay != nil && relays.Relay.VKey == me) {
		// A relay taken up from another's note that this takeover makes the swarm's relay orders the tenure after it
		// from its own mailbox, which every member reads then: a then the relay before decided isn't that order.
		then = nil
	}
	if then != nil && after == nil && then.From == d.origin(swarm) {
		after, then = then, nil
	}
	if then != nil && (after == nil || then.From != after.origin(swarm)) {
		then = nil
	}
	host, base := d.Target, d.Base
	t.Tenure, t.Host, t.hostKey, t.Base, t.Decided, t.Evidence = d.Tenure, &host, host.Key, &base, after, nil
	if after != nil && t.NextEvidence != nil && receiptID(t.NextEvidence) == after.Notice {
		t.Evidence = t.NextEvidence // the skip or Then taken over with it is the decision of the next tenure now
	}
	t.NextEvidence = nil
	t.Skip, t.Prior, t.Then, t.Origin = nil, before, then, d.origin(swarm)
	// A relay that took the swarm up from another's note orders the tenures after the one it now follows once it is
	// the swarm's relay: named so, or by a voted change the takeover applied, or by the replacement it decided. Named
	// only as the backup, it still orders only the replacement of the relay that is.
	t.Inherited, t.Replacing = false, false
	if leaves != me && (relays.Relay == nil || relays.Relay.VKey != me) &&
		(relays.Next == nil || relays.Next.VKey != me) && relays.Backup != nil && relays.Backup.VKey == me {
		t.Replacing = true
	}
	if t.Decided == nil {
		// Taken back to the tenure before by a bootstrap (restoreOwn), the relay's own decision of the next one is the
		// tenure's decision again once it follows that tenure.
		var carried *decision
		if d.Carried {
			carried = d
		}
		t.holdOwn(swarm, me, carried, false)
	}
}

func (r *Relay) trustPath(swarm string) string {
	return filepath.Join(r.dir, "swarms", swarm+".trust.json")
}

// trustLocked returns the trust the relay holds for a swarm, read from disk the first time, or nil. Call with r.mu
// held.
func (r *Relay) trustLocked(swarm string) (*trust, error) {
	if t := r.trusts[swarm]; t != nil {
		return t, nil
	}
	raw, err := os.ReadFile(r.trustPath(swarm))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved trust
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", r.trustPath(swarm), err)
	}
	t, err := readGenesis(saved.Genesis)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.trustPath(swarm), err)
	}
	t.Mapped, t.Origin, t.Newest, t.Witnesses, t.Quorum = saved.Mapped, saved.Origin, saved.Newest, saved.Witnesses,
		saved.Quorum
	t.Standbys, t.Tenure, t.Host, t.Base, t.Decided = saved.Standbys, saved.Tenure, saved.Host, saved.Base,
		saved.Decided
	t.Skip, t.Prior, t.Then, t.WitnessURLs = saved.Skip, saved.Prior, saved.Then, saved.WitnessURLs
	t.Relays, t.Pedigree, t.Inherited, t.Replacing = saved.Relays, saved.Pedigree, saved.Inherited, saved.Replacing
	t.Evidence, t.NextEvidence, t.Stamps, t.Own = saved.Evidence, saved.NextEvidence, saved.Stamps, saved.Own
	if t.Host != nil {
		t.hostKey = t.Host.Key
	}
	if len(t.Own) > 0 {
		// An own decision is the relay's only with its notice in the mailbox: a crash may have kept the trust without it.
		b, err := r.box(swarm)
		if err != nil {
			return nil, err
		}
		var own []ownDecision
		for _, o := range t.Own {
			if _, ok := b.lookup(o.D.Notice); ok {
				own = append(own, o)
			}
		}
		t.Own = own
	}
	if t.Decided != nil || t.Skip != nil || t.Then != nil {
		// Saved just before the notice's entry is written: after a crash between the two the mailbox lacks the notice,
		// which no bridge then saw, so it decides nothing. What the relay took over from the note it took the swarm up
		// from (the next tenure's decision, a skip of it or the tenure after, a winner's served mark) is the relay
		// before's, whose notices are in that relay's mailbox: it stays, as it would without the restart.
		b, err := r.box(swarm)
		if err != nil {
			return nil, err
		}
		taken := t.takenUpFrom()
		held := func(id string) bool { _, ok := b.lookup(id); return ok }
		// A decision taken up in place of the note's, the witnessed first notice its evidence showed (notice.go), is
		// the relay before's too.
		kept := func(d *decision) bool {
			return held(d.Notice) || taken.gave(d) != nil || t.Evidence != nil && receiptID(t.Evidence) == d.Notice
		}
		if t.Decided != nil && !kept(t.Decided) {
			t.Decided = nil
		}
		if d := t.Decided; d != nil && d.Served != "" && !held(d.Served) &&
			(taken.gave(d) == nil || taken.gave(d).Served != d.Served) {
			d.Served = ""
		}
		if t.Skip != nil && (t.Decided == nil || !kept(t.Skip)) {
			t.Skip = nil
		}
		if t.Then != nil && !kept(t.Then) || t.Then != nil && (t.Decided == nil ||
			t.Then.From != t.Decided.origin(swarm)) && (t.Skip == nil || t.Then.From != t.Skip.origin(swarm)) {
			t.Then = nil
		}
	}
	r.trusts[swarm] = t
	return t, nil
}

func (r *Relay) saveTrustLocked(swarm string, t *trust) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return durable.WriteFile(r.trustPath(swarm), raw, 0o600)
}

// takenUpFrom is the follow note the relay took the swarm up from, the last of its pedigree, read without its signature,
// which bootstrap checked before the relay kept it; nothing for the genesis's relay.
func (t *trust) takenUpFrom() followBody {
	var b followBody
	if n := len(t.Pedigree); n > 0 {
		text, _, _ := strings.Cut(t.Pedigree[n-1], "\n\n")
		if body, ok := strings.CutPrefix(text, FollowHeader+"\n"); ok {
			json.Unmarshal([]byte(body), &b)
		}
	}
	return b
}

// gave is the note's decision that is d, the same notice deciding the same tenure, or nil.
func (b followBody) gave(d *decision) *decision {
	for _, e := range []*decision{b.Decided, b.Skip, b.Then} {
		if d.same(e) {
			return e
		}
	}
	return nil
}
