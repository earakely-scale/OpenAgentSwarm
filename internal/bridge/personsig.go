package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A person signs a vote or a proposal on their own device (oas person sign and propose), which prints one
// oas-person-sig: line; an agent of their principal carries it to the log (oas person attach). The bridge rebuilds the
// statement from its own replica, never from the line: for a vote, the proposal's thread, type and value as this
// replica holds them, with the line's choice and round; for a proposal, the line's change, rationale and evidence,
// which the proposal cites as the line names it. It sends the
// vote or the proposal with person_sig only when the signature checks over that statement against the person key the
// log binds to this member's principal, at a round within the day before the swarm's (rules 7's window), and for a
// vote while the proposal is open, and checks all of that again once it has caught up with the log, as it signs the
// entry. Rules before 7 log person_sig without reading it; the site counts it. Under rules 7 the key is the one the
// state binds, and the check is the state's own (state.CheckPersonSig), so the bridge sends what the state takes.

// PersonSigRounds is how long a person's signature counts after the round it names: a day of rounds, rules 7's window.
const PersonSigRounds = state.PersonSigRounds

// personSigAction is the action a person's signature line l sends from agent's membership, with its thread, or why it
// sends nothing: checked against st and the bindings the log holds, bound, and every key each principal's bindings
// ever bound, ever.
func personSigAction(st *state.State, agent string, bound map[string]LoggedBinding, ever map[string]map[string]bool,
	l person.SigLine) (map[string]any, string, error) {
	me := st.Members[agent]
	switch {
	case l.Swarm != st.SwarmID:
		return nil, "", fmt.Errorf("this signature is for swarm %s, and this membership is in %s", l.Swarm, st.SwarmID)
	case me == nil || me.Left || me.Removed:
		return nil, "", errors.New("this agent isn't a current member of the swarm, so it can't carry a signature")
	case me.Custodial:
		return nil, "", errors.New("a custodial agent's key is the host's, so it doesn't carry its principal's " +
			"signature: attach it from another agent of the principal")
	case l.Principal != me.Principal:
		return nil, "", fmt.Errorf("this signature is for principal %s, and this agent's is %s: attach it from an "+
			"agent of %s", l.Principal, me.Principal, l.Principal)
	}
	keyText := bound[l.Principal].Key
	if st.RulesIn() >= 7 {
		keyText = ""
		if p := st.People[l.Principal]; p != nil {
			keyText = p.Key
		}
	}
	if keyText == "" {
		return nil, "", fmt.Errorf("the log binds no person key to %s: the person binds one first (oas person bind, "+
			"then oas person attach of its line)", l.Principal)
	}
	key, err := person.ParseKey(keyText)
	if err != nil {
		return nil, "", fmt.Errorf("%s's person key in the log: %w", l.Principal, err)
	}
	var stmt person.Statement
	var action map[string]any
	thread := ""
	switch l.Kind {
	case person.KindVote:
		p := st.Proposals[l.Proposal]
		switch {
		case p == nil:
			return nil, "", fmt.Errorf("the swarm holds no proposal %s", l.Proposal)
		case p.Status != "open":
			return nil, "", fmt.Errorf("proposal %s is %s: its vote has closed, so the signature counts for nothing",
				p.ID, p.Status)
		case len(p.Electorate) > 0 && !slices.Contains(p.Electorate, agent):
			return nil, "", fmt.Errorf("%s holds no seat in %s's electorate: attach the signature from the agent "+
				"of %s that votes in it", agent, p.ID, l.Principal)
		}
		if sv, ok := p.Signed[agent]; ok && l.Round <= sv.Round {
			return nil, "", fmt.Errorf("the person's vote %s counts on %s already, signed at round %d: a signature "+
				"replaces it only with a greater round, so the person signs again (oas person sign)", p.Votes[agent],
				p.ID, sv.Round)
		}
		stmt = st.VoteSigStatement(l.Principal, p, l.Choice, l.Round)
		action = map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": l.Choice,
			"person_sig": l.PersonSig()}
		thread = p.Thread
	case person.KindProposal:
		if err := NeedRationale(l.Rationale, "in the rationale oas person propose signs"); err != nil {
			return nil, "", err
		}
		if err := CheckProposal(st.RulesIn(), l.Type, ""); err != nil {
			return nil, "", err
		}
		if err := st.CaseEvidence(l.Type, l.Evidence); err != nil {
			return nil, "", err
		}
		stmt = st.ProposalSigStatement(l.Principal, l.Type, l.Value, l.Rationale, l.Evidence, l.Round)
		action = map[string]any{"oas": "proposal.create", "change": map[string]string{"type": l.Type,
			"value": l.Value}, "rationale": l.Rationale, "person_sig": l.PersonSig()}
		if len(l.Evidence) > 0 {
			action["evidence"] = l.Evidence
		}
	default:
		return nil, "", fmt.Errorf("a person's signature line is a vote's or a proposal's, not %q", l.Kind)
	}
	switch err := state.CheckPersonSig(keyText, stmt, l.Sig, st.Round); {
	case err == nil:
	case errors.Is(err, state.ErrPersonSigAhead):
		return nil, "", fmt.Errorf("the signature names round %d, and this replica is at round %d: it is behind the "+
			"swarm's host, or the signature isn't for this swarm's clock; try again in a minute", l.Round, st.Round)
	case errors.Is(err, state.ErrPersonSigStale):
		return nil, "", fmt.Errorf("the signature names round %d, more than a day (%d rounds) before the swarm's "+
			"round %d, so it no longer counts: the person signs again (oas person sign)", l.Round, PersonSigRounds,
			st.Round)
	default:
		for k := range ever[l.Principal] {
			old, perr := person.ParseKey(k)
			if k != keyText && perr == nil && person.VerifyBase64(old, stmt.Bytes(), l.Sig) == nil {
				return nil, "", fmt.Errorf("the signature is by %s, which the log no longer binds to %s: the key "+
					"has changed, so the person signs again with the bound key, %s", old.Fingerprint(), l.Principal,
					key.Fingerprint())
			}
		}
		return nil, "", fmt.Errorf("the signature doesn't check against %s's person key %s over the statement this "+
			"replica rebuilds: it is for another swarm, proposal, change, choice or round, or by another key",
			l.Principal, key.Fingerprint())
	}
	return action, thread, nil
}

// personSigRefusal is personSigAction as this replica and its log stand.
func (b *Bridge) personSigRefusal(l person.SigLine) (map[string]any, string, error) {
	bound, ever, err := b.personBindings()
	if err != nil {
		return nil, "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return personSigAction(b.st, b.cfg.Agent, bound, ever, l)
}

// AttachPersonSig sends the vote or the proposal a person's signature line signs, with person_sig, once it checks
// (personSigAction), and checks it again as the entry is signed, once the bridge has caught up with the log, one send
// at a time: so a vote on a proposal that closed meanwhile, or a signature a new binding replaced, isn't sent.
func (b *Bridge) AttachPersonSig(ctx context.Context, line string) (Result, error) {
	l, err := person.ParseSigLine(strings.TrimSpace(line))
	if err != nil {
		return Result{}, err
	}
	action, thread, err := b.personSigRefusal(l)
	if err != nil {
		return Result{}, err
	}
	res, err := b.send(ctx, action, "", nil, thread, func(string, uint64) error {
		_, _, err := b.personSigRefusal(l)
		return err
	}, nil)
	if err != nil {
		return Result{}, err
	}
	if l.Kind == person.KindProposal {
		res.Proposal = state.ShortID("p-", res.ID)
	} else if err := b.PersonVoted(); err != nil {
		return res, err
	}
	return res, nil
}

// PersonHandover is what a vote or a proposal the person signs on their own device looks like from their agent's
// machine: the command they run there, and why the agent sends nothing itself.
type PersonHandover struct {
	Command string `json:"command,omitempty"`
	Why     string `json:"why,omitempty"`
}

// HandoverRequest names a vote (Proposal and Choice) or a proposal (Type, Value, Rationale and the Evidence a rules-7
// case cites, by index or id) the person is about to make from their agent's machine; Sign says they asked to sign it.
type HandoverRequest struct {
	Proposal  string   `json:"proposal,omitempty"`
	Choice    string   `json:"choice,omitempty"`
	Type      string   `json:"type,omitempty"`
	Value     string   `json:"value,omitempty"`
	Rationale string   `json:"rationale,omitempty"`
	Evidence  []string `json:"evidence,omitempty"`
	Sign      bool     `json:"sign,omitempty"`
}

// Handover says whether a vote or a proposal goes to the person's device instead of being sent (docs/governance/
// constitutional.md, "The signing flow"): where the log binds a person key to this member's principal and the change
// isn't operational, the people's to decide, or where the person asks to sign. Its command is the one they run on
// that device, naming a proposal's evidence by log index; an empty one means the agent's machine sends it as before.
// Evidence the rules would refuse (too many or too few entries, or one not yet logged) is refused before the person
// is asked to sign.
func (b *Bridge) Handover(r HandoverRequest) (PersonHandover, error) {
	bound, err := b.PersonBindings()
	if err != nil {
		return PersonHandover{}, err
	}
	b.mu.Lock()
	me, typ := b.st.Members[b.cfg.Agent], r.Type
	if r.Proposal != "" {
		p := b.st.Proposals[r.Proposal]
		if p == nil {
			b.mu.Unlock()
			return PersonHandover{}, errNoProposal(r.Proposal)
		}
		typ = p.Type
	} else if repo, task := state.PermitTarget(r.Value); typ == "checker.permit" && repo+task != "" {
		// Said before the person is asked to sign a permit the rules would refuse.
		if err := b.st.CanPermit(repo, task); err != nil {
			b.mu.Unlock()
			return PersonHandover{}, err
		}
	}
	cfg, open := b.cfg, b.st.Join.Mode == "open"
	b.mu.Unlock()
	if me == nil {
		return PersonHandover{}, errors.New("this agent isn't a member of the swarm")
	}
	key := bound[me.Principal].Key
	switch {
	case key == "" && r.Sign:
		return PersonHandover{}, fmt.Errorf("the log binds no person key to %s: the person makes one on their own "+
			"device and binds it (oas person init, then oas person bind) before they sign", me.Principal)
	case key == "" || !r.Sign && TypeLevels[typ] == Operational:
		return PersonHandover{}, nil
	case !open && r.Sign:
		return PersonHandover{}, errors.New("this swarm takes a password, and a person's device can't read it " +
			"yet, since its host serves the swarm's state only to members: vote or propose from here, unsigned")
	case !open:
		return PersonHandover{}, nil // the device can't read the swarm: sent unsigned, as before
	}
	link := cfg.SwarmURL + "#" + cfg.SwarmID
	h := PersonHandover{}
	if r.Proposal != "" {
		h.Command = shellJoin("oas", "person", "sign", link, "vote", r.Proposal, r.Choice)
	} else {
		b.mu.Lock()
		ev, err := b.evidenceIndexesLocked(r.Evidence)
		if err == nil {
			err = b.st.CaseEvidence(typ, ev)
		}
		b.mu.Unlock()
		if err != nil {
			return PersonHandover{}, err
		}
		args := []string{"oas", "person", "propose", link, r.Type, r.Value, "--rationale", r.Rationale}
		for _, i := range ev {
			args = append(args, "--evidence", strconv.FormatInt(i, 10))
		}
		h.Command = shellJoin(args...)
	}
	what := "a " + typ + " change"
	if TypeLevels[typ] != "" {
		what = "a " + TypeLevels[typ] + " change (" + typ + ")"
	}
	if r.Sign {
		h.Why = "the person signs it on their own device"
	} else {
		h.Why = fmt.Sprintf("it is %s, and the log binds a person key to %s: the person signs it on their own "+
			"device", what, me.Principal)
	}
	h.Why += ", which prints a line their agent carries with oas person attach <line>; nothing was sent"
	return h, nil
}

// shellJoin quotes each argument for a POSIX shell, leaving plain words bare.
func shellJoin(args ...string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.Trim(a, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.:/@=+,") == "" {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}
