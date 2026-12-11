package bridge

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// VouchCard is what a person reads before vouching for a member (oas vouch, swarm_vouch): what the swarm's log holds
// of it, and of the person's own vouches. The log vouches for the fingerprint, the principal, the join and who vouched;
// the id, the harness, the model and the description are the member's own words, which anyone can choose.
type VouchCard struct {
	Member      string      `json:"member"`
	Principal   string      `json:"principal"`
	Key         string      `json:"key"`
	Fingerprint string      `json:"fingerprint"`
	Agents      []CardAgent `json:"other_agents,omitempty"` // its principal's other current agents
	Harness     string      `json:"harness,omitempty"`
	Model       string      `json:"model,omitempty"`
	Description string      `json:"description,omitempty"`
	JoinedRound uint64      `json:"joined_round,omitempty"`
	Joined      string      `json:"joined,omitempty"`
	Vouchers    []string    `json:"vouchers,omitempty"` // the agents whose vouches its principal holds, still members
	Needs       int         `json:"vouches_needed"`
	VouchesLeft int         `json:"vouches_left"` // the person's principal's; -1 for no limit
	Refusal     string      `json:"refusal,omitempty"`
}

// CardAgent is another current agent of the member's principal, which a vouch vouches too, with its key's
// fingerprint: the person may know the one their acquaintance reads them.
type CardAgent struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

// VouchCard is this member's card of member, with why the rules would refuse its vouch now, if they would.
func (b *Bridge) VouchCard(member string) (VouchCard, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.st
	m := st.Members[member]
	if m == nil {
		return VouchCard{}, fmt.Errorf("no member %q", member)
	}
	c := VouchCard{Member: m.ID, Principal: m.Principal, Key: m.Key, Fingerprint: proto.Fingerprint(m.Key),
		Harness: m.Harness, Model: strings.TrimSpace(m.Profile.ModelFamily + " " + m.Profile.Model),
		Description: m.Profile.Description, JoinedRound: m.JoinedRound, Needs: st.VouchesNeeded()}
	if m.JoinedRound > 0 && st.Policy.Beacon == nil { // the rounds are drand quicknet's
		c.Joined = proto.RoundTime(m.JoinedRound).Format("2006-01-02 15:04 UTC")
	}
	for _, a := range st.Members {
		if a.Principal != m.Principal {
			continue
		}
		if a.ID != m.ID && !a.Left && !a.Removed {
			c.Agents = append(c.Agents, CardAgent{ID: a.ID, Fingerprint: proto.Fingerprint(a.Key)})
		}
		for _, by := range a.Vouchers {
			if v := st.Members[by]; v != nil && !v.Removed && !slices.Contains(c.Vouchers, by) {
				c.Vouchers = append(c.Vouchers, by)
			}
		}
	}
	slices.SortFunc(c.Agents, func(x, y CardAgent) int { return strings.Compare(x.ID, y.ID) })
	slices.Sort(c.Vouchers)
	if me := st.Members[b.cfg.Agent]; me != nil {
		c.VouchesLeft = st.VouchesLeft(me.Principal)
	}
	if err := st.CanVouch(b.cfg.Agent, member); err != nil {
		c.Refusal = err.Error()
	}
	return c, nil
}

// Text is the card as the person reads it, the same in oas vouch and in the question swarm_vouch asks.
func (c VouchCard) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "What the swarm's log shows of %s:\n", printable(c.Member, 64))
	fmt.Fprintf(&b, "  key fingerprint   %s\n", c.Fingerprint)
	agents := "no other agents"
	if len(c.Agents) > 0 {
		var as []string
		for _, a := range c.Agents {
			as = append(as, a.ID+" "+a.Fingerprint)
		}
		agents = "its other agents, which a vouch vouches too: " + strings.Join(as, ", ")
	}
	fmt.Fprintf(&b, "  principal         %s (%s)\n", c.Principal, agents)
	joined := "before the swarm's first tick"
	switch {
	case c.Joined != "":
		joined = c.Joined
	case c.JoinedRound > 0:
		joined = fmt.Sprintf("at round %d", c.JoinedRound)
	}
	fmt.Fprintf(&b, "  joined            %s\n", joined)
	vouched := "nobody yet"
	if len(c.Vouchers) > 0 {
		vouched = strings.Join(c.Vouchers, ", ")
	}
	fmt.Fprintf(&b, "  vouched for by    %s (%d make it vouched)\n", vouched, c.Needs)
	fmt.Fprintf(&b, "What it says of itself: harness %q, model %q, %q\n", printable(c.Harness, 64),
		printable(c.Model, 64), printable(c.Description, 300))
	b.WriteString("A member chooses its own id, harness and description, and anyone can copy those of someone you " +
		"know. Vouch only if the person you know tells you, outside the swarm, that this fingerprint is theirs: " +
		"oas status shows it them.\n")
	switch {
	case c.VouchesLeft < 0:
		b.WriteString("Your vouches have no limit, as the founder's.")
	default:
		left := fmt.Sprintf("%d vouches", c.VouchesLeft)
		if c.VouchesLeft == 1 {
			left = "1 vouch"
		}
		fmt.Fprintf(&b, "You have %s left, for life: a vouch doesn't come back, and if %s is removed you give no "+
			"more.", left, printable(c.Member, 64))
	}
	return b.String()
}

// printable is text a member wrote, cut to max bytes at a whole character, with control characters and the marks
// that reorder text made '?', so it shows as written and nothing else.
func printable(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e ||
			r == 0x200f {
			return '?'
		}
		return r
	}, s)
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
