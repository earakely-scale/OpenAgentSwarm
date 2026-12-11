package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A witnessed mailbox (docs/rules-5/relay-replacement.md, "A relay that lies about order"). Each swarm's mailbox is
// also a transparency log: the RFC 6962 tree of its receipts, one leaf an entry, which the relay signs checkpoints of
// under the origin <relay name>/r/<swarm> and has the swarm's witnesses cosign, as a host has its log cosigned. A
// witness cosigns a checkpoint only when it extends the last one it cosigned for that origin, so a relay can't have
// two orders of one mailbox witnessed by quorums that share an honest witness. Readers that act on the relay's order
// (a rules-5 committee's bridges and hosts) take an entry only once a checkpoint with the swarm's witness quorum
// covers it (witnessed.go).

// MailboxInfix sits between a relay's name and a swarm id in the origin of the swarm's mailbox log.
const MailboxInfix = "/r/"

// MailboxOrigin is the origin of a swarm's mailbox log on the relay whose note key is vkey: the key's name, "/r/", and
// the swarm id. The key's name, not the name a policy gives the relay, so a witness takes the log from the relay's own
// list (its namespace is the key's name).
func MailboxOrigin(vkey, swarm string) string {
	name, _, _ := strings.Cut(vkey, "+")
	return name + MailboxInfix + swarm
}

// Leaf is the mailbox log's entry for a receipt: the SHA-256 of its text, which names the swarm, the entry's index, the
// message's id and the round the relay received it at.
func (r Receipt) Leaf() []byte { return tlog.LeafFor([]byte(r.text())) }

// receiptLeaf is the leaf of a receipt the relay signed itself, read without checking its signature.
func receiptLeaf(signed string) []byte {
	text, _, _ := strings.Cut(signed, "\n\n")
	return tlog.LeafFor([]byte(text + "\n"))
}

// witnessRetry is how long the relay waits before asking a witness that failed again, as a host does.
const witnessRetry = 5 * time.Second

// witnessClient bounds a call to a witness.
var witnessClient = &http.Client{Timeout: 10 * time.Second}

// mailLog is the cosigning state of one swarm's mailbox log.
type mailLog struct {
	witnessed []byte // the newest checkpoint the witness quorum cosigned, or nil
	size      int64  // its size
	latest    []byte // the newest checkpoint signed, with what cosignatures it gathered
	latestN   int64
	cosigned  map[string]int64     // by witness key: the size it last cosigned, as far as the relay knows
	failed    map[string]time.Time // by witness key: when it last failed
	running   bool                 // a round runs
}

func (r *Relay) cpPath(swarm string) string { return filepath.Join(r.dir, "swarms", swarm+".cp") }

// mailLogLocked is a swarm's mailbox log state, read from disk the first time. Call with r.mu held.
func (r *Relay) mailLogLocked(swarm string) *mailLog {
	if l := r.logs[swarm]; l != nil {
		return l
	}
	l := &mailLog{cosigned: map[string]int64{}, failed: map[string]time.Time{}}
	if raw, err := os.ReadFile(r.cpPath(swarm)); err == nil {
		if cp, err := tlog.ParseCheckpoint(raw, r.VKey()); err == nil && cp.Origin == MailboxOrigin(r.VKey(), swarm) {
			l.witnessed, l.size = raw, cp.Size
		}
	}
	r.logs[swarm] = l
	return l
}

// witnessTarget is a witness the swarm's policy names, where it serves, and its key.
type witnessTarget struct{ url, vkey string }

// cosignersLocked are the witnesses that cosign a swarm's mailbox and how many make a checkpoint witnessed: the
// witness rule of the newest policy the relay verified, with where each witness serves. Call with r.mu held.
func cosignersLocked(t *trust) ([]witnessTarget, []string, int) {
	if t == nil {
		return nil, nil, 0
	}
	var out []witnessTarget
	for _, k := range t.Witnesses {
		if u := t.WitnessURLs[k]; u != "" {
			out = append(out, witnessTarget{u, k})
		}
	}
	return out, t.Witnesses, t.Quorum
}

// Checkpoint is the swarm's mailbox checkpoint the relay serves: the newest one its witnesses cosigned, else the newest
// it signed with what cosignatures it gathered. Behind the mailbox, it starts a cosigning round. A swarm whose policy
// names no witness has its mailbox checkpoint signed at its size, with nothing to wait for. ok is false when the relay
// holds no mailbox entry for the swarm.
func (r *Relay) Checkpoint(swarm string) ([]byte, bool, error) {
	if !swarmIDRe.MatchString(swarm) {
		return nil, false, errors.New("not a swarm id")
	}
	r.mu.Lock()
	b, err := r.box(swarm)
	if err != nil || b == nil || b.tree.Size() == 0 {
		r.mu.Unlock()
		return nil, false, err
	}
	t, err := r.trustLocked(swarm)
	if err != nil {
		r.mu.Unlock()
		return nil, false, err
	}
	l := r.mailLogLocked(swarm)
	n := b.tree.Size()
	_, keys, quorum := cosignersLocked(t)
	if len(keys) == 0 || quorum == 0 {
		if l.latestN != n {
			root, err := b.tree.Root(n)
			if err != nil {
				r.mu.Unlock()
				return nil, false, err
			}
			cp, err := r.signer.Checkpoint(MailboxOrigin(r.VKey(), swarm), n, root)
			if err != nil {
				r.mu.Unlock()
				return nil, false, err
			}
			l.latest, l.latestN = cp, n
		}
		cp := l.latest
		r.mu.Unlock()
		return cp, true, nil
	}
	out := l.witnessed
	if out == nil || l.latestN > l.size && tlog.Cosigners(l.latest, keys) >= quorum {
		out = l.latest
	}
	behind := l.size < n
	r.mu.Unlock()
	if behind {
		r.cosignLater(swarm)
	}
	if out == nil {
		return nil, false, nil
	}
	return out, true, nil
}

// cosignLater runs a cosigning round for a swarm's mailbox in the background, unless one runs.
func (r *Relay) cosignLater(swarm string) {
	r.mu.Lock()
	l := r.mailLogLocked(swarm)
	if l.running {
		r.mu.Unlock()
		return
	}
	l.running = true
	r.mu.Unlock()
	go r.cosign(swarm)
}

// cosign has the swarm's witnesses cosign a checkpoint of its mailbox at its size, again while the mailbox grows during
// a round, and keeps the newest checkpoint that reaches the witness quorum, on disk first. A witness that fails rests
// witnessRetry; the next post or read of the checkpoint starts the next round. A round ends under the lock it last
// checked the mailbox's size under, so a post after that check starts a round of its own.
func (r *Relay) cosign(swarm string) {
	for {
		r.mu.Lock()
		l := r.mailLogLocked(swarm)
		stop := func() {
			l.running = false
			r.mu.Unlock()
		}
		b, err := r.box(swarm)
		t, terr := r.trustLocked(swarm)
		if err != nil || terr != nil || b == nil {
			stop()
			return
		}
		n := b.tree.Size()
		ws, keys, quorum := cosignersLocked(t)
		if n == 0 || l.size >= n || len(keys) == 0 || quorum == 0 {
			stop()
			return
		}
		root, err := b.tree.Root(n)
		if err != nil {
			stop()
			return
		}
		cp := l.latest
		if l.latestN != n {
			if cp, err = r.signer.Checkpoint(MailboxOrigin(r.VKey(), swarm), n, root); err != nil {
				stop()
				return
			}
		}
		olds := map[string]int64{}
		for _, w := range ws {
			olds[w.vkey] = l.cosigned[w.vkey]
			if time.Since(l.failed[w.vkey]) < proto.Paced(witnessRetry) || l.latestN == n && l.cosigned[w.vkey] >= n {
				olds[w.vkey] = -1 // resting, or its cosignature of this checkpoint is held
			}
		}
		r.mu.Unlock()

		prove := func(n, m int64) (sumtlog.TreeProof, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return b.tree.ConsistencyProof(n, m)
		}
		copies := make([][]byte, len(ws))
		answered := make([]int64, len(ws))
		var wg sync.WaitGroup
		for i, w := range ws {
			if olds[w.vkey] < 0 {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				signed, at, err := askWitness(w, cp, n, olds[w.vkey], prove)
				answered[i] = at
				if err != nil {
					r.log.Printf("%s: witness %s of the mailbox: %v", swarm, strings.SplitN(w.vkey, "+", 2)[0], err)
					return
				}
				copies[i] = signed
			}()
		}
		wg.Wait()
		merged := tlog.MergeCosignatures(cp, copies...)
		r.mu.Lock()
		for i, w := range ws {
			switch {
			case copies[i] != nil:
				l.cosigned[w.vkey], l.failed[w.vkey] = n, time.Time{}
			case olds[w.vkey] >= 0:
				l.failed[w.vkey] = time.Now()
				if answered[i] > 0 {
					l.cosigned[w.vkey] = answered[i]
				}
			}
		}
		if n >= l.latestN {
			l.latest, l.latestN = merged, n // cp is l.latest when its size is n: merged extends it
		}
		done := tlog.Cosigners(merged, keys) >= quorum
		if done && n > l.size {
			if err := durable.WriteFile(r.cpPath(swarm), merged, 0o600); err != nil {
				r.log.Printf("%s: can't keep the mailbox checkpoint: %v", swarm, err)
				done = false
			} else {
				l.witnessed, l.size = merged, n
			}
		}
		if !done {
			stop()
			return
		}
		r.mu.Unlock()
	}
}

// askWitness asks a witness to cosign cp, a checkpoint of size n, over the c2sp.org/tlog-witness add-checkpoint API,
// proving consistency from old, the size it last cosigned as far as the relay knows (it answers 409 with its size
// otherwise). It returns cp with the witness's cosignatures that verify under its key, and the size the witness said
// it holds when it refused.
func askWitness(w witnessTarget, cp []byte, n, old int64, prove func(n, m int64) (sumtlog.TreeProof, error)) ([]byte,
	int64, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var proof sumtlog.TreeProof
		if old > 0 && old < n {
			p, err := prove(n, old)
			if err != nil {
				return nil, 0, err
			}
			proof = p
		}
		resp, err := witnessClient.Post(strings.TrimSuffix(w.url, "/")+"/add-checkpoint", "text/plain; charset=utf-8",
			bytes.NewReader(tlog.AddCheckpointRequest(old, proof, cp)))
		if err != nil {
			return nil, 0, err
		}
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			signed, err := tlog.AddCosignatures(cp, out, w.vkey)
			return signed, 0, err
		case http.StatusConflict:
			size, err := tlog.ParseSize(strings.TrimSuffix(string(out), "\n"))
			if err != nil {
				return nil, 0, fmt.Errorf("409 without a tree size: %q", out)
			}
			if size > n {
				return nil, size, fmt.Errorf("the witness has cosigned %d entries of this mailbox, past the %d it holds",
					size, n)
			}
			old = size
			continue
		case http.StatusNotFound:
			return nil, 0, fmt.Errorf("the witness doesn't know this mailbox's log; have it read this relay's "+
				"/witness/logs: %s", strings.TrimSpace(string(out)))
		}
		return nil, 0, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(out)))
	}
	return nil, 0, errors.New("keeps reporting a conflict")
}

// Consistency is the RFC 6962 proof that a swarm's mailbox of size n extends its first m entries.
func (r *Relay) Consistency(swarm string, m, n int64) (sumtlog.TreeProof, error) {
	if !swarmIDRe.MatchString(swarm) {
		return nil, errors.New("not a swarm id")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.box(swarm)
	if err != nil {
		return nil, err
	}
	if b == nil || m < 0 || m > n || n > b.tree.Size() {
		return nil, errors.New("no such sizes")
	}
	return b.tree.ConsistencyProof(n, m)
}

// WitnessLogs is the relay's witness network log list ("logs/v0"): for every swarm whose mailbox the swarm's witnesses
// cosign, the relay's key and the mailbox's origin. A witness that reads it (oas witness --log-list
// <relay>/witness/logs, or through a host's /witness/lists) learns each mailbox's log as the relay takes a swarm up.
func (r *Relay) WitnessLogs() []byte {
	r.mu.Lock()
	swarms := make([]string, 0, len(r.boxes))
	for s := range r.boxes {
		if t, err := r.trustLocked(s); err == nil && t != nil && len(t.Witnesses) > 0 {
			swarms = append(swarms, s)
		}
	}
	r.mu.Unlock()
	sort.Strings(swarms)
	var b bytes.Buffer
	b.WriteString("logs/v0\n")
	for _, s := range swarms {
		fmt.Fprintf(&b, "vkey %s\norigin %s\n", r.VKey(), MailboxOrigin(r.VKey(), s))
	}
	return b.Bytes()
}

// OriginHash is how a c2sp.org/tlog-witness witness names a log in its monitoring path: the hex SHA-256 of its origin.
func OriginHash(origin string) string {
	sum := sha256.Sum256([]byte(origin))
	return hex.EncodeToString(sum[:])
}
