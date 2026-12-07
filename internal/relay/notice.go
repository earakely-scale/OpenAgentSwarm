package relay

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A follow note's decision checked against the witnessed mailbox (docs/rules-5/relay-replacement.md, "A follow note
// that lies about its decision"). On a swarm whose genesis is on rules 5 a relay stamps each notice's receipt with its
// place among the notices of its tenure (an ordinal), which every reader checks, and keeps only a notice that decides
// a tenure it holds no decision of: so in its mailbox the decision is the first notice of its tenure, ordinal 0, in a
// history the witnesses cosign. A successor relay inherits a note's decision only on evidence of that (an entry of the
// deciding relay's mailbox under a witnessed checkpoint, NoticeEvidence); a note that claims its decision is that first
// notice while the deciding relay's own witnessed entry shows another one is a lie, and the two are a portable proof.

// noticeLine starts a receipt's ordinal line.
const noticeLine = "notice "

// Ordinal is a notice's place in a mailbox: its statement's tenure, and how many notices of that tenure the mailbox
// holds before it.
type Ordinal struct {
	Tenure int
	K      int64
}

// NoticeTenure is the tenure a message is a notice of: a host.failure or host.move whose statement parses. Relays stamp,
// and readers count, notices by this alone, so both count the same ones.
func NoticeTenure(m proto.Message) (int, bool) {
	a, ok := m.Action()
	if !ok || a.Kind != "host.failure" && a.Kind != "host.move" {
		return 0, false
	}
	var n noticeWire
	if a.Decode(&n) != nil {
		return 0, false
	}
	return n.Statement.Tenure, true
}

// noticeKind is a message's action kind, or "".
func noticeKind(m proto.Message) string {
	if a, ok := m.Action(); ok {
		return a.Kind
	}
	return ""
}

// rawNoticeTenure is NoticeTenure of a message as an entry holds it.
func rawNoticeTenure(raw json.RawMessage) (int, bool) {
	var m proto.Message
	if json.Unmarshal(raw, &m) != nil {
		return 0, false
	}
	return NoticeTenure(m)
}

// parseOrdinal reads a receipt's ordinal line.
func parseOrdinal(line string) (*Ordinal, error) {
	rest, ok := strings.CutPrefix(line, noticeLine)
	f := strings.Split(rest, " ")
	if !ok || len(f) != 2 {
		return nil, errors.New("malformed receipt")
	}
	tenure, err1 := strconv.Atoi(f[0])
	k, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil || k < 0 || strconv.Itoa(tenure) != f[0] || strconv.FormatInt(k, 10) != f[1] {
		return nil, errors.New("malformed receipt")
	}
	return &Ordinal{Tenure: tenure, K: k}, nil
}

// noticeCount counts a mailbox's notices by tenure, as a relay stamps and a reader checks them: once a receipt carried
// an ordinal (stamped), every notice after it must carry its own, and each ordinal is the count before it.
type noticeCount struct {
	n       map[int]int64
	stamped bool
}

// next counts the entry after those counted, holding message raw, and says how its receipt disagrees with the count.
func (c *noticeCount) next(rec Receipt, raw json.RawMessage) error {
	tenure, notice := rawNoticeTenure(raw)
	var err error
	switch o := rec.Notice; {
	case o != nil && !notice:
		err = fmt.Errorf("entry %d's receipt names it a notice of tenure %d, and its message is no notice", rec.Index,
			o.Tenure)
	case o != nil && (o.Tenure != tenure || o.K != c.n[tenure]):
		err = fmt.Errorf("entry %d's receipt names it notice %d of tenure %d, and it is notice %d of tenure %d",
			rec.Index, o.K, o.Tenure, c.n[tenure], tenure)
	case o == nil && notice && c.stamped:
		err = fmt.Errorf("entry %d is a notice of tenure %d whose receipt names no place among that tenure's, after "+
			"the relay began naming them", rec.Index, tenure)
	}
	c.stamped = c.stamped || rec.Notice != nil
	if notice {
		if c.n == nil {
			c.n = map[int]int64{}
		}
		c.n[tenure]++
	}
	return err
}

// stamp is the ordinal a relay stamps on the receipt of an entry holding message m after those counted, or nil.
func (c noticeCount) stamp(m proto.Message) *Ordinal {
	tenure, ok := NoticeTenure(m)
	if !ok {
		return nil
	}
	return &Ordinal{Tenure: tenure, K: c.n[tenure]}
}

func (c noticeCount) clone() noticeCount {
	out := noticeCount{n: map[int]int64{}, stamped: c.stamped}
	for k, v := range c.n {
		out.n[k] = v
	}
	return out
}

// NoticeEvidence is an entry of a relay's mailbox shown on its own: the relay's receipt of it, its message, and the
// receipt's inclusion proof under a checkpoint of the mailbox the relay signed. Beside a follow note it shows the
// note's decision of the next tenure is the first notice of that tenure in the deciding relay's mailbox, in a history
// the witnesses cosigned: the checkpoint carries the witness quorum, and the receipt the ordinal 0.
type NoticeEvidence struct {
	Relay      string          `json:"relay"` // the relay's note key
	Checkpoint string          `json:"checkpoint"`
	Index      int64           `json:"index"`
	Receipt    string          `json:"receipt"`
	Message    json.RawMessage `json:"message"`
	Inclusion  []sumtlog.Hash  `json:"inclusion"`
}

// shownNotice is what evidence shows: the entry's receipt, its message's id, the notice it is, and who signed it.
type shownNotice struct {
	rec    Receipt
	id     string
	kind   string
	key    string
	notice noticeWire
	tenure int
	size   int64 // the checkpoint's
}

// first says whether the entry is the first notice of tenure in its mailbox, by its receipt's ordinal.
func (s *shownNotice) first(tenure int) bool {
	return s.kind != "" && s.tenure == tenure && s.rec.Notice != nil && s.rec.Notice.Tenure == tenure &&
		s.rec.Notice.K == 0
}

// open checks the evidence of the swarm's mailbox on its relay: the checkpoint the relay signed, of its mailbox's
// origin, cosigned by quorum of witnesses, covering the index; the relay's receipt of that index; its inclusion; and
// the message the receipt names, signed by its author for this swarm. kind is "" when the message is no notice.
func (e *NoticeEvidence) open(swarm string, witnesses []string, quorum int) (*shownNotice, error) {
	if e == nil {
		return nil, errors.New("no evidence")
	}
	cp, err := tlog.ParseCheckpoint([]byte(e.Checkpoint), e.Relay, witnesses...)
	if err != nil {
		return nil, fmt.Errorf("its checkpoint: %w", err)
	}
	if cp.Origin != MailboxOrigin(e.Relay, swarm) {
		return nil, fmt.Errorf("its checkpoint is of %q, not this swarm's mailbox", cp.Origin)
	}
	if n := tlog.Cosigners([]byte(e.Checkpoint), witnesses); n < quorum {
		return nil, fmt.Errorf("its checkpoint has %d of the %d witness cosignatures the swarm's policy needs", n, quorum)
	}
	if e.Index < 0 || e.Index >= cp.Size {
		return nil, fmt.Errorf("entry %d is outside its checkpoint's %d", e.Index, cp.Size)
	}
	rec, err := OpenReceipt(e.Receipt, e.Relay)
	if err != nil || rec.Swarm != swarm || rec.Index != e.Index {
		return nil, fmt.Errorf("it carries no receipt of the relay's for entry %d of this swarm's mailbox", e.Index)
	}
	if len(e.Inclusion) > 63 || tlog.CheckInclusion(e.Inclusion, cp.Size, cp.Root, e.Index, rec.Leaf()) != nil {
		return nil, fmt.Errorf("its receipt isn't entry %d of the checkpoint's tree", e.Index)
	}
	var m proto.Message
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return nil, fmt.Errorf("its message: %v", err)
	}
	meta, err := proto.Verify(m)
	if err != nil || meta.Swarm != swarm {
		return nil, errors.New("its message isn't signed for this swarm")
	}
	id, _, err := proto.ID(m)
	if err != nil || id != rec.ID {
		return nil, errors.New("its message isn't the one the receipt names")
	}
	s := &shownNotice{rec: rec, id: id, key: meta.Key, size: cp.Size}
	if tenure, ok := NoticeTenure(m); ok {
		a, _ := m.Action()
		a.Decode(&s.notice)
		s.kind, s.tenure = a.Kind, tenure
	}
	return s, nil
}

// fixes says whether d is the decision the notice makes in what the notice alone fixes: its tenure, target, base and
// relay, a host.move from its target, and for a decision that needs a certificate, the state root its base note names.
// Whether it was a handoff and the relays at its base came with the post's proof, which the mailbox doesn't keep.
func (s *shownNotice) fixes(d *decision) bool {
	x := s.notice.Statement
	if s.kind == "" || d.Notice != s.id || d.Tenure != x.Tenure || d.Target != x.Target || d.Relay != x.Relay ||
		d.Base != (logBase{Size: x.BaseSize, Root: x.BaseRoot}) || s.kind == "host.move" && s.key != x.Target.Key {
		return false
	}
	if d.Certify {
		cp, err := tlog.ParseCheckpointText(strings.SplitN(s.notice.BaseNote, "\n\n", 2)[0] + "\n")
		if err != nil {
			return false
		}
		root, err := cp.StateRoot()
		if err != nil || root != d.StateRoot {
			return false
		}
	}
	return true
}

// noticeClaim is a relay's claim, in its follow note, that its decision of the next tenure is the first notice of
// that tenure in its mailbox: the entry's index, and a checkpoint of the mailbox the witness quorum cosigned that
// covers it. A relay claims its own decision only once its receipt of the notice says ordinal 0, so an honest relay
// never claims a notice another of that tenure came before.
type noticeClaim struct {
	Index      int64  `json:"index"`
	Checkpoint string `json:"checkpoint"`
}

// noteLie checks a proof that a follow note lies about its decision (Fork with Note): the relay signed the note,
// whose decision of the next tenure it decided itself and claims is the first notice of that tenure in its mailbox at
// an index; and the entry, under a checkpoint the relay signed, is a notice of that tenure before that index, or the
// entry at that index, which is another message, or not the notice its receipt's ordinal 0 makes the first, or one
// whose statement isn't the decision's. Nil means the note lies.
func (f Fork) noteLie() error {
	body, err := openFollow(f.Note, f.Relay)
	if err != nil {
		return fmt.Errorf("the note: %w", err)
	}
	d := body.Decided
	switch {
	case body.Swarm != f.Swarm:
		return fmt.Errorf("the note is of swarm %s", body.Swarm)
	case d == nil || d.By != f.Relay || d.Witnessed == nil:
		return errors.New("the note claims no decision of its own relay as the first notice of its tenure")
	case f.Entry == nil || f.Entry.Relay != f.Relay:
		return errors.New("the proof carries no entry of the note's relay's mailbox")
	}
	s, err := f.Entry.open(f.Swarm, nil, 0)
	if err != nil {
		return fmt.Errorf("the entry: %w", err)
	}
	claim := d.Witnessed.Index
	switch {
	case s.kind != "" && s.tenure == d.Tenure && f.Entry.Index < claim:
		return nil // an earlier notice of the tenure
	case f.Entry.Index == claim && (!s.first(d.Tenure) || !s.fixes(d)):
		return nil // the claimed entry isn't the decision's notice, first of its tenure
	}
	return errors.New("the entry agrees with the note's decision")
}

// evidenceOf is the evidence of the entry at index i of a mailbox b, under checkpoint cp of size n. Call with r.mu
// held.
func evidenceOf(b *mailbox, vkey string, i int64, cp []byte, n int64) (*NoticeEvidence, error) {
	if b == nil || i < 0 || i >= n || n > b.tree.Size() {
		return nil, errors.New("no such entry")
	}
	proof, err := b.tree.InclusionProof(n, i)
	if err != nil {
		return nil, err
	}
	e := b.entries[i]
	return &NoticeEvidence{Relay: vkey, Checkpoint: string(cp), Index: i, Receipt: e.Receipt,
		Message: append(json.RawMessage(nil), e.Message...), Inclusion: proof}, nil
}

// builtDecision is the decision a notice makes as far as the notice alone fixes it (fixes), for a relay that inherits
// the witnessed first notice of a tenure in place of a note's decision: its base note checked against the trust the
// relay takes the swarm up with; an exit certified, as one at a rules-5 base is, against the state root it names; a
// host.move, or a replacement, a handoff, as a rules-5 committee's are.
func (r *Relay) builtDecision(t *trust, swarm string, s *shownNotice, ev *NoticeEvidence) (*decision, error) {
	x := s.notice.Statement
	if s.kind == "" || x.Swarm != swarm || s.kind == "host.move" && s.key != x.Target.Key {
		return nil, errors.New("it is no notice of this swarm")
	}
	prior := t.skipsFromPrior(s.kind, x.BaseSize, x.BaseRoot)
	cp, err := r.baseCheckpoint(*t, swarm, s.notice.BaseNote, prior)
	if err != nil {
		return nil, fmt.Errorf("its base note: %v", err)
	}
	if cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, errors.New("its base note isn't of the statement's base")
	}
	d := &decision{Tenure: x.Tenure, Target: x.Target, Base: logBase{Size: x.BaseSize, Root: x.BaseRoot}, Notice: s.id,
		Relay: x.Relay, Handoff: s.kind == "host.move" || x.Relay != "", By: ev.Relay,
		Witnessed: &noticeClaim{Index: ev.Index, Checkpoint: ev.Checkpoint}}
	if s.kind == "host.failure" {
		root, err := cp.StateRoot()
		if err != nil || root == "" {
			return nil, errors.New("its base note names no state root to check its certificate against")
		}
		d.Certify, d.StateRoot = true, root
	}
	return d, nil
}

// builtSkip is the skip a notice makes of the winner of t's decision of the next tenure, as far as the notice alone
// fixes it, for a relay that inherits the witnessed first notice of the tenure after in place of a note's: an exit of
// that tenure from the decision's frozen base, to another member, its base note checked against the trust the relay
// takes the swarm up with, certified against the state root it names, as an exit at a rules-5 base is.
func (r *Relay) builtSkip(t *trust, swarm string, s *shownNotice, ev *NoticeEvidence) (*decision, error) {
	d, x := t.Decided, s.notice.Statement
	switch {
	case s.kind != "host.failure" || x.Swarm != swarm:
		return nil, errors.New("it is no exit of this swarm")
	case d == nil || !d.Handoff || x.Tenure != d.Tenure+1:
		return nil, errors.New("it skips no winner the relay holds")
	case x.BaseSize != d.Base.Size || x.BaseRoot != d.Base.Root || x.Target == d.Target:
		return nil, errors.New("it doesn't skip the winner from the frozen log the winner's tenure would begin at")
	}
	cp, err := r.baseCheckpoint(*t, swarm, s.notice.BaseNote, false)
	if err != nil {
		return nil, fmt.Errorf("its base note: %v", err)
	}
	if cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, errors.New("its base note isn't of the statement's base")
	}
	root, err := cp.StateRoot()
	if err != nil || root == "" {
		return nil, errors.New("its base note names no state root to check its certificate against")
	}
	return &decision{Tenure: x.Tenure, Target: x.Target, Base: d.Base, Notice: s.id, Relay: x.Relay, By: ev.Relay,
		Certify: true, StateRoot: root, Witnessed: &noticeClaim{Index: ev.Index, Checkpoint: ev.Checkpoint}}, nil
}
