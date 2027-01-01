package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rotation is a key rotation the person started with oas rotate-key that the bridge hasn't finished. The new key is
// written to agent.key.next before it is recorded here, and N is recorded before each rotation to it is posted, so a
// restart knows whether one can still be logged.
type Rotation struct {
	Key string `json:"key"`         // the new key's did:key
	N   uint64 `json:"n,omitempty"` // the highest author-chain position a rotation to Key was signed at
}

// programPoll is how often the bridge asks its signing program for a key the owner had it make.
var programPoll = time.Minute

const (
	nextKeyFile = "agent.key.next"
	prevKeyFile = "agent.key.prev"
	keyAlarm    = "key"
)

// stepHook, when a test sets it, runs between the steps of a rotation: an error from it stops the bridge there, as a
// crash would, and from then on keeps it stopped.
var stepHook atomic.Pointer[func(step string) error]

func rotateHook(step string) error {
	if f := stepHook.Load(); f != nil {
		return (*f)(step)
	}
	return nil
}

func (b *Bridge) logf(format string, args ...any) {
	if b.log != nil {
		b.log.Printf(format, args...)
	}
}

func didOf(k ed25519.PrivateKey) string {
	if k == nil {
		return ""
	}
	return proto.DIDKey(k.Public().(ed25519.PublicKey))
}

// readKeyFile reads an Ed25519 seed in hex; a missing file is (nil, nil).
func readKeyFile(path string) (ed25519.PrivateKey, error) {
	k, err := keyfile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return k, err
}

func writeKeyFile(path string, k ed25519.PrivateKey) error {
	return durable.WriteFile(path, []byte(hex.EncodeToString(k.Seed())), 0o600)
}

// signerLocked is the key the swarm holds for this member now: agent.key, or agent.key.next once the log shows the
// rotation to it. A member whose key the log gave to neither (rotated from another of the principal's agents, or by a
// thief of the old key) signs nothing, since the rules would refuse it. Call with b.mu held.
func (b *Bridge) signerLocked() (memberKey, error) {
	b.settleKeysLocked(false)
	mem := b.st.Members[b.cfg.Agent]
	if mem == nil {
		return b.keysLocked()[0], nil
	}
	want := mem.Key
	if f := b.frozen; f != nil && f.chains[b.cfg.Agent] != nil {
		want = f.chains[b.cfg.Agent].key // past the frozen state, the key the log's entries show (frozen.go)
	}
	if b.prog != nil {
		if slices.Contains(b.prog.keys.Keys, want) {
			return memberKey{prog: b.prog, did: want}, nil
		}
		return memberKey{}, b.keyLostLocked()
	}
	if want == didOf(b.key) {
		return fileKey(b.key), nil
	}
	if b.next != nil && want == didOf(b.next) {
		return fileKey(b.next), nil
	}
	if b.prev != nil && want == didOf(b.prev) {
		return fileKey(b.prev), nil
	}
	return memberKey{}, b.keyLostLocked()
}

func (b *Bridge) keyLostLocked() error {
	mem := b.st.Members[b.cfg.Agent]
	by := ""
	if b.keyRotatedBy != "" && b.keyRotatedBy != b.cfg.Agent {
		by = fmt.Sprintf(" (%s rotated it at entry %d)", b.keyRotatedBy, b.keyRotatedAt)
	} else if b.keyRotatedAt > 0 {
		by = fmt.Sprintf(" (rotated at entry %d)", b.keyRotatedAt)
	}
	if b.prog != nil {
		return fmt.Errorf("KEY: the swarm holds key %s for %s%s, and the signing program at %s doesn't: nothing it signs "+
			"is accepted. Someone else holds this agent's key, unless another of its principal's agents recovered it: "+
			"have the program make it a new one with %s rotate %s, and then the principal's voting agent recover it, on this "+
			"machine, with oas rotate-key --member %s", mem.Key, b.cfg.Agent, by, b.prog.path, signer.OwnerCommand, b.cfg.Agent,
			b.cfg.Agent)
	}
	return fmt.Errorf("KEY: the swarm holds key %s for %s%s, and this membership holds %s: nothing it signs is "+
		"accepted. If the principal's voting agent recovered this agent's key, put the key it gave you in %s, where "+
		"the bridge takes it up; otherwise someone else holds this agent's key: have the principal's voting agent "+
		"recover it with oas rotate-key --member %s.", mem.Key, b.cfg.Agent, by, didOf(b.key),
		filepath.Join(b.Dir, nextKeyFile), b.cfg.Agent)
}

// settleKeysLocked switches the membership to agent.key.next once the log gives this member that key: agent.key is
// replaced first, then agent.key.next removed, then the rotation's record cleared, each durably, so a crash between
// them leaves a folder the next settle finishes. With caughtUp (the replica holds what the host served), a key the
// membership doesn't hold raises the KEY alarm; it is resolved when the keys agree again. Call with b.mu held.
func (b *Bridge) settleKeysLocked(caughtUp bool) {
	if rotateHook("settle") != nil {
		return
	}
	if b.prog != nil {
		b.settleProgramLocked(caughtUp)
		return
	}
	mem := b.st.Members[b.cfg.Agent]
	if mem == nil || b.upgrade != "" || mem.Left || mem.Removed {
		return
	}
	if mem.Key == didOf(b.key) {
		if b.next != nil && didOf(b.next) == mem.Key {
			b.removeNextLocked() // agent.key was replaced before a crash
		}
		if b.cfg.Rotation != nil && b.cfg.Rotation.Key == mem.Key {
			b.clearRotationLocked()
		}
		b.resolve(keyAlarm)
		return
	}
	if b.prev != nil && didOf(b.prev) == mem.Key && b.restoreLocked() {
		return
	}
	if b.next == nil || didOf(b.next) != mem.Key {
		// A key the principal's voting agent recovered for this agent arrives as agent.key.next.
		if k, err := readKeyFile(filepath.Join(b.Dir, nextKeyFile)); err == nil && k != nil && didOf(k) == mem.Key {
			b.next = k
		}
	}
	if b.next == nil || didOf(b.next) != mem.Key {
		if msg := b.keyLostLocked().Error(); caughtUp && !b.alarmOpenLocked(keyAlarm, msg) {
			b.alarmFor(keyAlarm, msg)
		}
		return
	}
	if err := rotateHook("applied"); err != nil {
		return
	}
	// An exit may truncate the log to a base before the rotation, which names the old key again: keep it.
	if err := writeKeyFile(filepath.Join(b.Dir, prevKeyFile), b.key); err != nil {
		b.logf("key: the log gave this member its new key, but %s can't keep the old one yet (signing with %s "+
			"meanwhile): %v", prevKeyFile, nextKeyFile, err)
		return
	}
	b.prev = b.key
	if err := rotateHook("kept"); err != nil {
		return
	}
	if err := writeKeyFile(filepath.Join(b.Dir, "agent.key"), b.next); err != nil {
		b.logf("key: the log gave this member its new key, but agent.key can't take it yet (signing with "+
			"%s meanwhile): %v", nextKeyFile, err)
		return
	}
	old := didOf(b.key)
	b.key = b.next
	if err := rotateHook("switched"); err != nil {
		return
	}
	b.removeNextLocked()
	if err := rotateHook("removed"); err != nil {
		return
	}
	b.clearRotationLocked()
	b.resolve(keyAlarm)
	b.logf("key: the log gave %s key %s (it was %s); agent.key holds it now", b.cfg.Agent, didOf(b.key), old)
}

// restoreLocked goes back to the key the last switch replaced, which the log names again after an exit truncated it
// to a base before the rotation: agent.key holds it again, and the newer key is a pending rotation once more, which
// keyLoop sends afresh unless the new host logs the old one first. It changes nothing while agent.key.next holds
// another rotation's key. Call with b.mu held.
func (b *Bridge) restoreLocked() bool {
	if b.next != nil && didOf(b.next) != didOf(b.key) {
		return false
	}
	newer := b.key
	if b.next == nil {
		if err := writeKeyFile(filepath.Join(b.Dir, nextKeyFile), newer); err != nil {
			b.logf("key: the log names this member's previous key again, but %s can't keep the newer one: %v",
				nextKeyFile, err)
			return false
		}
		b.next = newer
	}
	if b.cfg.Rotation == nil || b.cfg.Rotation.Key != didOf(newer) {
		cfg := b.cfg
		cfg.Rotation = &Rotation{Key: didOf(newer)}
		if err := WriteConfig(b.Dir, cfg); err != nil {
			b.logf("key: recording the rotation the log dropped: %v", err)
			return false
		}
		b.cfg.Rotation = cfg.Rotation
	}
	if err := writeKeyFile(filepath.Join(b.Dir, "agent.key"), b.prev); err != nil {
		b.logf("key: the log names this member's previous key again, but agent.key can't take it yet: %v", err)
		return false
	}
	b.key, b.prev = b.prev, nil
	if err := os.Remove(filepath.Join(b.Dir, prevKeyFile)); err == nil {
		durable.SyncDir(b.Dir)
	}
	b.resolve(keyAlarm)
	b.kickRotation()
	b.logf("key: the log names %s's key %s again (an exit dropped its rotation to %s); agent.key holds it, and the "+
		"rotation is pending again", b.cfg.Agent, didOf(b.key), didOf(newer))
	return true
}

// alarmOpenLocked reports whether the alarm keyed key is open and says msg. Call with b.mu held.
func (b *Bridge) alarmOpenLocked(key, msg string) bool {
	i, ok := b.alarmKeys[key]
	if _, done := b.resolved[i]; !ok || done {
		return false
	}
	_, said, _ := strings.Cut(b.alarms[i], " ")
	return said == msg
}

// removeNextLocked removes agent.key.next once agent.key holds its key. Call with b.mu held.
func (b *Bridge) removeNextLocked() {
	if err := os.Remove(filepath.Join(b.Dir, nextKeyFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		b.logf("key: %s: %v", nextKeyFile, err)
		return
	}
	durable.SyncDir(b.Dir)
	b.next = nil
}

func (b *Bridge) clearRotationLocked() {
	if b.cfg.Rotation == nil {
		return
	}
	cfg := b.cfg
	cfg.Rotation = nil
	if err := WriteConfig(b.Dir, cfg); err != nil {
		b.logf("key: clearing the finished rotation from config.json: %v", err)
		return
	}
	b.cfg.Rotation = nil
}

// RotateResult is what oas rotate-key reports.
type RotateResult struct {
	Key  string `json:"key"`  // the member's key in the log now
	Done bool   `json:"done"` // the log took the new key, and agent.key or the program holds it
	// Program is the socket of the signing program that holds the key.
	Program string `json:"program,omitempty"`
	Note    string `json:"note,omitempty"` // what is left, when not done
}

// rotateWait is how long RotateKey waits for the log to take the new key before it leaves the rest to keyLoop.
var rotateWait = 2 * time.Minute

// RotateKey replaces this member's key (rules 4): it writes a new key to agent.key.next and records it in config.json,
// sends member.key_rotate signed by the old key with the new key's proof, and switches agent.key to the new key once
// the log shows it. A rotation already pending is resumed rather than started again.
func (b *Bridge) RotateKey(ctx context.Context) (RotateResult, error) {
	b.rotMu.Lock()
	defer b.rotMu.Unlock()
	if err := b.catchUp(ctx); err != nil {
		return RotateResult{}, fmt.Errorf("can't catch up with the swarm, so nothing was started: %w", err)
	}
	b.mu.Lock()
	err := b.rotateRefusalLocked()
	if err == nil {
		_, err = b.signerLocked()
	}
	fresh := b.cfg.Rotation == nil
	b.mu.Unlock()
	if err != nil {
		return RotateResult{}, err
	}
	if b.prog != nil {
		if err := b.refreshKeys(ctx); err != nil {
			return RotateResult{}, err
		}
		b.mu.Lock()
		fresh = b.rotationLocked() == ""
		b.mu.Unlock()
		if fresh {
			return RotateResult{}, fmt.Errorf("the signing program holds this agent's key and makes the new one when the "+
				"owner asks: on this machine, run %s rotate %s, then oas rotate-key again", signer.OwnerCommand, b.cfg.Agent)
		}
	} else if fresh {
		k := proto.NewKey()
		if err := rotateHook("generated"); err != nil {
			return RotateResult{}, err
		}
		if err := writeKeyFile(filepath.Join(b.Dir, nextKeyFile), k); err != nil {
			return RotateResult{}, fmt.Errorf("can't store the new key, so nothing was sent: %w", err)
		}
		if err := rotateHook("stored"); err != nil {
			return RotateResult{}, err
		}
		b.mu.Lock()
		cfg := b.cfg
		cfg.Rotation = &Rotation{Key: didOf(k)}
		err := WriteConfig(b.Dir, cfg)
		if err == nil {
			b.cfg.Rotation, b.next = cfg.Rotation, k
		}
		b.mu.Unlock()
		if err != nil {
			return RotateResult{}, fmt.Errorf("can't record the new key, so nothing was sent: %w", err)
		}
		if err := rotateHook("recorded"); err != nil {
			return RotateResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, rotateWait)
	defer cancel()
	defer b.kickRotation()
	for {
		done, err := b.finishRotation(ctx)
		b.mu.Lock()
		res, rot := RotateResult{Key: b.didLocked(), Done: done, Program: b.cfg.Signer}, b.rotationLocked()
		b.mu.Unlock()
		if done {
			return res, nil
		}
		if errors.Is(err, errRotationEnded) {
			return res, unwrapEnded(err)
		}
		if rot == "" {
			return res, err
		}
		res.Note = fmt.Sprintf("the new key %s is kept in %s and recorded in config.json; the bridge keeps sending "+
			"the rotation and switches agent.key once the log takes it (oas status shows it)", rot, nextKeyFile)
		if b.prog != nil {
			res.Note = fmt.Sprintf("the signing program holds the new key %s; the bridge keeps sending the rotation until "+
				"the log takes it (oas status shows it)", rot)
		}
		if err != nil {
			res.Note += ". Last: " + err.Error()
		}
		var unreachable *url.Error
		again := err == nil || errors.Is(err, errUnreachable) || errors.As(err, &unreachable)
		switch {
		case errors.Is(err, errRotationWaits) || ctx.Err() != nil:
			return res, nil
		case !again:
			return res, fmt.Errorf("%v (the rotation stays pending, and the bridge tries it again: oas status shows it)",
				err)
		}
		select {
		case <-ctx.Done():
			return res, nil
		case <-time.After(2 * time.Second):
		}
	}
}

// errRotationEnded marks a rotation the bridge gave up: the rules refuse it and no rotation to its key can still be
// logged, so agent.key.next was removed. errRotationWaits marks one the host hasn't logged yet, held by the relay.
var (
	errRotationEnded = errors.New("rotation ended")
	errRotationWaits = errors.New("rotation waits")
	errUnreachable   = errors.New("can't reach the host")
)

func unwrapEnded(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.TrimSuffix(err.Error(), ": "+errRotationEnded.Error()))
}

// rotateRefusalLocked says why this member can't rotate its key now. Before rules 4 member.key_rotate is a kind the
// rules don't read: it would be logged and change nothing. Call with b.mu held.
func (b *Bridge) rotateRefusalLocked() error {
	if b.upgrade != "" {
		return errors.New(b.upgrade)
	}
	if r := b.st.RulesIn(); r < 4 {
		return fmt.Errorf("rotating a key needs rules 4, and this swarm runs rules %d", r)
	}
	mem := b.st.Members[b.cfg.Agent]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%s is not a current member of this swarm", b.cfg.Agent)
	}
	return nil
}

// finishRotation drives a recorded rotation one step: it catches up, switches once the log took the new key, and
// otherwise sends the rotation (again). A rotation is sent again only signed afresh at the chain's next position, so
// of every rotation to the key at most one is ever logged, and any one that is gives the same key. The key is dropped
// only when the rules refuse the rotation and none signed earlier can still be logged: the chain has passed the
// highest position one was signed at.
func (b *Bridge) finishRotation(ctx context.Context) (bool, error) {
	if err := rotateHook("resume"); err != nil {
		return false, err
	}
	if b.prog != nil {
		return b.finishProgramRotation(ctx)
	}
	if err := b.catchUp(ctx); err != nil {
		return false, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	b.mu.Lock()
	b.settleKeysLocked(true)
	rot := b.cfg.Rotation
	if rot == nil {
		b.mu.Unlock()
		return true, nil
	}
	mem := b.st.Members[b.cfg.Agent]
	settled := mem != nil && rot.N <= mem.N // no rotation signed so far can still be logged
	if b.next == nil || didOf(b.next) != rot.Key {
		k, err := readKeyFile(filepath.Join(b.Dir, nextKeyFile))
		if err == nil && k != nil && didOf(k) == rot.Key {
			b.next = k
		} else if settled {
			b.clearRotationLocked()
			b.mu.Unlock()
			return false, fmt.Errorf("%s no longer holds the key config.json records (%v), and no rotation to it can "+
				"be logged any more: the rotation was dropped and your key is unchanged; run oas rotate-key again: %w",
				nextKeyFile, err, errRotationEnded)
		} else {
			b.mu.Unlock()
			return false, fmt.Errorf("%s no longer holds the key %s that config.json records, and a rotation to it "+
				"may still be logged: put the file back (from a backup), or this agent's key may be lost to it",
				nextKeyFile, rot.Key)
		}
	}
	if mem != nil && mem.Key == rot.Key {
		b.mu.Unlock()
		return false, errors.New("the log took the new key, but agent.key can't hold it yet (bridge.log says why); " +
			"the bridge signs with agent.key.next meanwhile")
	}
	if mem != nil && mem.Key != didOf(b.key) {
		err := b.keyLostLocked()
		if settled {
			// The log gave the member another key, and the chain passed where any rotation to rot.Key was signed:
			// none can be logged, so drop it and leave agent.key.next to a recovery, keeping one put there already.
			if k, _ := readKeyFile(filepath.Join(b.Dir, nextKeyFile)); k != nil && didOf(k) != rot.Key {
				b.next = nil
				b.clearRotationLocked()
			} else {
				b.abandonRotationLocked()
			}
			b.mu.Unlock()
			return false, fmt.Errorf("%v; the rotation to %s can't be logged any more and was dropped: %w", err,
				rot.Key, errRotationEnded)
		}
		b.mu.Unlock()
		return false, err
	}
	if err := b.rotateRefusalLocked(); err != nil {
		if settled {
			b.abandonRotationLocked()
			b.mu.Unlock()
			return false, fmt.Errorf("%v: the rotation was dropped and your key is unchanged: %w", err, errRotationEnded)
		}
		b.mu.Unlock()
		return false, err
	}
	next := b.next
	b.mu.Unlock()
	act := map[string]any{"oas": "member.key_rotate", "key": rot.Key}
	_, err := b.send(ctx, act, "", nil, "", b.proveRotation(act, b.cfg.Agent, next),
		func(n uint64) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			if r := b.cfg.Rotation; r != nil && n > r.N {
				cfg := b.cfg
				next := *r
				next.N = n
				cfg.Rotation = &next
				if err := WriteConfig(b.Dir, cfg); err != nil {
					return fmt.Errorf("can't record the rotation before sending it: %w", err)
				}
				b.cfg.Rotation = &next
			}
			return rotateHook("signed")
		})
	if err != nil {
		b.mu.Lock()
		waits, done := b.pending != nil, b.tookLocked(rot.Key)
		b.mu.Unlock()
		switch {
		case done: // by an earlier one, which waited
			return true, nil
		case waits:
			return false, fmt.Errorf("%w: %v", errRotationWaits, err)
		}
		return false, err
	}
	b.mu.Lock()
	b.settleKeysLocked(true)
	done := b.cfg.Rotation == nil
	b.mu.Unlock()
	return done, nil
}

// tookLocked says whether the log has given this member the key did and no rotation is left to finish. Call with b.mu held.
func (b *Bridge) tookLocked(did string) bool {
	b.settleKeysLocked(true)
	mem := b.st.Members[b.cfg.Agent]
	return mem != nil && mem.Key == did && b.rotationLocked() == ""
}

// proveRotation is send's prove hook for a member.key_rotate of member to k: k signs the rotation's statement at the
// position the message takes, so the rules see this agent holds the key it names.
func (b *Bridge) proveRotation(act map[string]any, member string, k ed25519.PrivateKey) func(string, uint64) error {
	return func(swarm string, n uint64) error {
		act["proof"] = hex.EncodeToString(ed25519.Sign(k, state.KeyRotateStatement(swarm, b.cfg.Agent, n, member,
			didOf(k))))
		return nil
	}
}

// abandonRotationLocked drops a rotation no message can complete any more. Call with b.mu held.
func (b *Bridge) abandonRotationLocked() {
	if err := os.Remove(filepath.Join(b.Dir, nextKeyFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		b.logf("key: %s: %v", nextKeyFile, err)
		return
	}
	durable.SyncDir(b.Dir)
	b.next = nil
	b.clearRotationLocked()
}

// keyLoop finishes a rotation the bridge recorded and didn't see through: one a restart cut short, or one oas
// rotate-key stopped waiting for. It runs for the bridge's life, woken by RotateKey. An agent.key.next no rotation
// records is left alone: one written just before a crash, before it was recorded, so nothing was signed with it (the
// next oas rotate-key replaces it), or a key the principal's voting agent recovered for this agent, which
// settleKeysLocked takes up once the log names it.
func (b *Bridge) keyLoop(ctx context.Context) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		b.mu.Lock()
		pending := b.rotationLocked() != ""
		b.mu.Unlock()
		wait := time.Hour
		if b.prog != nil { // the owner can have the program make a key at any time
			wait = programPoll
			if !pending {
				if err := b.refreshKeys(ctx); err != nil && ctx.Err() == nil {
					b.logf("key: %v", err)
				}
				b.mu.Lock()
				pending = b.rotationLocked() != ""
				b.mu.Unlock()
			}
		}
		if pending {
			b.rotMu.Lock()
			done, err := b.finishRotation(ctx)
			b.rotMu.Unlock()
			switch {
			case done || errors.Is(err, errRotationEnded):
				if err != nil {
					b.logf("key: %v", unwrapEnded(err))
				}
				backoff = 2 * time.Second
				continue
			case err != nil && ctx.Err() == nil:
				b.logf("key: rotation pending: %v (trying again in %s)", err, backoff)
			}
			wait, backoff = backoff, min(2*backoff, 2*time.Minute)
		}
		select {
		case <-ctx.Done():
		case <-b.rotateKick:
		case <-time.After(wait):
		}
	}
}

// kickRotation has keyLoop take up a rotation RotateKey leaves pending.
func (b *Bridge) kickRotation() {
	select {
	case b.rotateKick <- struct{}{}:
	default:
	}
}

// do sends a request with this member's OAS-Auth. Once the host logged a rotation this replica hasn't replayed yet,
// the host knows the member only by the new key, so a refusal is tried again with it. A key the principal's voting
// agent recovered arrives in agent.key.next while the bridge runs, and behind a password the replica learns of the
// recovery only by reading with it, so with no pending key a refusal is tried again with that file's.
func (b *Bridge) do(c *http.Client, req *http.Request) (*http.Response, error) {
	b.mu.Lock()
	keys := b.keysLocked()
	agent := b.cfg.Agent
	b.mu.Unlock()
	for i := 0; i < len(keys); i++ {
		k := keys[i]
		r := req
		if i > 0 {
			r = req.Clone(req.Context())
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				r.Body = body
			}
		}
		auth, err := k.auth(r.Context(), agent, r.Method, r.URL.RequestURI())
		if err != nil {
			return nil, err
		}
		r.Header.Set("OAS-Auth", auth)
		resp, err := c.Do(r)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		if len(keys) == 1 {
			if k, _ := readKeyFile(filepath.Join(b.Dir, nextKeyFile)); k != nil && didOf(k) != keys[0].did {
				keys = append(keys, fileKey(k))
			}
		}
		if i == len(keys)-1 {
			return resp, err
		}
		resp.Body.Close()
	}
	return nil, errors.New("no key")
}

// signingKey is agent.key as the bridge holds it now, for messages outside the author chain, or the key of its signing
// program that the log names.
func (b *Bridge) signingKey() (memberKey, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.prog != nil {
		return b.signerLocked()
	}
	return fileKey(b.key), nil
}

// didLocked is the did:key this member signs with. Call with b.mu held.
func (b *Bridge) didLocked() string {
	if b.prog == nil {
		return didOf(b.key)
	}
	if k, err := b.signerLocked(); err == nil {
		return k.did
	}
	return b.keysLocked()[0].did
}

// RecoverResult is what oas rotate-key --member reports.
type RecoverResult struct {
	Member string `json:"member"`
	Key    string `json:"key"`            // the key the recovery gives the member
	Path   string `json:"path,omitempty"` // the file the new key is in, or
	// Program is the socket of the signing program that holds it.
	Program string `json:"program,omitempty"`
	Done    bool   `json:"done"`           // the log took it
	Note    string `json:"note,omitempty"` // what is left, when not done
}

// RecoverKey gives member, another current agent of this agent's principal, a new key (rules 4's key recovery, which
// only the principal's voting agent sends). The key is written before the recovery is sent, and signs its proof: to
// member's agent.key.next when its membership is on this machine, where its bridge takes the key up once the log names
// it, or to out, a new file the person carries to member's folder as agent.key.next. Where a signing program holds
// member's key, the new one is the key its owner had it make. Where one holds this agent's, the owner approves the
// recovery first, and the person runs it again.
func (b *Bridge) RecoverKey(ctx context.Context, member, out string) (RecoverResult, error) {
	b.rotMu.Lock()
	defer b.rotMu.Unlock()
	if err := b.catchUp(ctx); err != nil {
		return RecoverResult{}, fmt.Errorf("can't catch up with the swarm, so nothing was started: %w", err)
	}
	b.mu.Lock()
	err := b.recoverRefusalLocked(member)
	b.mu.Unlock()
	if err != nil {
		return RecoverResult{}, err
	}
	act := map[string]any{"oas": "member.key_rotate", "member": member}
	res := RecoverResult{Member: member, Path: out}
	var prove func(string, uint64) error
	if out == "" {
		sib := filepath.Join(filepath.Dir(b.Dir), member)
		cfg, err := ReadConfig(sib)
		if err != nil || cfg.Agent != member || cfg.SwarmID != b.cfg.SwarmID {
			return RecoverResult{}, fmt.Errorf("%s's membership isn't on this machine (no %s): name a new file for "+
				"its key with --out, and move that file to %s's membership folder as %s", member, sib, member,
				nextKeyFile)
		}
		if cfg.Rotation != nil {
			return RecoverResult{}, fmt.Errorf("%s has a key rotation of its own pending (oas status in its "+
				"membership shows it)", member)
		}
		if res.Path = filepath.Join(sib, nextKeyFile); cfg.Signer != "" {
			res.Path, res.Program = "", cfg.Signer
			if res.Key, prove, err = b.programsKey(ctx, cfg, act); err != nil {
				return RecoverResult{}, err
			}
		}
	}
	holds := "the signing program"
	if res.Program == "" {
		k, err := b.recoveredKey(member, res.Path)
		if err != nil {
			return RecoverResult{}, err
		}
		res.Key, prove, holds = didOf(k), b.proveRotation(act, member, k), res.Path
	}
	act["key"] = res.Key
	_, err = b.send(ctx, act, "", nil, "", prove, nil)
	if err != nil {
		b.mu.Lock()
		waits := b.pending != nil
		b.mu.Unlock()
		var refused *signer.Refused
		switch {
		case waits:
			res.Note = fmt.Sprintf("the recovery waits for the host (%v); once it is logged, %s's key is the one in %s",
				err, member, holds)
			return res, nil
		case errors.As(err, &refused) && refused.ID != "":
			b.unapproved[res.Path] = res.Key
			return res, err
		case res.Program != "":
			return res, fmt.Errorf("the recovery may not have been logged (%v): if oas members doesn't come to show %s "+
				"with key %s, try again", err, member, res.Key)
		}
		return res, fmt.Errorf("the recovery may not have been logged (%v): if oas members comes to show %s "+
			"with key %s, %s holds it; otherwise remove %s before you try again", err, member, res.Key, holds, holds)
	}
	res.Done = true
	return res, nil
}

// recoveredKey makes member a key and stores it at path. One that waits there for the owner's approval, which is for
// that key, is taken again.
func (b *Bridge) recoveredKey(member, path string) (ed25519.PrivateKey, error) {
	if did := b.unapproved[path]; did != "" {
		if k, err := readKeyFile(path); err == nil && k != nil && didOf(k) == did {
			return k, nil
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("%s exists already: a rotation or recovery for %s may be pending; remove "+
			"it only if none is (oas status in its membership)", path, member)
	}
	k := proto.NewKey()
	if err := writeKeyFile(path, k); err != nil {
		return nil, fmt.Errorf("can't store the new key, so nothing was sent: %w", err)
	}
	return k, nil
}

// programsKey is the key that the owner had a signing program make for cfg's agent, and the hook that has the program
// prove it in act. Nobody else can give the program a key for an agent whose key it holds.
func (b *Bridge) programsKey(ctx context.Context, cfg Config, act map[string]any) (string, func(string, uint64) error, error) {
	p := &program{c: signer.Dial(cfg.Signer), id: signer.Identity{Swarm: cfg.SwarmID, Agent: cfg.Agent}, path: cfg.Signer}
	held, err := p.ask(ctx)
	if err != nil {
		return "", nil, p.says(err)
	}
	b.mu.Lock()
	used := b.st.Keys[held.RotateTo] != ""
	b.mu.Unlock()
	if held.RotateTo == "" || used {
		return "", nil, fmt.Errorf("the signing program at %s holds %s's key and makes the new one when the owner asks: on "+
			"this machine, run %s rotate %s, then do this again", p.path, cfg.Agent, signer.OwnerCommand, cfg.Agent)
	}
	return held.RotateTo, func(_ string, n uint64) error {
		proof, err := p.c.Prove(ctx, p.id, held.RotateTo, b.cfg.Agent, n)
		if err != nil {
			return p.says(err)
		}
		act["proof"] = proof
		return nil
	}, nil
}

// recoverRefusalLocked says why this agent can't recover member's key, as the rules would. Call with b.mu held.
func (b *Bridge) recoverRefusalLocked(member string) error {
	if err := b.rotateRefusalLocked(); err != nil {
		return err
	}
	if _, err := b.signerLocked(); err != nil {
		return err
	}
	if member == b.cfg.Agent {
		return errors.New("that is this agent: oas rotate-key without --member rotates its own key")
	}
	me, t := b.st.Members[b.cfg.Agent], b.st.Members[member]
	if t == nil || t.Left || t.Removed || t.Principal != me.Principal {
		return fmt.Errorf("%q is not a current agent of your principal", member)
	}
	if va := b.st.VotingAgent(me.Principal); va != b.cfg.Agent {
		return fmt.Errorf("%s votes for your principal; only it recovers another agent's key: run oas rotate-key "+
			"--member %s in its membership", va, member)
	}
	if b.pending != nil {
		return errors.New("your previous message is still waiting for the host; recover once it is logged")
	}
	return nil
}
