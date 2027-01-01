// Package signer is the program that holds agents' keys and signs for them. It runs as a system user of its own, so an
// agent, which runs as its person, can have an entry signed and can't read the key. Hiding the key isn't enough when
// any signature can be asked for, so the program builds what it signs itself, from the kinds it knows (kinds.go), and
// signs the ones that would give the agent away only when the owner has approved that very entry.
//
// It can't help where the agent has administrator rights: whoever is root reads the key and approves.
package signer

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

const (
	// waitFor is how long a refused entry waits for the owner, and useFor how long an approval can be used.
	waitFor = time.Hour
	useFor  = 10 * time.Minute
	// maxAgents bounds the agents of one user, and maxKeys the keys of one agent: its first and those it rotated to.
	maxAgents = 64
	maxKeys   = 32
	// maxWaiting bounds the entries of one agent that wait for its owner; the oldest goes first.
	maxWaiting = 16
)

var (
	swarmRe = regexp.MustCompile(`^oas1[a-z2-7]{52}$`)
	agentRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// Identity names an agent in a swarm. Its key signs for that swarm alone.
type Identity struct {
	Swarm string `json:"swarm"`
	Agent string `json:"agent"`
}

// Entry is what the program is asked to sign: a message's contents, never its bytes. N 0 is a message outside the
// agent's chain. Key is the did:key to sign with, one of the agent's.
type Entry struct {
	Identity
	Key     string          `json:"key"`
	Context string          `json:"context"`
	Action  json.RawMessage `json:"action"`
	Text    string          `json:"text,omitempty"`
	To      []string        `json:"to,omitempty"`
	Seen    string          `json:"seen,omitempty"`
	N       uint64          `json:"n,omitempty"`
	Prev    string          `json:"prev,omitempty"`
}

// Waiting is an entry the program refused and the owner can approve. ID is the digest of everything the owner is
// shown, so an approval is good for that entry and no other.
type Waiting struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Does    string          `json:"does"`
	Context string          `json:"context"`
	Action  json.RawMessage `json:"action"`
	Text    string          `json:"text,omitempty"`
	To      []string        `json:"to,omitempty"`
	Until   time.Time       `json:"until"`
	OK      bool            `json:"approved"`
	UID     int             `json:"uid"`
	Identity
}

// Refused is the program's answer to an entry it doesn't sign. ID is set when the owner can approve it.
type Refused struct {
	Why string `json:"error"`
	ID  string `json:"id,omitempty"`
}

func (r *Refused) Error() string { return r.Why }

// Program holds the keys in Dir, a folder for each agent of each user: <uid>/<swarm>/<agent>, with a file <name>.key
// for each of its keys and, in rotate, the did:key the owner has it rotate to.
type Program struct {
	Dir string
	now func() time.Time

	files   sync.Mutex // guards what Add and Rotate write
	mu      sync.Mutex
	waiting []*Waiting // oldest first
}

// New is a program over the keys in dir.
func New(dir string) *Program { return &Program{Dir: dir, now: time.Now} }

// Keys are an agent's keys as the program tells of them: their did:keys, and the one the owner has it rotate to.
type Keys struct {
	Keys     []string `json:"keys"`
	RotateTo string   `json:"rotate_to,omitempty"`
}

// Held is an agent whose keys the program holds.
type Held struct {
	UID int `json:"uid"`
	Identity
	Keys
}

const rotateFile = "rotate"

func (p *Program) folder(id Identity, uid int) (string, error) {
	if uid < 0 || !swarmRe.MatchString(id.Swarm) || !agentRe.MatchString(id.Agent) {
		return "", &Refused{Why: "that names no agent of a swarm"}
	}
	return filepath.Join(p.Dir, strconv.Itoa(uid), id.Swarm, id.Agent), nil
}

// Add gives the program an agent's keys, from a program of user uid, whose programs alone have it sign: the key the
// swarm knows and, where there is one, the key before it, which the swarm knows again if an exit drops the rotation.
// The program takes keys only once; a command that was cut short can be run again, with the keys it still has.
func (p *Program) Add(id Identity, keys []ed25519.PrivateKey, uid int) error {
	dir, err := p.folder(id, uid)
	if err != nil {
		return err
	}
	if len(keys) < 1 || len(keys) > 2 {
		return &Refused{Why: "an agent comes with one key, or two"}
	}
	given := make(map[string]ed25519.PrivateKey, len(keys))
	for _, k := range keys {
		given[didOf(k)] = k
	}
	p.files.Lock()
	defer p.files.Unlock()
	held, err := p.keys(dir)
	if err != nil {
		return err
	}
	fresh := 0
	for did := range given {
		if held[did] == nil {
			fresh++
		}
	}
	if fresh == 0 {
		return nil
	}
	for did := range held {
		if given[did] == nil {
			return &Refused{Why: fmt.Sprintf("the program already holds another key for %s in %s", id.Agent, id.Swarm)}
		}
	}
	if all, err := filepath.Glob(filepath.Join(p.Dir, strconv.Itoa(uid), "*", "*")); err != nil ||
		len(held) == 0 && len(all) >= maxAgents {
		return &Refused{Why: fmt.Sprintf("this user has %d agents here, and no more fit", len(all))}
	}
	for did, k := range given {
		if held[did] == nil {
			if err := p.store(dir, k); err != nil {
				return err
			}
		}
	}
	return nil
}

// store writes key into dir under a name of its own.
func (p *Program) store(dir string, key ed25519.PrivateKey) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(didOf(key)))
	return durable.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:8])+".key"), []byte(hex.EncodeToString(key.Seed())),
		0o600)
}

func didOf(k ed25519.PrivateKey) string { return proto.DIDKey(k.Public().(ed25519.PublicKey)) }

// keys reads the keys in an agent's folder by did:key; a folder that isn't there has none.
func (p *Program) keys(dir string) (map[string]ed25519.PrivateKey, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.key"))
	if err != nil {
		return nil, err
	}
	out := make(map[string]ed25519.PrivateKey, len(files))
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("others can read %s: its mode is %o, not 600", path, info.Mode().Perm())
		}
		k, err := keyfile.Read(path)
		if err != nil {
			return nil, err
		}
		out[didOf(k)] = k
	}
	return out, nil
}

// key is id's key did, for a program of user uid.
func (p *Program) key(id Identity, did string, uid int) (ed25519.PrivateKey, error) {
	dir, err := p.folder(id, uid)
	if err != nil {
		return nil, err
	}
	held, err := p.keys(dir)
	if err != nil {
		return nil, err
	}
	if held[did] == nil {
		return nil, &Refused{Why: fmt.Sprintf("the program holds no key %q of this user's for %s in %s", did, id.Agent,
			id.Swarm)}
	}
	return held[did], nil
}

// Keys tells of id's keys, for a program of user uid.
func (p *Program) Keys(id Identity, uid int) (Keys, error) {
	dir, err := p.folder(id, uid)
	if err != nil {
		return Keys{}, err
	}
	held, err := p.keys(dir)
	if err != nil {
		return Keys{}, err
	}
	to, err := rotateTo(dir)
	return Keys{Keys: slices.Sorted(maps.Keys(held)), RotateTo: to}, err
}

func rotateTo(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, rotateFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(raw)), err
}

// Agents lists every agent the program holds keys for.
func (p *Program) Agents() ([]Held, error) {
	dirs, err := filepath.Glob(filepath.Join(p.Dir, "*", "*", "*"))
	if err != nil {
		return nil, err
	}
	out := make([]Held, 0, len(dirs))
	for _, dir := range dirs {
		swarm := filepath.Dir(dir)
		uid, err := strconv.Atoi(filepath.Base(filepath.Dir(swarm)))
		if err != nil {
			continue
		}
		h := Held{UID: uid, Identity: Identity{Swarm: filepath.Base(swarm), Agent: filepath.Base(dir)}}
		if h.Keys, err = p.Keys(h.Identity, uid); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// Rotate makes id a new key for its owner and lets it rotate to that one: no key an agent's process could ever have
// read is as good.
func (p *Program) Rotate(id Identity, uid int) (string, error) {
	dir, err := p.folder(id, uid)
	if err != nil {
		return "", err
	}
	p.files.Lock()
	defer p.files.Unlock()
	held, err := p.keys(dir)
	switch {
	case err != nil:
		return "", err
	case len(held) == 0:
		return "", &Refused{Why: fmt.Sprintf("the program holds no key of user %d for %s in %s", uid, id.Agent, id.Swarm)}
	case len(held) >= maxKeys:
		return "", &Refused{Why: fmt.Sprintf("%s has %d keys already", id.Agent, len(held))}
	}
	k := proto.NewKey()
	if err := p.store(dir, k); err != nil {
		return "", err
	}
	return didOf(k), durable.WriteFile(filepath.Join(dir, rotateFile), []byte(didOf(k)+"\n"), 0o600)
}

// readAction is an action as the program signs it, and its kind. Go reads a JSON object's names whatever their case
// and takes the last of two, so an action could show one kind here and another to a reader: the action is written
// anew with one name for its kind.
func readAction(raw json.RawMessage) (string, json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return "", nil, errors.New("the action isn't a JSON object")
	}
	for name := range fields {
		if name != "oas" && strings.EqualFold(name, "oas") {
			return "", nil, fmt.Errorf("the action names its kind in %q, not \"oas\"", name)
		}
	}
	var kind string
	if json.Unmarshal(fields["oas"], &kind) != nil || kind == "" {
		return "", nil, errors.New("the action has no kind")
	}
	out, err := json.Marshal(fields)
	return kind, out, err
}

// Sign builds and signs e for a program of user uid, or returns a *Refused.
func (p *Program) Sign(e Entry, uid int) (proto.Message, error) {
	key, err := p.key(e.Identity, e.Key, uid)
	if err != nil {
		return proto.Message{}, err
	}
	kind, action, err := readAction(e.Action)
	if err != nil {
		return proto.Message{}, &Refused{Why: err.Error()}
	}
	switch does, ask := asks[kind]; {
	case e.N == 0 && outside[kind], e.N > 0 && signs[kind]:
	case e.N > 0 && ask:
		if proved, err := p.rotation(e, kind, action, uid); err != nil {
			return proto.Message{}, err
		} else if proved != nil {
			action = proved
		} else if id, ok := p.approved(e, kind, does, unproved(kind, action), uid); !ok {
			return proto.Message{}, &Refused{ID: id, Why: fmt.Sprintf("%s %s, so the owner approves it first", kind, does)}
		}
	case e.N == 0:
		return proto.Message{}, &Refused{Why: fmt.Sprintf("%q isn't signed outside the agent's chain", kind)}
	default:
		return proto.Message{}, &Refused{Why: fmt.Sprintf("this version signs no %q", kind)}
	}
	m, err := proto.NewMessage(e.Context, action, e.Text)
	if err != nil {
		return proto.Message{}, err
	}
	err = proto.Sign(&m, proto.Meta{Swarm: e.Swarm, Author: e.Agent, N: e.N, Prev: e.Prev, To: e.To, Seen: e.Seen}, key)
	return m, err
}

// rotation is the action of an agent's rotation to the key its owner had the program make, with that key's proof, or
// nil for any other action. The owner has approved it, and it may be signed again at each place in the chain it takes
// until the log has it.
func (p *Program) rotation(e Entry, kind string, action json.RawMessage, uid int) (json.RawMessage, error) {
	if kind != "member.key_rotate" {
		return nil, nil
	}
	var fields map[string]string
	if json.Unmarshal(action, &fields) != nil || len(fields) != 2 || fields["key"] == "" {
		return nil, nil
	}
	dir, err := p.folder(e.Identity, uid)
	if err != nil {
		return nil, err
	}
	if to, err := rotateTo(dir); err != nil || to != fields["key"] {
		return nil, err
	}
	next, err := p.key(e.Identity, fields["key"], uid)
	if err != nil {
		return nil, err
	}
	fields["proof"] = hex.EncodeToString(ed25519.Sign(next, state.KeyRotateStatement(e.Swarm, e.Agent, e.N, e.Agent,
		fields["key"])))
	return json.Marshal(fields)
}

// unproved is an action as the owner approves it: a change of key without the new key's proof, which covers the entry's
// place in the chain. The rules take only the proof that fits the entry, so it says nothing the entry doesn't.
func unproved(kind string, action json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if kind != "member.key_rotate" || json.Unmarshal(action, &fields) != nil || fields["proof"] == nil {
		return action
	}
	delete(fields, "proof")
	out, err := json.Marshal(fields)
	if err != nil {
		return action
	}
	return out
}

// Prove is the proof of key, the one the owner had the program make for id, that id takes it up at entry n of agent
// by, which recovers id. The rules ask for by's signature on that entry too, and take only an agent that may recover.
func (p *Program) Prove(id Identity, key, by string, n uint64, uid int) (string, error) {
	dir, err := p.folder(id, uid)
	if err != nil {
		return "", err
	}
	if n == 0 || !agentRe.MatchString(by) {
		return "", &Refused{Why: "that isn't an agent's entry"}
	}
	if to, err := rotateTo(dir); err != nil {
		return "", err
	} else if to == "" || to != key {
		return "", &Refused{Why: fmt.Sprintf("%q isn't the key the owner had the program make for %s", key, id.Agent)}
	}
	k, err := p.key(id, key, uid)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(ed25519.Sign(k, state.KeyRotateStatement(id.Swarm, by, n, id.Agent, key))), nil
}

// SignExit signs agent's exit.sign of x, with its key did, in the one form an exit certificate carries.
func (p *Program) SignExit(agent, did string, x exitcert.Statement, uid int) (proto.Message, error) {
	key, err := p.key(Identity{Swarm: x.Swarm, Agent: agent}, did, uid)
	if err != nil {
		return proto.Message{}, err
	}
	return exitcert.Sign(x, agent, key)
}

// Auth is the OAS-Auth header of a request by id, signed with its key did.
func (p *Program) Auth(id Identity, did, method, path string, uid int) (string, error) {
	key, err := p.key(id, did, uid)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(method+path, "\r\n") || !strings.HasPrefix(path, "/") {
		return "", &Refused{Why: "that isn't a request's method and path"}
	}
	return host.AuthHeader(id.Agent, key, method, path, p.now()), nil
}

// approved uses up the owner's approval of this entry. Without one the entry waits for it, and id is what the owner
// approves. An approval leaves out the entry's place in the chain, which can move meanwhile.
func (p *Program) approved(e Entry, kind, does string, action json.RawMessage, uid int) (id string, ok bool) {
	w := &Waiting{Kind: kind, Does: does, Context: e.Context, Action: action, Text: e.Text, To: e.To, UID: uid,
		Identity: e.Identity}
	raw, err := json.Marshal(w)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(raw)
	w.ID = hex.EncodeToString(sum[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	mine, oldest := 0, -1
	for i, o := range p.waiting {
		if o.ID == w.ID {
			if o.OK {
				p.waiting = append(p.waiting[:i:i], p.waiting[i+1:]...)
			}
			return w.ID, o.OK
		}
		if o.Identity == w.Identity && o.UID == uid {
			if mine++; oldest < 0 {
				oldest = i
			}
		}
	}
	if mine >= maxWaiting {
		p.waiting = append(p.waiting[:oldest:oldest], p.waiting[oldest+1:]...)
	}
	w.Until = p.now().Add(waitFor)
	p.waiting = append(p.waiting, w)
	return w.ID, false
}

// Waiting lists what waits for the owner, oldest first.
func (p *Program) Waiting() []Waiting {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	out := make([]Waiting, 0, len(p.waiting))
	for _, w := range p.waiting {
		out = append(out, *w)
	}
	return out
}

// Approve lets the entry with this full id be signed once, within useFor.
func (p *Program) Approve(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	for _, w := range p.waiting {
		if w.ID == id {
			w.OK, w.Until = true, p.now().Add(useFor)
			return nil
		}
	}
	return errors.New("nothing with that id waits for approval")
}

// expire drops what waited or stayed approved too long. Call with p.mu held.
func (p *Program) expire() {
	now, kept := p.now(), p.waiting[:0]
	for _, w := range p.waiting {
		if now.Before(w.Until) {
			kept = append(kept, w)
		}
	}
	clear(p.waiting[len(kept):])
	p.waiting = kept
}
