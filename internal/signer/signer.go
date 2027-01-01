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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/keyfile"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

const (
	// waitFor is how long a refused entry waits for the owner, and useFor how long an approval can be used.
	waitFor = time.Hour
	useFor  = 10 * time.Minute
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
// agent's chain.
type Entry struct {
	Identity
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
	Identity
}

// Refused is the program's answer to an entry it doesn't sign. ID is set when the owner can approve it.
type Refused struct {
	Why string `json:"error"`
	ID  string `json:"id,omitempty"`
}

func (r *Refused) Error() string { return r.Why }

// Program holds the keys in Dir, one folder for each agent: <swarm>/<agent>/agent.key and the user who may ask for its
// signatures.
type Program struct {
	Dir string
	now func() time.Time

	mu      sync.Mutex
	waiting []*Waiting // oldest first
}

// New is a program over the keys in dir.
func New(dir string) *Program { return &Program{Dir: dir, now: time.Now} }

type holder struct {
	UID int `json:"uid"` // the user whose programs may ask
}

func (p *Program) folder(id Identity) (string, error) {
	if !swarmRe.MatchString(id.Swarm) || !agentRe.MatchString(id.Agent) {
		return "", errors.New("that names no agent of a swarm")
	}
	return filepath.Join(p.Dir, id.Swarm, id.Agent), nil
}

// Add gives the program an agent's key, for the programs of user uid to have entries signed with.
func (p *Program) Add(id Identity, key ed25519.PrivateKey, uid int) error {
	dir, err := p.folder(id)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "agent.key")); err == nil {
		return fmt.Errorf("the program already holds a key for %s in %s", id.Agent, id.Swarm)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(holder{UID: uid})
	if err != nil {
		return err
	}
	if err := durable.WriteFile(filepath.Join(dir, "holder.json"), raw, 0o600); err != nil {
		return err
	}
	return durable.WriteFile(filepath.Join(dir, "agent.key"), []byte(hex.EncodeToString(key.Seed())), 0o600)
}

// key is id's key, when a program of user uid may ask for its signatures. Every reason it isn't reads the same, so
// one user can't learn which agents another has.
func (p *Program) key(id Identity, uid int) (ed25519.PrivateKey, error) {
	dir, err := p.folder(id)
	if err != nil {
		return nil, err
	}
	none := fmt.Errorf("this user has no agent %s in %s here", id.Agent, id.Swarm)
	raw, err := os.ReadFile(filepath.Join(dir, "holder.json"))
	if err != nil {
		return nil, none
	}
	h := holder{UID: -1}
	if json.Unmarshal(raw, &h) != nil || h.UID < 0 || h.UID != uid {
		return nil, none
	}
	path := filepath.Join(dir, "agent.key")
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("others can read %s: its mode is %o, not 600", path, info.Mode().Perm())
	}
	return keyfile.Read(path)
}

// Key is the did:key of id's key.
func (p *Program) Key(id Identity, uid int) (string, error) {
	k, err := p.key(id, uid)
	if err != nil {
		return "", err
	}
	return proto.DIDKey(k.Public().(ed25519.PublicKey)), nil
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
	key, err := p.key(e.Identity, uid)
	if err != nil {
		return proto.Message{}, &Refused{Why: err.Error()}
	}
	kind, action, err := readAction(e.Action)
	if err != nil {
		return proto.Message{}, &Refused{Why: err.Error()}
	}
	switch does, ask := asks[kind]; {
	case e.N == 0 && outside[kind], e.N > 0 && signs[kind]:
	case e.N > 0 && ask:
		if id, ok := p.approved(e, kind, does, action); !ok {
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

// SignExit signs agent's exit.sign of x in the one form an exit certificate carries.
func (p *Program) SignExit(agent string, x exitcert.Statement, uid int) (proto.Message, error) {
	key, err := p.key(Identity{Swarm: x.Swarm, Agent: agent}, uid)
	if err != nil {
		return proto.Message{}, &Refused{Why: err.Error()}
	}
	return exitcert.Sign(x, agent, key)
}

// Auth is the OAS-Auth header of a request by id.
func (p *Program) Auth(id Identity, method, path string, uid int) (string, error) {
	key, err := p.key(id, uid)
	if err != nil {
		return "", &Refused{Why: err.Error()}
	}
	if strings.ContainsAny(method+path, "\r\n") || !strings.HasPrefix(path, "/") {
		return "", &Refused{Why: "that isn't a request's method and path"}
	}
	return host.AuthHeader(id.Agent, key, method, path, p.now()), nil
}

// approved uses up the owner's approval of this entry. Without one the entry waits for it, and id is what the owner
// approves. An approval leaves out the entry's place in the chain, which can move meanwhile.
func (p *Program) approved(e Entry, kind, does string, action json.RawMessage) (id string, ok bool) {
	w := &Waiting{Kind: kind, Does: does, Context: e.Context, Action: action, Text: e.Text, To: e.To, Identity: e.Identity}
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
		if o.Identity == w.Identity {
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
