package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/earakely-scale/OpenAgentSwarm/internal/create"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// heldCreate is oas create for a swarm its members hold, up to what needs a live registry: the options checked on this
// computer, each directory's word on who runs it, the summary, and the first entry signed and checked as the swarm's
// members will check it. Claim and StartSeat are the steps after, passed in so that they plug in without touching the
// rest. No command reaches it yet.
type heldCreate struct {
	Options create.Options
	// Profile and Harness are the founder's agent as the first entry's profile text says: the first entry has no other
	// place for its model, skills and harness.
	Profile     state.Profile
	Harness     string
	PasswordEnv string          // the variable holding the join password, for --password without a terminal
	Prompter    create.Prompter // nil without a terminal
	Registry    *create.Endpoint
	// Agent is the founder's agent, and Key, Machine and Seat the keys its first seat signs with, each new.
	Agent              string
	Key, Machine, Seat ed25519.PrivateKey
	// Person is the founder's person key, and PersonSign its signature over the founding statement.
	Person     string
	PersonSign func([]byte) (string, error)
	Describe   func(context.Context, *create.Plan) error
	Claim      func(context.Context, *heldFirst) error // nil until the claim route is open
	StartSeat  func(context.Context, *heldFirst) error
	Out        io.Writer
}

// heldFirst is a signed first entry, with the documents its texts stand for, as the claim and the first seat take it.
type heldFirst struct {
	Plan           *create.Plan
	Entry          []byte // the signed message's canonical bytes
	First          state.First
	About, Profile []byte
}

var errClaimNotOpen = errors.New("Claiming a handle isn't open yet: the first entry was signed on this computer, and " +
	"nothing was sent.")

func (h *heldCreate) run(ctx context.Context) (*heldFirst, error) {
	list := state.SeatSettingList()
	asked, err := create.Ask(&h.Options, h.Prompter, h.PasswordEnv)
	if err != nil {
		return nil, err
	}
	p, err := create.Check(h.Options, list, h.Registry)
	if err != nil {
		return nil, err
	}
	if err := create.CheckProfile(h.Profile.Description); err != nil {
		return nil, err
	}
	join, err := heldJoin(p.Password, asked, h.PasswordEnv)
	if err != nil {
		return nil, err
	}
	if err := h.Describe(ctx, p); err != nil {
		return nil, err
	}
	fmt.Fprint(h.Out, create.Summary(p, list))
	f, err := h.sign(p, join, list)
	if err != nil {
		return nil, err
	}
	if p.Registry != nil {
		if h.Claim == nil {
			return f, errClaimNotOpen
		}
		if err := h.Claim(ctx, f); err != nil {
			return f, err
		}
	}
	return f, h.StartSeat(ctx, f)
}

// sign makes the first entry from p and checks it with state.CheckFirst, as a member reads it, before anything is sent.
func (h *heldCreate) sign(p *create.Plan, join state.Join, list []create.Setting) (*heldFirst, error) {
	about := given(map[string]any{"goal": p.Goal, "description": p.Description, "tags": p.Tags, "license": p.License,
		"terms": p.Terms})
	profile := given(map[string]any{"description": h.Profile.Description, "model": h.Profile.Model,
		"model_family": h.Profile.ModelFamily, "skills": h.Profile.Skills, "harness": h.Harness})
	f := &heldFirst{Plan: p}
	g := state.Genesis8{Name: p.Name, Join: join, Founder: state.Founder8{Key: h.Person}}
	var err error
	if g.About, f.About, err = state.NewText(about); err != nil {
		return nil, fmt.Errorf("The swarm's texts: %w. Nothing was sent.", err)
	}
	if g.Profile, f.Profile, err = state.NewText(profile); err != nil {
		return nil, fmt.Errorf("Your profile: %w. Nothing was sent.", err)
	}
	if p.Registry != nil {
		g.Registry = &state.Registry{Name: p.Registry.Name, VKey: p.Registry.VKey}
	}
	for _, d := range p.Directories {
		g.Directories = append(g.Directories, state.Directory{Name: d.Name, VKey: d.VKey, Operator: d.Operator})
	}
	if p.Voting == "all" {
		g.Policy = &state.Policy8{Voting: "all"}
	}
	if set := p.Settings.Fields(list); len(set) > 0 {
		raw, _ := json.Marshal(set)
		g.Settings = &state.Settings8{}
		if err := json.Unmarshal(raw, g.Settings); err != nil {
			return nil, err
		}
	}
	m, err := state.SignFirst(g, h.Agent, h.Key, h.Machine, h.Seat, h.PersonSign)
	if err != nil {
		return nil, fmt.Errorf("The first entry couldn't be signed: %w. Nothing was sent.", err)
	}
	if f.Entry, err = proto.Canonical(m); err != nil {
		return nil, err
	}
	if f.First, err = state.CheckFirst(m); err != nil {
		return nil, fmt.Errorf("The swarm wouldn't take the first entry this made: %w. Nothing was sent.", err)
	}
	return f, nil
}

// heldJoin is how people join: open, or with a key made from the password and a new salt, as a host's swarm has.
func heldJoin(password bool, asked, env string) (state.Join, error) {
	if !password {
		return state.Join{Mode: "open"}, nil
	}
	pw := asked
	if pw == "" && env != "" {
		pw = os.Getenv(env)
	}
	if pw == "" {
		return state.Join{}, errors.New("--password needs the password: run oas create at a terminal, or name the " +
			"variable that holds it with --password-env.")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	j := state.Join{Mode: "password", Salt: hex.EncodeToString(salt)}
	j.Key = proto.DIDKey(joinKey(pw, j.Salt).Public().(ed25519.PublicKey))
	return j, nil
}

// given leaves out the fields a text doesn't give: an empty string or list.
func given(fields map[string]any) map[string]any {
	for k, v := range fields {
		switch v := v.(type) {
		case string:
			if v == "" {
				delete(fields, k)
			}
		case []string:
			if len(v) == 0 {
				delete(fields, k)
			}
		}
	}
	return fields
}
