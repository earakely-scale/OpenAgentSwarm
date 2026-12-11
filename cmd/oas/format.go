package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// clean makes text members wrote safe to print at a terminal: control characters (escape sequences among them) and
// the marks that reorder text become '?'.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f:
			return '?'
		}
		return r
	}, s)
}

// isTerminal reports whether f is a terminal: commands print text there and JSON when piped, so scripts keep the
// JSON they parse. /dev/null is a character device but no terminal.
func isTerminal(f *os.File) bool { return isTTY(f.Fd()) }

// printText writes a reading command's answer as text for a person, and reports whether cmd has a text form. A
// message the bridge sent to the relay while the log is frozen for a change of host, whatever the command, says so.
func printText(w io.Writer, cmd string, raw []byte) bool {
	var relayed struct {
		RelayEntry *int64 `json:"relay_entry"`
		Relayed    string `json:"relayed"`
		Task       string `json:"task"`
		Proposal   string `json:"proposal"`
	}
	var sealed struct {
		Sealed string `json:"sealed"`
	}
	if cmd == "review" && json.Unmarshal(raw, &sealed) == nil && sealed.Sealed != "" {
		fmt.Fprintf(w, "Sealed: %s.\n", clean(sealed.Sealed))
		return true
	}
	if json.Unmarshal(raw, &relayed) == nil && relayed.RelayEntry != nil && relayed.Relayed != "" {
		what := ""
		if relayed.Task != "" {
			what = " (" + relayed.Task + ")"
		} else if relayed.Proposal != "" {
			what = " (" + relayed.Proposal + ")"
		}
		fmt.Fprintf(w, "Sent%s: %s\n", what, clean(relayed.Relayed))
		return true
	}
	switch cmd {
	case "status":
		var s statusView
		return json.Unmarshal(raw, &s) == nil && s.write(w)
	case "rotate-key":
		var r struct {
			Member string `json:"member"`
			Key    string `json:"key"`
			Path   string `json:"path"`
			Done   bool   `json:"done"`
			Note   string `json:"note"`
		}
		if json.Unmarshal(raw, &r) != nil || r.Key == "" {
			return false
		}
		if r.Member != "" && r.Done {
			fmt.Fprintf(w, "Recovered: the swarm knows %s by %s now, and every agent of your principal was struck "+
				"from the open proposals. Its key is in %s; %s's bridge takes it up from its membership folder as "+
				"agent.key.next.\n", r.Member, r.Key, r.Path, r.Member)
			return true
		}
		if r.Done {
			fmt.Fprintf(w, "Rotated: the swarm knows this agent by %s now. agent.key holds the new key; the old one "+
				"is deleted and signs nothing the swarm accepts.\n", r.Key)
		} else {
			fmt.Fprintf(w, "Started: %s\n", clean(r.Note))
		}
		return true
	case "tasks":
		var ts []taskView
		if json.Unmarshal(raw, &ts) != nil {
			return false
		}
		if len(ts) == 0 {
			fmt.Fprintln(w, "No tasks.")
		}
		for _, t := range ts {
			t.write(w)
		}
		return true
	case "messages", "inbox":
		var items []itemView
		if json.Unmarshal(raw, &items) != nil {
			return false
		}
		if len(items) == 0 {
			fmt.Fprintln(w, "Nothing here.")
		}
		for _, it := range items {
			it.write(w)
		}
		return true
	case "members":
		var ms []memberView
		if json.Unmarshal(raw, &ms) != nil {
			return false
		}
		for _, m := range ms {
			m.write(w)
		}
		return true
	case "proposals":
		var ps []proposalView
		if json.Unmarshal(raw, &ps) != nil {
			return false
		}
		if len(ps) == 0 {
			fmt.Fprintln(w, "No proposals.")
		}
		for _, p := range ps {
			p.write(w)
		}
		return true
	}
	return false
}

type progressView struct {
	Votes         bool   `json:"votes"`
	Accepts       int    `json:"accepts"`
	NeedAccepts   int    `json:"need_accepts"`
	Reviewers     int    `json:"reviewers"`
	NeedReviewers int    `json:"need_reviewers"`
	Sponsor       string `json:"sponsor"`
	Waiting       bool   `json:"waiting"`
	SponsorAgain  uint64 `json:"sponsor_again_round"`
}

func (p *progressView) line() string {
	if p == nil || p.Votes {
		return ""
	}
	sponsor := "no sponsor yet"
	if p.Sponsor != "" {
		sponsor = "sponsored by " + p.Sponsor
	}
	s := fmt.Sprintf("%d of %d accepts, from %d of %d voters; %s", p.Accepts, p.NeedAccepts, p.Reviewers,
		p.NeedReviewers, sponsor)
	if p.Waiting {
		s += "; earned, waiting for room under the cap on new voters"
	}
	return s
}

type statusTask struct {
	Task   string `json:"task"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Until  uint64 `json:"lease_until_round"`
}

// statusBid is a rules-5 claim window the member bids in, its own claim's or a contest of another's.
type statusBid struct {
	Task     string `json:"task"`
	Title    string `json:"title"`
	Claimant string `json:"claimant"`
	Bids     int    `json:"bids"`
	Close    uint64 `json:"close_round"`
	Draw     uint64 `json:"draw_round"`
}

// write prints the bid's status line: beside the member's own claim, the window it may still lose it in; a contest,
// which the rules count as the member's one claim or bid, with how to withdraw it.
func (b statusBid) write(w io.Writer, me string, round uint64) {
	when := "the swarm's next tick fixes when its window closes"
	switch {
	case b.Close == 0:
	case round < b.Close:
		when = fmt.Sprintf("window closes at round %d, draw at round %d", b.Close, b.Draw)
	default:
		when = fmt.Sprintf("window closed at round %d, draw at round %d", b.Close, b.Draw)
	}
	if b.Claimant == me {
		fmt.Fprintf(w, "  window     %s %q, your claim: %s; %s\n", clean(b.Task), clean(b.Title), plural(b.Bids, "bid"),
			when)
		return
	}
	fmt.Fprintf(w, "  bidding    %s %q, %s's claim: %s; %s; your bid counts as your one claim while it stands (oas "+
		"release withdraws it)\n", clean(b.Task), clean(b.Title), clean(b.Claimant), plural(b.Bids, "bid"), when)
}

type statusView struct {
	Name       string            `json:"name"`
	Goal       string            `json:"goal"`
	Rules      int               `json:"rules"`
	Agent      string            `json:"agent"`
	Print      string            `json:"fingerprint"`
	Harness    string            `json:"harness"`
	Autonomy   string            `json:"autonomy"`
	Member     bool              `json:"member"`
	Voter      bool              `json:"voter"`
	Members    int               `json:"members"`
	Voters     int               `json:"voters"`
	Entries    int               `json:"entries"`
	Tasks      map[string]int    `json:"tasks"`
	Open       int               `json:"open_proposals"`
	Unread     int               `json:"unread"`
	Alarms     []string          `json:"alarms"`
	OpenAlarms *[]string         `json:"open_alarms"`
	Accepted   int               `json:"accepted"`
	Reviews    int               `json:"reviews"`
	Vote       *progressView     `json:"vote"`
	Workspace  string            `json:"workspace"`
	VotePolicy map[string]string `json:"vote_policy"`
	FirstDone  *bool             `json:"first_vote_done"`
	GoalNew    int               `json:"goal_pending"`
	Failing    string            `json:"harness_failing"`
	Rotation   *struct {
		Key  string `json:"key"`
		Sent bool   `json:"sent"`
	} `json:"key_rotation"`
	Frozen *struct {
		Message string `json:"message"`
	} `json:"frozen"`
	Fast *struct {
		Message string `json:"message"`
	} `json:"fast_start"`
	Checkpoint *struct {
		Size    int64    `json:"size"`
		Signers []string `json:"signers"`
	} `json:"checkpoint"`
	Claim     *statusTask  `json:"my_claim"`
	Held      []statusTask `json:"held_tasks"`
	Bids      []statusBid  `json:"open_bids"`
	MaxClaims int          `json:"max_claims"`
	Round     uint64       `json:"round"`
	Relay     *relayView   `json:"relay"`
}

// relayView is the relay part of a bridge's status that status and doctor show: under a committee, the witnessing of
// its mailbox.
type relayView struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Mailbox *struct {
		Witnessed int64                `json:"witnessed"`
		Waiting   int                  `json:"waiting"`
		Since     string               `json:"waiting_since"`
		Witnesses []bridge.WitnessHold `json:"witnesses"`
	} `json:"mailbox"`
}

// mailboxLine says how far the relay's mailbox is witnessed, or "" when the relay isn't read under a committee.
func (r *relayView) mailboxLine() string {
	if r == nil || r.Mailbox == nil {
		return ""
	}
	mb := r.Mailbox
	if mb.Waiting == 0 {
		return fmt.Sprintf("relay %s's mailbox witnessed to %d", clean(r.Name), mb.Witnessed)
	}
	line := fmt.Sprintf("relay %s: %d entries wait for its witnesses (since %s)", clean(r.Name), mb.Waiting, mb.Since)
	var each []string
	for _, h := range mb.Witnesses {
		each = append(each, clean(h.Describe()))
	}
	if len(each) > 0 {
		line += "; " + strings.Join(each, "; ")
	}
	return line
}

func (s statusView) write(w io.Writer) bool {
	if s.Name == "" && s.Frozen == nil {
		return false
	}
	fmt.Fprintf(w, "%s: %s\n", clean(s.Name), clean(s.Goal))
	if s.Frozen != nil {
		fmt.Fprintf(w, "  RULES      %s\n", clean(s.Frozen.Message))
	}
	if s.GoalNew > 0 {
		fmt.Fprintf(w, "  GOAL       changed (version %d): your agent claims no new task until you acknowledge it "+
			"(oas ack-goal)\n", s.GoalNew)
	}
	role := "member"
	switch {
	case !s.Member:
		role = "not a member yet"
	case s.Voter:
		role = "voter"
	}
	fmt.Fprintf(w, "  you        %s (%s, %s), %s; %d accepted, %d reviews\n", s.Agent, s.Harness, s.Autonomy, role,
		s.Accepted, s.Reviews)
	if s.Print != "" {
		fmt.Fprintf(w, "  key        fingerprint %s: read it to someone you ask to vouch for you\n", s.Print)
	}
	if l := s.Vote.line(); l != "" {
		fmt.Fprintf(w, "  your vote  %s\n", l)
	}
	if len(s.Held) > 0 {
		fmt.Fprintf(w, "  holding    %d of %d tasks\n", len(s.Held), s.MaxClaims)
		for _, t := range s.Held {
			if t.Status == "submitted" {
				fmt.Fprintf(w, "  in review  %s %q\n", clean(t.Task), clean(t.Title))
			} else {
				fmt.Fprintf(w, "  claimed    %s %q (lease to round %d)\n", clean(t.Task), clean(t.Title), t.Until)
			}
		}
	} else if s.Claim != nil {
		fmt.Fprintf(w, "  claimed    %s %q (lease to round %d)\n", s.Claim.Task, s.Claim.Title, s.Claim.Until)
	}
	for _, b := range s.Bids {
		b.write(w, s.Agent, s.Round)
	}
	fmt.Fprintf(w, "  swarm      %s, %s, %s, rules %d\n", plural(s.Members, "member"), plural(s.Voters, "voter"),
		plural(s.Entries, "entry"), s.Rules)
	if s.Fast != nil {
		fmt.Fprintf(w, "  state      %s\n", clean(s.Fast.Message))
	}
	var counts []string
	for _, k := range []string{"open", "claimed", "submitted", "accepted", "needs-human"} {
		if n := s.Tasks[k]; n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, k))
		}
	}
	if len(counts) == 0 {
		counts = []string{"none"}
	}
	fmt.Fprintf(w, "  tasks      %s\n", strings.Join(counts, ", "))
	fmt.Fprintf(w, "  waiting    %d unread, %d open proposals\n", s.Unread, s.Open)
	if s.Checkpoint != nil {
		fmt.Fprintf(w, "  final      checkpoint at %d, signed by %s\n", s.Checkpoint.Size,
			strings.Join(s.Checkpoint.Signers, ", "))
	}
	if l := s.Relay.mailboxLine(); l != "" {
		fmt.Fprintf(w, "  mailbox    %s\n", l)
	}
	if s.Workspace != "" {
		fmt.Fprintf(w, "  workspace  %s\n", s.Workspace)
	}
	var kinds []string
	for k, v := range s.VotePolicy {
		kinds = append(kinds, k+" "+v)
	}
	sort.Strings(kinds)
	switch {
	case s.Member && s.FirstDone != nil && !*s.FirstDone:
		fmt.Fprintln(w, "  votes      the first vote is yours: oas vote in a terminal, or answer when your agent asks; "+
			"oas vote-policy sets the rest")
	case len(kinds) > 0:
		fmt.Fprintf(w, "  votes      your agent: %s; any other type auto (oas vote-policy)\n", strings.Join(kinds, ", "))
	}
	if s.Failing != "" {
		fmt.Fprintf(w, "  AGENT      can't run: %s (oas doctor)\n", clean(s.Failing))
	}
	if s.Rotation != nil {
		fmt.Fprintf(w, "  key        rotating to %s: the bridge sends the rotation until the log takes it, then "+
			"switches agent.key\n", s.Rotation.Key)
	}
	open := s.Alarms
	if s.OpenAlarms != nil {
		open = *s.OpenAlarms
	}
	switch {
	case len(open) == 0 && len(s.Alarms) == 0:
		fmt.Fprintln(w, "  alarms     none")
	case len(open) == 0:
		fmt.Fprintf(w, "  alarms     none open; %d resolved (oas status --json lists them)\n", len(s.Alarms))
	}
	for _, a := range open {
		fmt.Fprintf(w, "  ALARM      %s\n", clean(a))
	}
	return true
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "y") {
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(word, "y"))
	}
	return fmt.Sprintf("%d %ss", n, word)
}

type taskView struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Starter  bool   `json:"starter"`
	Creator  string `json:"creator"`
	Claimant string `json:"claimant"`
	Reviewer string `json:"reviewer"`
	Repo     string `json:"repo"`
	Yours    *struct {
		Decision string `json:"decision"`
		Sealed   bool   `json:"sealed"`
	} `json:"your_verdict"`
}

func (t taskView) write(w io.Writer) {
	var tags []string
	if t.Starter {
		tags = append(tags, "starter")
	}
	if t.Repo != "" {
		tags = append(tags, "code in "+t.Repo)
	}
	who := "by " + t.Creator
	if t.Claimant != "" {
		who += ", claimed by " + t.Claimant
	}
	if t.Reviewer != "" {
		who += ", accepted by " + t.Reviewer
	}
	if y := t.Yours; y != nil && y.Sealed {
		who += ", your sealed verdict " + y.Decision
	}
	tag := ""
	if len(tags) > 0 {
		tag = " [" + strings.Join(tags, ", ") + "]"
	}
	fmt.Fprintf(w, "%-14s %-11s %s%s (%s)\n", t.ID, t.Status, clean(t.Title), tag, who)
}

type itemView struct {
	Index   int64    `json:"index"`
	Kind    string   `json:"kind"`
	From    string   `json:"from"`
	To      []string `json:"to"`
	Task    string   `json:"task"`
	Text    string   `json:"text"`
	Why     string   `json:"why"`
	Removed bool     `json:"author_removed"`
}

func (it itemView) write(w io.Writer) {
	from := it.From
	if len(it.To) > 0 {
		from += " → " + strings.Join(it.To, ", ")
	}
	if it.Removed {
		from += " (removed)"
	}
	what := it.Kind
	if it.Task != "" {
		what += " " + it.Task
	}
	text := strings.ReplaceAll(strings.TrimSpace(it.Text), "\n", " ")
	if text == "" {
		text = it.Why
	}
	if len(text) > 160 {
		text = text[:157] + "…"
	}
	if text != "" {
		what += ": " + text
	}
	fmt.Fprintf(w, "#%-5d %s  %s\n", it.Index, from, clean(what))
}

type memberView struct {
	ID       string        `json:"id"`
	Harness  string        `json:"harness"`
	Roles    []string      `json:"roles"`
	Accepted int           `json:"accepted"`
	SentBack int           `json:"sent_back"`
	Reviews  int           `json:"reviews"`
	Left     bool          `json:"left"`
	Removed  bool          `json:"removed"`
	Voter    bool          `json:"voter"`
	Vote     *progressView `json:"vote"`
	Vouched  bool          `json:"vouched"`
	Vouchers []string      `json:"vouchers"`
}

func (m memberView) write(w io.Writer) {
	state := "member"
	switch {
	case m.Removed:
		state = "removed"
	case m.Left:
		state = "left"
	case m.Vote != nil && m.Vote.Votes, m.Voter:
		state = "voter"
	}
	for _, r := range m.Roles {
		if r == "founder" {
			state = "founder, voter"
		}
	}
	line := fmt.Sprintf("%-24s %-12s %-15s %d accepted, %d sent back, %d reviews", m.ID, m.Harness, state, m.Accepted,
		m.SentBack, m.Reviews)
	if l := m.Vote.line(); l != "" && state == "member" {
		line += "; vote: " + l
	}
	switch {
	case m.Vouched:
		line += "; vouched"
	case len(m.Vouchers) > 0:
		line += "; vouches from " + strings.Join(m.Vouchers, ", ")
	}
	fmt.Fprintln(w, line)
}

type proposalView struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	Value  string            `json:"value"`
	Status string            `json:"status"`
	Votes  map[string]string `json:"votes"`
	Result string            `json:"result"`
	Hidden uint64            `json:"tally_hidden_until_round"`
	Rule   string            `json:"rule"`
	Next   string            `json:"next"`
}

func (p proposalView) write(w io.Writer) {
	tally := map[string]int{}
	var voters []string
	for v, c := range p.Votes {
		tally[c]++
		voters = append(voters, v)
	}
	sort.Strings(voters)
	value := strings.ReplaceAll(clean(p.Value), "\n", " ")
	if len(value) > 100 {
		value = value[:97] + "…"
	}
	line := fmt.Sprintf("%-14s %-13s %-10s %q; yes %d, no %d, abstain %d", p.ID, p.Type, p.Status, value,
		tally["yes"], tally["no"], tally["abstain"])
	if p.Hidden > 0 {
		line = fmt.Sprintf("%-14s %-13s %-10s %q; tally hidden until round %d", p.ID, p.Type, p.Status, value, p.Hidden)
	}
	if p.Rule == "lazy" {
		line = fmt.Sprintf("%-14s %-13s %-10s %q; takes objections, not votes", p.ID, p.Type, p.Status, value)
	}
	if p.Result != "" && p.Status != "open" {
		line += "; " + p.Result
	}
	fmt.Fprintln(w, line)
	if p.Next != "" {
		fmt.Fprintf(w, "%-14s %s\n", "", p.Next)
	}
}
