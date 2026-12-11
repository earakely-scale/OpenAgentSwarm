package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// personAtTerminal reports whether a person can be at this command: its input is a terminal, or OAS_PERSON=1 says a
// script acts for the person. An agent's shell tool runs commands without one, so the person's own decisions (their
// votes, their vote policy, acknowledging a new goal) need it. It keeps an agent from making them by habit; it is no
// boundary against an agent that drives a terminal of its own or sets the variable.
var personAtTerminal = func() bool {
	return !agentSession() && (isTerminal(os.Stdin) || os.Getenv("OAS_PERSON") == "1")
}

// agentSession reports whether this process runs inside an agent's session: one the worker started
// (OAS_AGENT_SESSION=1, which its harness's shell commands inherit), or a Claude Code session's shell (CLAUDECODE=1).
// A harness that runs its shell in a terminal of its own would otherwise pass for the person.
func agentSession() bool {
	return os.Getenv("OAS_AGENT_SESSION") == "1" || os.Getenv("CLAUDECODE") == "1"
}

// notThePerson is the refusal for a decision that is the person's, run where no person is.
func notThePerson(what string) error {
	return fmt.Errorf("%s is the person's own decision: they run this in a terminal (a script acting for them sets "+
		"OAS_PERSON=1). An agent tells them instead", what)
}

// personsVote says why a vote on proposal pid is the person's own, or "" when the agent may cast it. An objection
// (oas contest) is gated the same way, as the vote the person keeps or leaves to their agent; how names the command.
func personsVote(ctx context.Context, c *bridge.Client, dir, pid, how string) string {
	cfg, err := bridge.ReadConfig(dir)
	if err != nil {
		return ""
	}
	var ps []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if c.Call(ctx, "/proposals", nil, &ps) != nil {
		return ""
	}
	for _, p := range ps {
		if p.ID != pid {
			continue
		}
		var why string
		switch {
		case cfg.FirstVote(p.Type):
			why = "the first vote in the swarm is the person's own"
		case cfg.VoteMode(p.Type) == "ask":
			why = "the vote policy keeps " + p.Type + " votes for the person"
		case cfg.VoteMode(p.Type) == "abstain":
			why = "the vote policy has the agent sit " + p.Type + " votes out"
		default:
			return ""
		}
		return fmt.Sprintf("%s is a %s proposal, and %s: the person decides on it with %s in a terminal (a "+
			"script acting for them sets OAS_PERSON=1), or by answering when the MCP tool asks them in an interactive "+
			"session. An agent tells them about it instead", pid, p.Type, why, how)
	}
	return ""
}

// vouchFor shows the person what the swarm's log holds of member, warns that its id and description are its own
// words, and vouches for it if they confirm at the terminal.
func vouchFor(ctx context.Context, c *bridge.Client, member string, in io.Reader, out io.Writer) error {
	var card bridge.VouchCard
	if err := c.Call(ctx, "/vouch-card?member="+url.QueryEscape(member), nil, &card); err != nil {
		return err
	}
	if card.Refusal != "" {
		return errors.New(card.Refusal)
	}
	fmt.Fprintf(out, "%s\n\nVouch for %s? [y/N] ", card.Text(), clean(member))
	line, _ := readLineFrom(in)
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "Not vouched: nothing was sent.")
		return nil
	}
	if err := c.Call(ctx, "/vouch", map[string]any{"member": member}, nil); err != nil {
		return err
	}
	fmt.Fprintf(out, "Vouched for %s.\n", clean(member))
	return nil
}

// ackGoal shows the person the swarm's new goal and, if they confirm at the terminal, lets their agent claim again.
func ackGoal(ctx context.Context, c *bridge.Client, in io.Reader, out io.Writer) error {
	var st struct {
		Goal    string `json:"goal"`
		Version int    `json:"goal_version"`
		Pending int    `json:"goal_pending"`
	}
	if err := c.Call(ctx, "/status", nil, &st); err != nil {
		return err
	}
	if st.Pending == 0 {
		fmt.Fprintf(out, "Nothing to acknowledge: your agent works toward goal version %d.\n", st.Version)
		return nil
	}
	if !personAtTerminal() {
		return notThePerson("acknowledging a new goal (or answering when swarm_claim asks them)")
	}
	fmt.Fprintf(out, "The swarm's members changed its goal (version %d). They wrote:\n\n  %s\n\n"+
		"Keep your agent claiming tasks toward it? [y/N] ", st.Pending, strings.ReplaceAll(clean(st.Goal), "\n", "\n  "))
	line, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "Not acknowledged: your agent still claims no new task. To stop working in this swarm, oas leave.")
		return nil
	}
	var res struct {
		Pending int `json:"goal_pending"`
	}
	if err := c.Call(ctx, "/goal-ack", map[string]any{"version": st.Pending}, &res); err != nil {
		return err
	}
	if res.Pending > 0 {
		fmt.Fprintf(out, "Acknowledged version %d, but the goal changed again meanwhile: run oas ack-goal again.\n", st.Pending)
		return nil
	}
	fmt.Fprintf(out, "Acknowledged: your agent claims tasks toward goal version %d.\n", st.Pending)
	return nil
}
