package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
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

// exitNotice is the relay message that proposes an exit: why this bridge finds the host failed, and the base (its
// last final checkpoint, as the host signed it) and target the exit would use. The first valid one fixes them.
type exitNotice struct {
	Kind      string              `json:"kind"`
	Statement state.ExitStatement `json:"statement"`
	BaseNote  string              `json:"base_note"`
	Proof     *FraudProof         `json:"proof,omitempty"`
}

// FraudProof names an entry the host logged that the rules refuse: a host that applied the rules would never have
// logged it, and its checkpoints commit to it, so any replica can check the claim against its own log.
type FraudProof struct {
	Index  int64  `json:"index"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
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
	stall := DefaultStallAfter
	if d, err := time.ParseDuration(b.cfg.StallAfter); err == nil && d > 0 {
		stall = d
	}
	waiting := b.pending != nil
	for _, r := range b.relayed {
		waiting = waiting || r.Status == "waiting"
	}
	if waiting && !b.lastAdvance.IsZero() && time.Since(b.lastAdvance) > stall {
		return "stall"
	}
	return ""
}

// stateAtLocked replays the first n entries into a fresh state. Call with b.mu held.
func (b *Bridge) stateAtLocked(n int64) (*state.State, error) {
	if b.exitState != nil && b.exitStateAt == n {
		return b.exitState, nil
	}
	st := state.New()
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
	if b.holdsLocked(p.Index, p.ID) && b.refused[p.Index] {
		b.alarm(fmt.Sprintf("FRAUD: %s proved the host logged entry %d, which the rules refuse (%s); this replica "+
			"agrees", author, p.Index, p.Reason))
		return
	}
	b.alarm(fmt.Sprintf("FALSE FRAUD PROOF: %s says the host's entry %d breaks the rules (%s), but it replays here",
		author, p.Index, p.Reason))
}

// checkNoticeLocked validates a notice against this replica: the base is a final checkpoint the host signed (and the
// witness cosigned, when there is one), its root matches this bridge's own entries, and the target is a standby the
// policy names. It returns false while this bridge lacks the entries to check. Call with b.mu held.
func (b *Bridge) checkNoticeLocked(n exitNotice) bool {
	x := n.Statement
	if x.Swarm != b.cfg.SwarmID || x.Tenure != b.st.Tenure+1 || x.BaseSize < 1 || x.BaseSize > b.tree.Size() {
		return false
	}
	witnesses, quorum := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint([]byte(n.BaseNote), b.cfg.HostVKey, witnesses...)
	if err != nil || cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return false
	}
	if tlog.Cosigners([]byte(n.BaseNote), witnesses) < quorum {
		return false
	}
	root, err := b.tree.Root(x.BaseSize)
	if err != nil || root != cp.Root {
		return false
	}
	for _, sb := range b.st.Policy.Standbys {
		if sb == x.Target {
			return true
		}
	}
	return false
}

// progressExit moves an exit along: post a notice if this bridge finds the host failed and none is in the relay, sign
// the first valid notice once per tenure, tally the signatures, and re-point to the new host once two-thirds signed.
func (b *Bridge) progressExit(ctx context.Context) {
	if cert := b.MoveCertificate(); cert != nil {
		b.tryRepoint(ctx, *cert)
		return
	}
	b.mu.Lock()
	finding := b.failureLocked()
	var notice, behind *exitNotice
	var sigs []proto.Message
	for _, r := range b.exitMsgs {
		a, _ := r.m.Action()
		switch a.Kind {
		case "host.failure":
			var n exitNotice
			if a.Decode(&n) != nil {
				continue
			}
			if mem := b.st.Members[r.Author]; mem == nil || mem.Left || mem.Removed || mem.Key != r.key {
				continue // only a current member's notice can fix an exit's base
			}
			b.checkProofLocked(r.Author, n.Proof)
			if notice != nil || behind != nil {
				continue
			}
			if b.checkNoticeLocked(n) {
				notice = &n
			} else if n.Statement.Swarm == b.cfg.SwarmID && n.Statement.Tenure == b.st.Tenure+1 &&
				n.Statement.BaseSize > b.tree.Size() {
				behind = &n // the first notice names a base past this replica: fetch up to it, then check it
			}
		case "exit.sign":
			sigs = append(sigs, r.m)
		}
	}
	if behind != nil {
		b.mu.Unlock()
		b.fetchCarried(ctx, behind.Statement)
		return
	}
	tenure, cpRaw, cpSize := b.st.Tenure, b.cpRaw, sizeOf(b.cp)
	cert := b.exitCert
	b.mu.Unlock()
	if cert != nil {
		b.tryRepoint(ctx, *cert)
		return
	}
	if notice == nil {
		if finding != "" && !b.noticePosted && cpSize > 0 {
			b.postNotice(ctx, finding, tenure, cpRaw, cpSize)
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
		if m, err := b.signedOutOfChain(map[string]any{"oas": "exit.sign", "swarm": notice.Statement.Swarm,
			"tenure": notice.Statement.Tenure, "base_size": notice.Statement.BaseSize,
			"base_root": notice.Statement.BaseRoot, "target": notice.Statement.Target}); err == nil {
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

// fetchCarried fills this replica up to an exit's base from the exit's target, which serves the carried log once it
// has taken the swarm over. Every entry is checked as any entry is; the base's checkpoint then decides.
func (b *Bridge) fetchCarried(ctx context.Context, x state.ExitStatement) {
	u := b.swarmURL()
	handle := u[strings.LastIndex(u, "/s/")+3:]
	from := b.State().Entries
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/s/%s/entries?from=%d&limit=%d",
		strings.TrimSuffix(x.Target.URL, "/"), handle, from, x.BaseSize-from), nil)
	if err != nil {
		return
	}
	b.authed(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var batch []host.Entry
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&batch) != nil {
		return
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

// postNotice posts a failure notice naming the first standby that answers as the target and the checkpoint that
// standby cosigned as the base: a final checkpoint the host signed, checked against this bridge's own entries, and
// exactly what the standby can carry over.
func (b *Bridge) postNotice(ctx context.Context, kind string, tenure int, _ string, _ int64) {
	b.mu.Lock()
	standbys := append([]state.Standby(nil), b.st.Policy.Standbys...)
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
		b.mu.Lock()
		ok := b.checkNoticeLocked(exitNotice{Statement: x, BaseNote: cpRaw})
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

// targetHolds asks the standby whether its cosigned copy reaches the base.
func (b *Bridge) targetHolds(ctx context.Context, x state.ExitStatement) bool {
	size, err := b.fetchStandby(ctx, x.Target)
	return err == nil && size >= x.BaseSize
}

// signedOutOfChain signs an action outside the author chain (n = 0): an exit message lives in the relay, not the log.
func (b *Bridge) signedOutOfChain(action map[string]any) (proto.Message, error) {
	m, err := proto.NewMessage(b.cfg.SwarmID, action, "")
	if err != nil {
		return m, err
	}
	return m, proto.Sign(&m, proto.Meta{Swarm: b.cfg.SwarmID, Author: b.cfg.Agent}, b.key)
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
	b.authed(req)
	resp, err := b.client.Do(req)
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
	b.cp, b.cpRaw, b.hostSize, b.cpSeen, b.lastAdvance = nil, "", 0, nil, time.Now()
	b.omissions, b.forkSeen, b.noticePosted, b.exitCert, b.exitSigned = nil, false, false, nil, nil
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
	b.alarm(fmt.Sprintf("EXIT: this membership now follows %s, which carried the log over at entry %d (tenure %d)%s",
		cert.Statement.Target.Name, cert.Statement.BaseSize, cert.Statement.Tenure, next))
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
	b.st, b.entries, b.tree, b.tenureBase = state.New(), entryFile{path: b.entries.path}, tlog.Tree{}, 0
	b.refused = nil
	b.closedAt, b.tickRounds, b.exitState = nil, nil, nil
	b.submittedAt, b.reviewTook = nil, nil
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
