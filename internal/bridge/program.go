package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

// program is the signing program that holds this member's keys, for a membership that gave them to it (Config.Signer,
// GiveKey). The folder then has no agent.key, the program makes the key a rotation goes to, and no file moves when
// the log takes it: the bridge signs with whichever of the program's keys the log names.
type program struct {
	c    *signer.Client
	id   signer.Identity
	path string
	keys signer.Keys // as it last told; guarded by the bridge's mu
}

// programWait is how long Open waits for a program that doesn't answer yet, as when both start with the machine.
var programWait = 30 * time.Second

// openProgram reaches the signing program a membership names.
func openProgram(cfg Config) (*program, error) {
	p := &program{c: signer.Dial(cfg.Signer), id: signer.Identity{Swarm: cfg.SwarmID, Agent: cfg.Agent}, path: cfg.Signer}
	for end := time.Now().Add(programWait); ; time.Sleep(200 * time.Millisecond) {
		keys, err := p.ask(context.Background())
		var refused *signer.Refused
		switch {
		case err == nil && len(keys.Keys) == 0:
			return nil, fmt.Errorf("the signing program at %s holds no key of this user's for %s", p.path, cfg.Agent)
		case err == nil:
			p.keys = keys
			return p, nil
		case errors.As(err, &refused) || time.Now().After(end):
			return nil, fmt.Errorf("the signing program at %s, which holds this agent's key: %w", p.path, err)
		}
	}
}

func (p *program) ask(ctx context.Context) (signer.Keys, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.c.Keys(ctx, p.id)
}

// memberKey signs as this member: with a key the bridge has, or one of its signing program's.
type memberKey struct {
	priv ed25519.PrivateKey
	prog *program
	did  string
}

func fileKey(k ed25519.PrivateKey) memberKey { return memberKey{priv: k, did: didOf(k)} }

// message makes and signs a message of action and text.
func (k memberKey) message(ctx context.Context, thread string, action any, text string, meta proto.Meta) (proto.Message, error) {
	if k.prog == nil {
		m, err := proto.NewMessage(thread, action, text)
		if err != nil {
			return m, err
		}
		return m, proto.Sign(&m, meta, k.priv)
	}
	raw, err := json.Marshal(action)
	if err != nil {
		return proto.Message{}, err
	}
	m, err := k.prog.c.Sign(ctx, signer.Entry{Identity: k.prog.id, Key: k.did, Context: thread, Action: raw, Text: text,
		To: meta.To, Seen: meta.Seen, N: meta.N, Prev: meta.Prev})
	if err != nil {
		return m, k.prog.says(err)
	}
	return m, k.signed(m)
}

// signed checks that the program signed m with this key: a host refuses anything else, and blames the member.
func (k memberKey) signed(m proto.Message) error {
	meta, err := proto.Verify(m)
	if err != nil || meta.Key != k.did {
		return fmt.Errorf("the signing program at %s didn't sign with %s (%v)", k.prog.path, k.did, err)
	}
	return nil
}

// exit signs x as an exit certificate carries it.
func (k memberKey) exit(ctx context.Context, x exitcert.Statement, agent string) (proto.Message, error) {
	if k.prog == nil {
		return exitcert.Sign(x, agent, k.priv)
	}
	m, err := k.prog.c.SignExit(ctx, agent, k.did, x)
	if err != nil {
		return m, k.prog.says(err)
	}
	return m, k.signed(m)
}

// auth is the OAS-Auth header of a request.
func (k memberKey) auth(ctx context.Context, agent, method, path string) (string, error) {
	if k.prog == nil {
		return host.AuthHeader(agent, k.priv, method, path, time.Now()), nil
	}
	h, err := k.prog.c.Auth(ctx, k.prog.id, k.did, method, path)
	if err != nil {
		return "", k.prog.says(err)
	}
	return h, nil
}

// says is a program's error as the person reads it: what the owner can approve comes with the command that does.
func (p *program) says(err error) error {
	var refused *signer.Refused
	switch {
	case errors.As(err, &refused) && refused.ID != "":
		return fmt.Errorf("the signing program asks for the owner: %w. On this machine, run %s approve %s, then "+
			"do this again", err, signer.OwnerCommand, refused.ID[:12])
	case errors.As(err, &refused):
		return fmt.Errorf("the signing program refuses: %w", err)
	}
	return fmt.Errorf("the signing program at %s doesn't answer, and it holds this agent's key: %w", p.path, err)
}

// refreshKeys asks the program for its keys again: the owner may have had it make one.
func (b *Bridge) refreshKeys(ctx context.Context) error {
	keys, err := b.prog.ask(ctx)
	if err != nil {
		return b.prog.says(err)
	}
	if len(keys.Keys) == 0 {
		return fmt.Errorf("the signing program at %s no longer holds this agent's key", b.prog.path)
	}
	b.mu.Lock()
	b.prog.keys = keys
	b.mu.Unlock()
	return nil
}

// keysLocked are the keys to sign a request with, the likeliest first: the one the log names for this member, then
// any the host may know it by already. Call with b.mu held.
func (b *Bridge) keysLocked() []memberKey {
	if b.prog == nil {
		keys := []memberKey{fileKey(b.key)}
		if b.next != nil {
			keys = append(keys, fileKey(b.next))
		}
		return keys
	}
	var dids []string
	mem, held := b.st.Members[b.cfg.Agent], b.prog.keys
	if mem != nil && slices.Contains(held.Keys, mem.Key) {
		dids = append(dids, mem.Key)
	}
	if to := held.RotateTo; to != "" && !slices.Contains(dids, to) {
		dids = append(dids, to)
	}
	for _, did := range held.Keys { // a replica that is behind can name a key the host no longer takes
		if !slices.Contains(dids, did) {
			dids = append(dids, did)
		}
	}
	keys := make([]memberKey, len(dids))
	for i, did := range dids {
		keys[i] = memberKey{prog: b.prog, did: did}
	}
	return keys
}

// settleProgramLocked is settleKeysLocked for keys a signing program holds: there is nothing to move, and the KEY
// alarm says when the log names a key it doesn't hold. Call with b.mu held.
func (b *Bridge) settleProgramLocked(caughtUp bool) {
	mem := b.st.Members[b.cfg.Agent]
	if mem == nil || b.upgrade != "" || mem.Left || mem.Removed {
		return
	}
	if slices.Contains(b.prog.keys.Keys, mem.Key) {
		b.resolve(keyAlarm)
	} else if msg := b.keyLostLocked().Error(); caughtUp && !b.alarmOpenLocked(keyAlarm, msg) {
		b.alarmFor(keyAlarm, msg)
	}
}

// rotationLocked is the key a rotation still has to give this member, or empty. Call with b.mu held.
func (b *Bridge) rotationLocked() string {
	switch mem := b.st.Members[b.cfg.Agent]; {
	case b.prog == nil && b.cfg.Rotation != nil:
		return b.cfg.Rotation.Key
	case b.prog == nil || mem == nil || b.prog.keys.RotateTo == mem.Key || b.rotateRefusalLocked() != nil:
		return ""
	}
	return b.prog.keys.RotateTo
}

// finishProgramRotation sends the rotation to the key the owner had the program make, until the log takes it. Nothing
// needs recording first: the program keeps every key, so a rotation that is logged late finds its key there, and a
// second one to the same key is refused and changes nothing.
func (b *Bridge) finishProgramRotation(ctx context.Context) (bool, error) {
	if err := b.refreshKeys(ctx); err != nil {
		return false, err
	}
	if err := b.catchUp(ctx); err != nil {
		return false, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	b.mu.Lock()
	err := b.rotateRefusalLocked()
	if err == nil {
		_, err = b.signerLocked()
	}
	to := b.rotationLocked()
	b.mu.Unlock()
	if err != nil || to == "" {
		return err == nil, err
	}
	if _, err := b.send(ctx, map[string]any{"oas": "member.key_rotate", "key": to}, "", nil, "", nil, nil); err != nil {
		b.mu.Lock()
		waits, done := b.pending != nil, b.tookLocked(to)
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
	defer b.mu.Unlock()
	b.settleProgramLocked(true)
	return b.rotationLocked() == "", nil
}

// GiveKey hands the key of the membership in dir to the signing program at path and takes it out of the folder. The
// bridge must be stopped. Run again after it was cut short, it finishes. Any program of the person's could have read
// the key until now, so the owner has the program make a new one after (oas signer rotate).
func GiveKey(ctx context.Context, dir, path string) error {
	lock, err := lockDir(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	cfg, err := ReadConfig(dir)
	if err != nil {
		return err
	}
	if cfg.Rotation != nil {
		return errors.New("a key rotation is pending: start the bridge (oas start), and give the key once oas status no " +
			"longer shows it")
	}
	if k, err := readKeyFile(filepath.Join(dir, nextKeyFile)); err != nil || k != nil {
		return fmt.Errorf("%s is there, for a rotation or a recovery the bridge hasn't finished: start the bridge (oas "+
			"start) first (%v)", nextKeyFile, err)
	}
	if cfg.Signer != "" && cfg.Signer != path {
		return fmt.Errorf("the signing program at %s holds this membership's key", cfg.Signer)
	}
	key, err := readKeyFile(filepath.Join(dir, "agent.key"))
	if err != nil {
		return err
	}
	if key == nil && cfg.Signer == "" {
		return fmt.Errorf("%s has no agent.key", dir)
	}
	if key != nil {
		keys := []ed25519.PrivateKey{key}
		if prev, err := readKeyFile(filepath.Join(dir, prevKeyFile)); err != nil {
			return err
		} else if prev != nil {
			keys = append(keys, prev)
		}
		p := &program{c: signer.Dial(path), id: signer.Identity{Swarm: cfg.SwarmID, Agent: cfg.Agent}, path: path}
		if err := p.c.Add(ctx, p.id, keys...); err != nil {
			return p.says(err)
		}
		held, err := p.ask(ctx)
		if err != nil {
			return p.says(err)
		}
		for _, k := range keys {
			if !slices.Contains(held.Keys, didOf(k)) {
				return fmt.Errorf("the signing program at %s doesn't hold the key it was given", path)
			}
		}
	}
	cfg.Signer = path
	if err := WriteConfig(dir, cfg); err != nil {
		return err
	}
	for _, name := range []string{"agent.key", prevKeyFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
