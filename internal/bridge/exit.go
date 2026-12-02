package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// DefaultStallAfter is how long the host may go without a new final checkpoint while messages wait before a bridge
// counts it as failed.
const DefaultStallAfter = 10 * time.Minute

// ExitCert is a complete exit certificate: a statement two-thirds of the exit electorate's principals signed.
type ExitCert struct {
	Statement  state.ExitStatement `json:"statement"`
	Signatures []proto.Message     `json:"signatures"`
}

// exitNotice is a relay message that proposes the next tenure: a member's host.failure, why its bridge finds the host
// failed, with the base (a final checkpoint the host signed) and target an exit would use; or the target standby's
// host.move, announcing a passed move at the frozen log. The first one a bridge can check decides for everyone.
type exitNotice struct {
	Kind      string              `json:"kind"`
	Statement state.ExitStatement `json:"statement"`
	BaseNote  string              `json:"base_note"`
	Proof     *FraudProof         `json:"proof,omitempty"`
	Move      bool                `json:"-"` // a host.move: the move's standby announcing a passed move
}

// FraudProof names an entry the host logged that the rules refuse: a host that applied the rules would never have
// logged it, and its checkpoints commit to it, so any replica can check the claim against its own log.
type FraudProof struct {
	Index  int64  `json:"index"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// stallAfter is how long the host may stall before this bridge counts it as failed.
func (b *Bridge) stallAfter() time.Duration {
	if d, err := time.ParseDuration(b.cfg.StallAfter); err == nil && d > 0 {
		return d
	}
	return DefaultStallAfter
}

// failureLocked is this bridge's own finding that the host failed, or "". Call with b.mu held.
func (b *Bridge) failureLocked() string {
	if b.upgrade != "" {
		return "" // stopped for newer rules: this replica can't judge the host until oas is upgraded
	}
	if len(b.omissions) > 0 {
		return "omission"
	}
	if b.forkSeen {
		return "fork"
	}
	if b.fraud != nil {
		return "fraud"
	}
	stall := b.stallAfter()
	waiting := b.pending != nil
	// Under rules 5 a relayed message waits until a final checkpoint covers it, not only until the host logs it: a host
	// that logs messages and never has its checkpoints witnessed stalls.
	final := sizeOf(b.cp)
	for _, r := range b.relayed {
		waiting = waiting || r.Status == "waiting" || (b.st.RulesIn() >= 5 && r.Status == "logged" && r.Logged >= final)
	}
	if waiting && !b.lastAdvance.IsZero() && time.Since(b.lastAdvance) > stall {
		return "stall"
	}
	if b.frozenLocked(stall) {
		return "stall"
	}
	return b.committeeFailureLocked()
}

// committeeFailureLocked is a rules-5 committee's own finding against the host, as drand (read by this bridge) has
// it: the host is handoff_rounds past the later of its term's end and the round this bridge first read in its tenure
// without an epoch.end, or the log is frozen by an epoch.end and no notice of the next tenure decided it
// handoff_rounds after this bridge first read drand since. Call with b.mu held.
func (b *Bridge) committeeFailureLocked() string {
	c := b.st.CommitteeOn()
	if c == nil || b.drandRound == 0 || b.upgrade != "" || b.hostSize > b.entries.len() {
		return ""
	}
	switch {
	case b.st.Moving == nil:
		end, _ := b.st.TermEnd()
		if b.tenureDrand > 0 {
			end = max(end, b.tenureDrand)
		}
		if b.drandRound > satAdd(end, c.Handoff()) {
			return "handoff"
		}
	case b.st.Handoff != nil && b.firstNotice == nil && b.handoffDrand > 0:
		if b.drandRound > satAdd(b.handoffDrand, c.Handoff()) {
			return "handoff"
		}
	}
	return ""
}

func satAdd(a, b uint64) uint64 {
	if c := a + b; c >= a {
		return c
	}
	return ^uint64(0)
}

// drandEvery is how often pollDrand reads drand: a minute, or under a rules-5 committee a quarter of handoff_rounds
// (at least a second), so a term's end or a stalled handoff is found within that.
func (b *Bridge) drandEvery() time.Duration {
	if b.DrandEvery > 0 {
		return b.DrandEvery
	}
	b.mu.Lock()
	c := b.st.CommitteeOn()
	b.mu.Unlock()
	if c == nil {
		return time.Minute
	}
	return min(time.Minute, max(time.Second, time.Duration(c.Handoff())*proto.DrandPeriod*time.Second/4))
}

// frozenLocked reports whether the host stopped the swarm's clock: this replica holds everything the host signed,
// the state waits on the clock (a lease, a proposal's window, an upgrade), and drand has moved more than stall past
// the last tick. A host that freezes time keeps a claim from lapsing and a proposal from closing without anyone's
// message waiting, so the waiting-message check alone misses it. drand's own round, not this machine's clock, is
// the measure: during a drand outage the host can't tick either, and nobody is at fault. A passed host.move stops
// the host's ticks, and a replica frozen at newer rules stops its round, so neither counts. A host that hasn't
// ticked in its tenure (a new swarm's, or the standby an exit moved to, whose replica still has the old host's last
// round) is measured from drand's round when this bridge first read it in that tenure. Call with b.mu held.
func (b *Bridge) frozenLocked(stall time.Duration) bool {
	if b.drandRound == 0 || b.hostSize > b.entries.len() || b.entries.bad > 0 || b.entries.missing > 0 ||
		b.st.Moving != nil || b.upgrade != "" || !b.st.NeedsTick() {
		return false
	}
	last := b.st.Round
	if b.untickedTenure {
		if b.tenureDrand == 0 {
			return false
		}
		last = max(last, b.tenureDrand)
	}
	return b.drandRound > last+uint64(stall/(proto.DrandPeriod*time.Second))
}

// lagCheck is a tick, received as the newest entry, that fixed review draws' rounds (rules 4): the first draw round
// of each submission it scheduled should still be to come when the host logged it.
type lagCheck struct {
	index int64
	round uint64
	at    time.Time
	tasks []string
	first []uint64 // each task's first draw round
}

// checkLagLocked raises TICKS LAG for each pending check that fixed a first draw round drand had already reached: the
// host knew that round's randomness, so it could have chosen whom it draws. A submission's draws count from the later
// of the tick's round and the round its author read (seen_round), so a tick that lags drand gains nothing against an
// author who names a fresh round, and is flagged only when the host held the submission, or the tick, until drand
// reached its first draw. drand is measured at the tick's receipt, which only overstates it. latest was drand's
// round at now. Call with b.mu held.
func (b *Bridge) checkLagLocked(latest uint64, now time.Time) {
	for _, c := range b.lagChecks {
		then := latest - min(latest, uint64(now.Sub(c.at)/(proto.DrandPeriod*time.Second)))
		var seen []string
		for i, t := range c.tasks {
			if then >= c.first[i] {
				seen = append(seen, fmt.Sprintf("%s (first drawn at round %d)", t, c.first[i]))
			}
		}
		if len(seen) > 0 {
			b.alarm(fmt.Sprintf("TICKS LAG: the tick at entry %d fixed the review draws of %s at round %d, while "+
				"drand was at round %d or later: the host could already see the first draw's randomness", c.index,
				strings.Join(seen, ", "), c.round, then))
		}
	}
	b.lagChecks = nil
}

// drandReading is a drand round and its signature, verified under key, the swarm's beacon key when read.
type drandReading struct {
	round uint64
	sig   string
	key   string
}

// drandClientLocked is this bridge's drand client, or nil for a membership that names no drand. Call with b.mu held.
func (b *Bridge) drandClientLocked() *drand.Client {
	if b.cfg.DrandURL == "" {
		return nil
	}
	if b.drand == nil {
		b.drand = drand.New(b.cfg.DrandURL)
	}
	return b.drand
}

// noteDrandLocked keeps latest as the round a rules-4 task.submit names (seen_round) if it verifies under key, the
// swarm's beacon key, and says whether it did. Call with b.mu held.
func (b *Bridge) noteDrandLocked(latest drand.Beacon, key string) bool {
	if beacon.VerifyHex(key, latest.Round, latest.Signature) != nil {
		return false
	}
	if b.seenDrand.key != key || latest.Round > b.seenDrand.round {
		b.seenDrand = drandReading{round: latest.Round, sig: latest.Signature, key: key}
	}
	return true
}

// seenRound adds to a rules-4 task.submit, or a rules-5 task.review, the drand round this bridge read last, with its
// signature (seen_round and seen_signature), reading drand first: the submission's draws, or the review's audit
// draw, then count from no earlier than that round, whatever the round of the tick that schedules them. A bridge with
// no reading verified under the swarm's beacon adds nothing.
func (b *Bridge) seenRound(ctx context.Context, kind string, action map[string]any) map[string]any {
	if _, named := action["seen_round"]; named {
		return action
	}
	b.mu.Lock()
	if b.st.RulesIn() < 4 || (kind == "task.review" && b.st.RulesIn() < 5) {
		b.mu.Unlock()
		return action
	}
	key, c := b.st.BeaconKey(), b.drandClientLocked()
	b.mu.Unlock()
	if c != nil {
		rctx, cancel := context.WithTimeout(ctx, proto.DrandPeriod*time.Second)
		latest, err := c.Latest(rctx)
		cancel()
		if err == nil {
			b.mu.Lock()
			b.noteDrandLocked(latest, key)
			b.mu.Unlock()
		}
	}
	b.mu.Lock()
	r := b.seenDrand
	b.mu.Unlock()
	if r.round == 0 || r.key != key {
		return action
	}
	out := maps.Clone(action)
	out["seen_round"], out["seen_signature"] = r.round, r.sig
	return out
}

// pollDrand records drand's latest round for frozenLocked, at most once a minute, for a membership that names drand,
// and at once while a tick that fixed review draws waits to be checked against it.
func (b *Bridge) pollDrand(ctx context.Context) {
	b.mu.Lock()
	checks := len(b.lagChecks) > 0
	c := b.drandClientLocked()
	b.mu.Unlock()
	if c == nil || (time.Since(b.drandAt) < b.drandEvery() && !checks) {
		return
	}
	b.drandAt = time.Now()
	latest, err := c.Latest(ctx)
	if err != nil {
		return
	}
	b.mu.Lock()
	key := ""
	if b.st.RulesIn() >= 4 {
		key = b.st.BeaconKey()
	}
	// Under rules 4 the swarm pins its chain's key, so a beacon that isn't the chain's can't make a host look stalled;
	// nor can it measure a tick, so the ticks waiting for one are dropped rather than kept for every later poll.
	if key != "" && !b.noteDrandLocked(latest, key) {
		b.lagChecks = nil
		b.mu.Unlock()
		return
	}
	b.drandRound = max(b.drandRound, latest.Round)
	if b.untickedTenure && b.tenureDrand == 0 {
		b.tenureDrand = latest.Round
	}
	if b.frozenAt > 0 && b.handoffDrand == 0 {
		b.handoffDrand = latest.Round
	}
	b.checkLagLocked(latest.Round, time.Now())
	frozen := b.frozenLocked(b.stallAfter())
	at := b.st.Round
	b.mu.Unlock()
	if frozen && !b.frozenSaid {
		b.frozenSaid = true
		b.alarm(fmt.Sprintf("FROZEN CLOCK: the host's last tick is at drand round %d, drand is at %d, and the swarm "+
			"has a lease, a proposal or an upgrade waiting on the clock", at, latest.Round))
	} else if !frozen {
		b.frozenSaid = false
	}
}

// stateAtLocked replays the first n entries into a fresh state. Call with b.mu held.
func (b *Bridge) stateAtLocked(n int64) (*state.State, error) {
	if b.exitState != nil && b.exitStateAt == n {
		return b.exitState, nil
	}
	if b.st.RulesIn() >= 5 && n == b.entries.len() && b.entries.bad == 0 && b.frozen == nil {
		// The base is the whole replica, as a committee's handoff's is every epoch: its state is the replica's, which a
		// copy gives without replaying the log.
		b.exitState, b.exitStateAt = b.st.Clone(), n
		return b.exitState, nil
	}
	st := b.newState()
	r := b.entries.reader(&b.tree)
	defer r.close()
	for i := int64(0); i < n && i < b.entries.len(); i++ {
		e, err := r.entry(i)
		if err != nil {
			return nil, err
		}
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			st.ApplyTx(i, e.ID, m)
		}
	}
	b.exitState, b.exitStateAt = st, n
	return st, nil
}

// checkProofLocked checks a fraud proof another member posted against this replica, once each, and says whether it
// holds: this log has that entry and the rules refused it here too. Call with b.mu held.
func (b *Bridge) checkProofLocked(author string, p *FraudProof) {
	if p == nil || author == b.cfg.Agent {
		return
	}
	key := fmt.Sprintf("%s %d", author, p.Index)
	if b.proofsChecked[key] || p.Index >= b.entries.len() {
		return // not checked yet, or not until this replica holds the entry
	}
	if b.proofsChecked == nil {
		b.proofsChecked = map[string]bool{}
	}
	b.proofsChecked[key] = true
	if f := b.frozen; f != nil && p.Index > f.at && !b.refused[p.Index] {
		b.log.Printf("%s says the host's entry %d breaks the rules (%s); this oas can't check that under rules %d",
			author, p.Index, p.Reason, f.rules)
		return
	}
	if b.holdsLocked(p.Index, p.ID) && b.refused[p.Index] {
		b.alarm(fmt.Sprintf("FRAUD: %s proved the host logged entry %d, which the rules refuse (%s); this replica "+
			"agrees", author, p.Index, p.Reason))
		return
	}
	b.alarm(fmt.Sprintf("FALSE FRAUD PROOF: %s says the host's entry %d breaks the rules (%s), but it replays here",
		author, p.Index, p.Reason))
}

// baseNoteLocked checks a notice's base note on its own, without entries: a final checkpoint the host signed (and its
// witnesses cosigned, as the policy asks) of the base's size and root, naming the next tenure of this swarm. Call with
// b.mu held.
func (b *Bridge) baseNoteLocked(n exitNotice) (*tlog.Checkpoint, bool) {
	x := n.Statement
	if x.Swarm != b.cfg.SwarmID || x.Tenure != b.st.Tenure+1 || x.BaseSize < 1 {
		return nil, false
	}
	witnesses, quorum := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint([]byte(n.BaseNote), b.cfg.HostVKey, witnesses...)
	if err != nil || cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, false
	}
	return cp, tlog.Cosigners([]byte(n.BaseNote), witnesses) >= quorum
}

// checkNoticeLocked validates a notice against this replica: the base note checks out (baseNoteLocked), its root
// matches this bridge's own entries and the state root it names, if any, this replica's state at the base, and the
// target is a standby the policy names; a move's notice needs the state at the base to be moving to its target, and
// an exit's needs it to be moving nowhere else. It returns false while this bridge lacks the entries to check. Call
// with b.mu held.
func (b *Bridge) checkNoticeLocked(n exitNotice) bool {
	x := n.Statement
	cp, ok := b.baseNoteLocked(n)
	if !ok || x.BaseSize > b.tree.Size() {
		return false
	}
	root, err := b.tree.Root(x.BaseSize)
	if err != nil || root != cp.Root {
		return false
	}
	named := false
	for _, sb := range b.st.Policy.Standbys {
		named = named || sb == x.Target
	}
	if !named || !b.baseStateLocked(cp) {
		return false
	}
	if !n.Move && (b.st.Moving == nil || *b.st.Moving == x.Target) {
		return true
	}
	st, err := b.stateAtLocked(x.BaseSize)
	if err != nil {
		return false
	}
	if n.Move {
		return st.Moving != nil && *st.Moving == x.Target
	}
	// An exit whose base includes a passed move goes only to the move's standby, as State.hostExit checks: one to
	// another standby could never be logged, and as the first notice it would hold the move up for good. Under a
	// rules-5 committee an exit from a handoff's frozen log may skip the incoming member, to any other but the host it
	// leaves.
	if st.Handoff != nil && st.CommitteeOn() != nil {
		return x.Target.Key != st.HostKey
	}
	return st.Moving == nil
}

// progressExit moves an exit or a move along. The relay's first notice of the next tenure decides between them for
// every bridge: a member's host.failure starts an exit, which this bridge signs once per tenure if it found the
// failure too and follows once two-thirds signed; a standby's host.move announces a passed move, which this bridge
// follows once it holds the frozen log. With no notice yet, it posts one if it finds the host failed. A swarm without
// a relay can't exit, and follows a passed move alone.
func (b *Bridge) progressExit(ctx context.Context) {
	b.mu.Lock()
	relayed := b.st.Policy.Relay != nil
	b.mu.Unlock()
	if !relayed {
		if cert := b.MoveCertificate(); cert != nil {
			b.tryRepoint(ctx, *cert)
		}
		return
	}
	b.mu.Lock()
	if b.exitSigned != nil && b.exitSigned.Tenure <= b.st.Tenure {
		// The exit it records was taken: tryRepoint stopped between writing the config and removing the record.
		b.exitSigned = nil
		os.Remove(filepath.Join(b.Dir, "exit-signed.json"))
	}
	finding := b.failureLocked()
	var notice, behind *exitNotice
	var sigs []proto.Message
	for _, r := range b.exitMsgs {
		a, _ := r.m.Action()
		switch a.Kind {
		case "host.failure", "host.move":
			var n exitNotice
			if a.Decode(&n) != nil {
				continue
			}
			n.Move = a.Kind == "host.move"
			if n.Move {
				if r.key != n.Statement.Target.Key {
					continue // only the move's standby announces it
				}
			} else if mem := b.st.Members[r.Author]; mem == nil || mem.Left || mem.Removed || mem.Key != r.key {
				continue // only a current member's notice can fix an exit's base
			} else {
				b.checkProofLocked(r.Author, n.Proof)
			}
			if notice != nil || behind != nil {
				continue
			}
			if b.checkNoticeLocked(n) {
				notice = &n
			} else if _, ok := b.baseNoteLocked(n); ok && n.Statement.BaseSize > b.tree.Size() {
				behind = &n // the first notice names a base past this replica: fetch up to it, then check it
			}
		case "exit.sign":
			sigs = append(sigs, r.m)
		}
	}
	b.firstNotice = notice
	if behind != nil {
		b.firstNotice = behind
	}
	if behind != nil {
		b.mu.Unlock()
		b.fetchCarried(ctx, behind.Statement)
		return
	}
	if notice != nil {
		// The base note is a final checkpoint of this host, checked against these entries: one the host may no longer
		// serve, which keeps this member's proof of membership to a rules-4 relay as fresh as the base.
		if cp, ok := b.baseNoteLocked(*notice); ok {
			b.keepCheckpointLocked(notice.BaseNote, cp)
		}
	}
	if notice != nil && notice.Move {
		b.mu.Unlock()
		if cert := b.followMove(notice.Statement); cert != nil {
			b.tryRepoint(ctx, *cert)
		}
		return
	}
	tenure := b.st.Tenure
	cert := b.exitCert
	b.mu.Unlock()
	if cert != nil {
		b.tryRepoint(ctx, *cert)
		return
	}
	if notice == nil {
		if finding != "" && !b.noticePosted {
			b.postNotice(ctx, finding, tenure)
		}
		return
	}
	b.mu.Lock()
	base, err := b.stateAtLocked(notice.Statement.BaseSize)
	if err != nil {
		b.mu.Unlock()
		b.log.Printf("exit: replaying to the base: %v", err)
		return
	}
	me := b.st.Members[b.cfg.Agent]
	// A statement recorded as signed but not on the relay is one a crash stopped between the record and the post:
	// signing it again is the same signature, not a second exit.
	posted := false
	for _, m := range sigs {
		if meta, err := m.SwarmMeta(); err == nil && meta.Author == b.cfg.Agent {
			posted = true
		}
	}
	unposted := b.exitSigned != nil && *b.exitSigned == notice.Statement && !posted
	signing := finding != "" && (b.exitSigned == nil || unposted) && me != nil
	if signing {
		signing = base.ExitVoter(me.ID)
	}
	b.mu.Unlock()
	if signing && b.targetHolds(ctx, notice.Statement) {
		if m, err := b.exitSignature(notice.Statement, base.RulesIn()); err == nil {
			// Recorded before it is posted: a crash after the post must not leave a restart free to sign another
			// exit in this tenure.
			x := notice.Statement
			raw, _ := json.Marshal(x)
			if err := durable.WriteFile(filepath.Join(b.Dir, "exit-signed.json"), raw, 0o600); err != nil {
				b.log.Printf("exit: can't record the signature, so not signing: %v", err)
			} else {
				b.mu.Lock()
				b.exitSigned = &x
				b.mu.Unlock()
				if _, err := b.postToRelay(ctx, m); err == nil {
					sigs = append(sigs, m)
					b.log.Printf("exit: signed the exit to %s at base %d", x.Target.Name, x.BaseSize)
				}
			}
		}
	}
	b.mu.Lock()
	if signed, of, ok := base.ExitQuorum(notice.Statement, sigs); ok {
		var keep []proto.Message
		for _, m := range sigs {
			if len(base.ExitSigners(notice.Statement, []proto.Message{m})) == 1 {
				keep = append(keep, m)
			}
		}
		b.exitCert = &ExitCert{Statement: notice.Statement, Signatures: keep}
		b.alarm(fmt.Sprintf("EXIT: %d of %d voting principals signed to leave the host for standby %s at entry %d",
			signed, of, notice.Statement.Target.Name, notice.Statement.BaseSize))
	}
	cert = b.exitCert
	b.mu.Unlock()
	if cert != nil {
		b.tryRepoint(ctx, *cert)
	}
}

// MoveCertificate is the statement a passed host.move implies, once this replica holds the whole frozen log: its base
// is every entry, since nothing but the new host's host.exit may follow the move. A vote, not signatures, carries it.
func (b *Bridge) MoveCertificate() *ExitCert {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.Moving == nil {
		return nil
	}
	root, err := b.tree.Root(b.tree.Size())
	if err != nil {
		return nil
	}
	return &ExitCert{Statement: state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: b.st.Tenure + 1,
		BaseSize: b.tree.Size(), BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: *b.st.Moving}}
}

// followMove is the move this bridge follows once the relay's first notice of the next tenure is x, a host.move it
// checked: under rules 5 the notice's own statement, whose base holds the frozen log and may stop short of this
// replica's, when the old host logged entries the rules refuse after the freeze (each replica holds a different number
// of them, and every one must follow the one notice); before, the move this replica's whole frozen log implies, if
// that is x.
func (b *Bridge) followMove(x state.ExitStatement) *ExitCert {
	b.mu.Lock()
	five := b.st.RulesIn() >= 5 && b.movedAt > 0 && x.BaseSize >= b.movedAt
	b.mu.Unlock()
	if five {
		return &ExitCert{Statement: x}
	}
	if cert := b.MoveCertificate(); cert != nil && cert.Statement == x {
		return cert
	}
	return nil
}

// ExitCertificate is the complete exit certificate this bridge holds, if any.
func (b *Bridge) ExitCertificate() *ExitCert {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exitCert == nil {
		return nil
	}
	c := *b.exitCert
	return &c
}

// fetchCarried fills this replica up to a notice's base from its target: from the swarm the target serves once it has
// taken it over, and before that from the target's cosigned copy, so a replica short of the base can check the notice
// and sign it. Every entry is checked as any entry is; the base's checkpoint then decides.
func (b *Bridge) fetchCarried(ctx context.Context, x state.ExitStatement) {
	u := b.swarmURL()
	handle := u[strings.LastIndex(u, "/s/")+3:]
	from := b.EntryCount()
	target := strings.TrimSuffix(x.Target.URL, "/")
	batch := b.carried(ctx, fmt.Sprintf("%s/s/%s/entries?from=%d&limit=%d", target, handle, from, x.BaseSize-from))
	if len(batch) == 0 {
		batch = b.carried(ctx, fmt.Sprintf("%s/standby/v1/%s/entries?from=%d&limit=%d", target, b.cfg.SwarmID, from,
			x.BaseSize-from))
	}
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	for _, e := range batch {
		if e.Index >= x.BaseSize {
			break
		}
		if err := b.applyEntry(e, 0); err != nil {
			b.log.Printf("exit: an entry the new host carried: %v", err)
			return
		}
	}
}

// maxCarriedPages bounds how many pages of a standby's copy postNotice fetches to reach the base it would propose.
const maxCarriedPages = 100

// carried fetches a page of entries a notice's target serves, or none.
func (b *Bridge) carried(ctx context.Context, url string) []host.Entry {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var batch []host.Entry
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&batch) != nil {
		return nil
	}
	return batch
}

// ClaimMove is for the standby a passed move names, x (MoveCertificate's statement), once its cosigned copy of held
// entries holds the frozen log: it returns the statement of the move this standby may take the swarm over by, and
// whether it may. With a relay, that is when the relay's first notice of the next tenure is this standby's host.move;
// until any notice of that tenure is there, it posts one (note is the checkpoint it cosigned). An exit notice first
// means the move lost, and the swarm follows the exit. Without a relay no exit can start. Under rules 5 the move's base
// is the cosigned copy, not the whole replica, which may hold entries the old host logged after the freeze that the
// rules refuse: the note is of that size, and every replica follows the notice's base.
func (b *Bridge) ClaimMove(ctx context.Context, x state.ExitStatement, held int64, note []byte) (state.ExitStatement,
	bool) {
	b.mu.Lock()
	relayed, first, claimed := b.st.Policy.Relay != nil, b.firstNotice, b.moveClaimed
	five := b.st.RulesIn() >= 5 && b.movedAt > 0
	if five && held >= b.movedAt && held < x.BaseSize {
		if root, err := b.tree.Root(held); err == nil {
			x.BaseSize, x.BaseRoot = held, base64.StdEncoding.EncodeToString(root[:])
		}
	}
	b.mu.Unlock()
	switch {
	case !relayed:
		return x, held >= x.BaseSize
	case first != nil:
		won := first.Move && first.Statement.Tenure == x.Tenure && first.Statement.Target == x.Target &&
			(first.Statement == x || five) && held >= first.Statement.BaseSize
		return first.Statement, won
	case claimed:
		return x, false // posted; it decides once this bridge reads it back
	case held < x.BaseSize:
		return x, false // the cosigned copy doesn't hold the frozen log yet
	}
	m, err := b.signedOutOfChain(map[string]any{"oas": "host.move", "statement": x, "base_note": string(note)})
	if err != nil {
		return x, false
	}
	if _, err := b.postToRelay(ctx, m); err == nil {
		b.mu.Lock()
		b.moveClaimed = true
		b.mu.Unlock()
		b.log.Printf("move: announced taking the swarm over at base %d", x.BaseSize)
	}
	return x, false
}

// postNotice posts a failure notice naming the first standby that answers as the target and the checkpoint that
// standby cosigned as the base: a final checkpoint the host signed, checked against this bridge's own entries, and
// exactly what the standby can carry over. It needs nothing the host must serve, so a bridge restarted after the host
// stopped answering can post one.
func (b *Bridge) postNotice(ctx context.Context, kind string, tenure int) {
	b.mu.Lock()
	standbys := b.exitTargetsLocked()
	b.mu.Unlock()
	for _, sb := range standbys {
		size, note, err := b.fetchStandbyNote(ctx, sb)
		if err != nil || size == 0 {
			continue
		}
		cp, err := tlog.ParseCheckpoint(note, b.hostVKey())
		if err != nil {
			continue
		}
		cpRaw := string(note)
		x := state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: tenure + 1, BaseSize: size,
			BaseRoot: base64.StdEncoding.EncodeToString(cp.Root[:]), Target: sb}
		n := exitNotice{Statement: x, BaseNote: cpRaw}
		// A replica that trails the standby's cosigned copy, as every replica may when the host dies, fetches up to the
		// base from that copy first: otherwise no member could propose the exit.
		for i := 0; i < maxCarriedPages; i++ {
			b.mu.Lock()
			_, noteOK := b.baseNoteLocked(n)
			have := b.tree.Size()
			b.mu.Unlock()
			if !noteOK || have >= size {
				break
			}
			if b.fetchCarried(ctx, x); b.EntryCount() == have {
				break
			}
		}
		b.mu.Lock()
		ok := b.checkNoticeLocked(n)
		if ok {
			b.keepCheckpointLocked(cpRaw, cp)
		}
		b.mu.Unlock()
		if !ok {
			continue
		}
		act := map[string]any{"oas": "host.failure", "kind": kind, "statement": x, "base_note": cpRaw}
		b.mu.Lock()
		if kind == "fraud" && b.fraud != nil {
			act["proof"] = *b.fraud
		}
		b.mu.Unlock()
		m, err := b.signedOutOfChain(act)
		if err != nil {
			return
		}
		if _, err := b.postToRelay(ctx, m); err == nil {
			b.mu.Lock()
			b.noticePosted = true
			b.mu.Unlock()
			b.log.Printf("exit: the host failed (%s); proposed leaving it for %s at base %d", kind, sb.Name, size)
		}
		return
	}
}

// exitTargetsLocked is the standbys an exit notice may name, in the order it tries them: the policy's, or under a
// rules-5 committee the rotation from the leader of drand's current epoch, without the host being left or the
// incoming member of a stalled handoff. Call with b.mu held.
func (b *Bridge) exitTargetsLocked() []state.Standby {
	list := b.st.Policy.Standbys
	if b.st.CommitteeOn() == nil {
		return append([]state.Standby(nil), list...)
	}
	n := uint64(len(list))
	start := b.st.EpochOf(max(b.drandRound, b.st.Round)) % n
	var out []state.Standby
	for i := uint64(0); i < n; i++ {
		sb := list[(start+i)%n]
		if sb.Key == b.st.HostKey || (b.st.Handoff != nil && b.st.Moving != nil && sb == *b.st.Moving) {
			continue
		}
		out = append(out, sb)
	}
	return out
}

// targetHolds asks the standby whether its cosigned copy reaches the base.
func (b *Bridge) targetHolds(ctx context.Context, x state.ExitStatement) bool {
	size, err := b.fetchStandby(ctx, x.Target)
	return err == nil && size >= x.BaseSize
}

// signedOutOfChain signs an action outside the author chain (n = 0): an exit message lives in the relay, not the log.
// exitSignature is this member's exit.sign of x: under rules 5, at the base, the one form the rules count and a
// certificate carries (exitcert.Sign); before, as any message signed outside the chain.
func (b *Bridge) exitSignature(x state.ExitStatement, rules int) (proto.Message, error) {
	if rules >= 5 {
		return exitcert.Sign(x, b.cfg.Agent, b.signingKey())
	}
	return b.signedOutOfChain(map[string]any{"oas": "exit.sign", "swarm": x.Swarm, "tenure": x.Tenure,
		"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target})
}

func (b *Bridge) signedOutOfChain(action map[string]any) (proto.Message, error) {
	m, err := proto.NewMessage(b.cfg.SwarmID, action, "")
	if err != nil {
		return m, err
	}
	return m, proto.Sign(&m, proto.Meta{Swarm: b.cfg.SwarmID, Author: b.cfg.Agent}, b.signingKey())
}

func (b *Bridge) postToRelay(ctx context.Context, m proto.Message) (int64, error) {
	b.mu.Lock()
	rp := b.st.Policy.Relay
	b.mu.Unlock()
	if rp == nil {
		return 0, errors.New("the policy names no relay")
	}
	id, _, _ := proto.ID(m)
	e, err := b.postRelay(ctx, *rp, m, id)
	return e.Index, err
}

// tryRepoint moves this membership to the exit's new host once that host serves the swarm with the certificate
// logged right after the base: the replica goes back to the base, the config names the new host, and this member's
// own messages logged after the base on the old host are sent again.
func (b *Bridge) tryRepoint(ctx context.Context, cert ExitCert) {
	b.mu.Lock()
	done := b.st.Tenure >= cert.Statement.Tenure
	b.mu.Unlock()
	if done {
		return
	}
	u := b.swarmURL()
	handle := u[strings.LastIndex(u, "/s/")+3:]
	newURL := strings.TrimSuffix(cert.Statement.Target.URL, "/") + "/s/" + handle
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/entries?from=%d&limit=1", newURL,
		cert.Statement.BaseSize), nil)
	if err != nil {
		return
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return
	}
	var first []host.Entry
	json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&first)
	resp.Body.Close()
	if len(first) != 1 || first[0].Index != cert.Statement.BaseSize {
		return // the new host isn't serving the swarm yet
	}
	var exit proto.Message
	if json.Unmarshal(first[0].Message, &exit) != nil {
		return
	}
	if a, ok := exit.Action(); !ok || a.Kind != "host.exit" {
		return
	}
	params, _, signed, err := discover.Card(ctx, newURL)
	if err != nil {
		return
	}
	str := func(k string) string { v, _ := params[k].(string); return v }
	if str("host_key") != cert.Statement.Target.Key {
		return
	}
	if !signed {
		b.log.Printf("exit: %s serves an unsigned card, as a host on a release from before card signatures does; "+
			"following it, since the card names the key the exit moved to", newURL)
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	mine := b.truncate(cert.Statement.BaseSize)
	b.mu.Lock()
	b.cfg.SwarmURL, b.cfg.HostKey, b.cfg.HostVKey, b.cfg.WitnessVKey = newURL, str("host_key"), str("host_vkey"),
		str("witness_vkey")
	b.cp, b.cpRaw, b.hostSize, b.followFrom, b.cpSeen, b.lastAdvance = nil, "", 0, 0, nil, time.Now()
	b.omissions, b.forkSeen, b.noticePosted, b.exitCert, b.exitSigned = nil, false, false, nil, nil
	b.firstNotice, b.moveClaimed = nil, false
	b.fraud, b.tenureBase = nil, cert.Statement.BaseSize // the new host answers only for what it logs
	b.standbys, b.unwitSince, b.unwitWarned = nil, time.Time{}, false
	WriteConfig(b.Dir, b.cfg) // under b.mu, so a person's vote or acknowledgement written meanwhile isn't lost
	b.mu.Unlock()
	os.Remove(filepath.Join(b.Dir, "exit-signed.json"))
	if err := b.catchUp(ctx); err != nil {
		b.log.Printf("exit: catching up with the new host: %v", err)
	}
	b.mu.Lock()
	next := ""
	if len(b.st.Policy.Standbys) == 0 {
		next = ". The policy names no standby now: voters can name one with oas propose-standby <url> --rationale …"
	}
	if len(cert.Signatures) == 0 {
		// A move or a committee's handoff: the log named the next host, so following it is the plan, not a finding.
		b.log.Printf("move: this membership now follows %s, which carried the log over at entry %d (tenure %d)%s",
			cert.Statement.Target.Name, cert.Statement.BaseSize, cert.Statement.Tenure, next)
	} else {
		b.alarm(fmt.Sprintf("EXIT: this membership now follows %s, which carried the log over at entry %d (tenure %d)%s",
			cert.Statement.Target.Name, cert.Statement.BaseSize, cert.Statement.Tenure, next))
	}
	b.mu.Unlock()
	for _, m := range mine {
		if _, err := b.deliver(ctx, m); err != nil {
			b.log.Printf("exit: resending a message from after the base: %v", err)
			break
		}
	}
}

// truncate rebuilds the replica from its first n entries and returns this member's own messages from after them,
// in order. Call with sendMu held.
func (b *Bridge) truncate(n int64) []proto.Message {
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	b.mu.Lock()
	b.persistLocked() // the rebuild replays entries.jsonl
	n = min(n, b.entries.len())
	if b.st.RulesIn() >= 5 && n == b.entries.len() && b.entries.missing == 0 && b.entries.stored() >= n &&
		b.fast == nil {
		// The replica holds exactly the base, as it does for an epoch.end's or a move's frozen log: its state is the
		// state there, so a committee's handoff every epoch costs no replay.
		b.mu.Unlock()
		return nil
	}
	inbox := b.inbox
	var mine []proto.Message
	r := b.entries.reader(&b.tree)
	for i := n; i < b.entries.len(); i++ {
		m, err := r.decoded(i)
		if err != nil {
			b.log.Printf("exit: can't read entry %d to resend it: %v", i, err)
			continue
		}
		if meta, err := m.SwarmMeta(); err == nil && meta.Author == b.cfg.Agent {
			mine = append(mine, m)
		}
	}
	r.close()
	// Entries before n that a failed write left out of the file are replayed after the file's, and stored again.
	// Those the file lost to a damaged line, and any after them, come from the new host like the rest.
	var unsaved []host.Entry
	if s := b.entries.stored(); s < n && b.entries.missing == 0 {
		unsaved = append(unsaved, b.entries.unsaved[:n-s]...)
	}
	b.st, b.entries, b.tree, b.tenureBase = b.newState(), entryFile{path: b.entries.path}, tlog.Tree{}, 0
	b.refused, b.frozen, b.upgrade = nil, nil, ""
	b.closedAt, b.tickRounds, b.exitState, b.sizeMaps, b.movedAt = nil, nil, nil, nil, 0
	b.submittedAt, b.reviewTook, b.records = nil, nil, nil
	if b.fast != nil {
		b.fast = nil // the rebuild replays the whole log kept
		os.Remove(filepath.Join(b.Dir, snapshotFile))
	}
	b.mu.Unlock()
	if err := b.loadEntries(n); err != nil {
		b.log.Printf("exit: rebuilding the replica: %v", err)
	}
	for _, e := range unsaved {
		if err := b.applyEntry(e, 0); err != nil {
			b.log.Printf("exit: rebuilding the replica: %v", err)
			break
		}
	}
	b.mu.Lock()
	b.settleKeysLocked(false) // the base may be before a rotation of this member's key
	// Entries past the rebuilt replica are the new host's to log: relay entries are looked for there afresh.
	for _, r := range b.relayed {
		r.searched = min(r.searched, b.entries.len())
	}
	if b.pending != nil {
		b.pending.searched = min(b.pending.searched, b.entries.len())
	}
	var keep []note
	for _, it := range inbox {
		if it.index < b.entries.len() { // the entries the rebuilt replica holds: n of them, unless the file lost some
			keep = append(keep, it)
		}
	}
	b.inbox = keep
	if b.readIdx >= n {
		// What the agent read past the base was the old host's; the new host's entries there are new to it.
		b.readIdx = n - 1
		if err := durable.WriteFile(filepath.Join(b.Dir, "read-index"), []byte(strconv.FormatInt(b.readIdx, 10)),
			0o600); err != nil {
			b.log.Printf("exit: read-index: %v", err)
		}
	}
	b.mu.Unlock()
	return mine
}

// loadExitSigned restores which exit this bridge signed, so a restart can't sign a second one in the same tenure.
func (b *Bridge) loadExitSigned() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "exit-signed.json"))
	if err != nil {
		return
	}
	var x state.ExitStatement
	if json.Unmarshal(raw, &x) == nil {
		b.exitSigned = &x
	}
}
