package state

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Rules 7's panels and refiling cap (docs/governance/rules7.md, "Panels"): under panel and panel+jurors a case's
// panel seats are drawn with drand's randomness from the electorate seats it would otherwise have, and a seat whose
// member doesn't vote within policy.review's window_rounds is drawn again, so a panel is filled by members who answer;
// and filings counts, by type and subject, the cases refiled within refile.rounds of a dismissal, which open only while
// refile.max allows, for each filing principal where a bench decides (cases7.go), and only citing an entry logged after
// it.

// CasePanel is a case's panel: the candidates its seats are drawn from, fixed as it opens, sorted, and dropped once it
// closes; its seats; the round of its first draw and the window after which a seat whose member hasn't voted is drawn
// again, both fixed by the first tick after it opens that makes no draw; each seat's member, in seat order, "" for a
// seat no candidate was left for; and the members passed over, in the order they were. It is replaced, never changed in
// place, as the undo log keeps a proposal's fields by value.
type CasePanel struct {
	Candidates []string `json:"candidates,omitempty"`
	Seats      int      `json:"seats"`
	Round      uint64   `json:"round,omitempty"`
	Window     uint64   `json:"window_rounds,omitempty"`
	Drawn      []string `json:"drawn,omitempty"`
	Passed     []string `json:"passed,omitempty"`
	// Until is, where the members hold the log, when the members last drawn have had their time. Each draw's round is set
	// only once it is needed there, and Round is the last one set.
	Until uint64 `json:"until_round,omitempty"`
}

// Filing is filings/<type>/<subject>: the round of the last dismissal of a case of that type about that subject and
// the entry that closed it, the refilings counted since a dismissal within refile.rounds of the one before it, and the
// same of each principal that filed one of them. It is replaced, never changed in place.
type Filing struct {
	Count       int                    `json:"count"`
	SinceRound  uint64                 `json:"since_round"`
	ClosedEntry int64                  `json:"closed_entry"`
	Filers      map[string]FilerFiling `json:"filers,omitempty"`
}

// seatPanel draws case p's panel seats from seats, its electorate seats (seatCase), less the dormant: as rules 4 and 5
// draw reviewers, a panel is drawn from members who answer. A panel drawn from fewer candidates than the governance's
// panel seats all of them. A case those seats, with the bench's beside them under panel+jurors, couldn't pass even all
// saying yes doesn't open. Its seats are drawn at ticks (drawPanels); until then the case has only its bench's.
func (s *State) seatPanel(p *Proposal, g Governance, seats, dormant []string) error {
	cands := slices.DeleteFunc(seats, func(a string) bool { return slices.Contains(dormant, a) })
	n := min(g.Panel, len(cands))
	total := n + len(p.Electorate)
	least := total
	if p.Adjudicator == adjPanelJurors {
		least = max(total, minBench)
	}
	if !passes4(p.Rule, total, 0, least) {
		if p.Adjudicator == adjPanel {
			return fmt.Errorf("a %s case of %s would have no candidate to draw its panel from once its parties, the "+
				"jurors' principals, its ties and the dormant are left out, so it doesn't open", p.Type, p.Value)
		}
		return fmt.Errorf("a %s case of %s would sit on %d of the bench's %d jurors and a panel of %d once its "+
			"parties and ties are left out, too few to pass it even all saying yes, so it doesn't open (a member's "+
			"filing leaves out only the member)", p.Type, p.Value, len(p.Electorate), len(s.Jurors), n)
	}
	if n > 0 {
		p.Panel = &CasePanel{Candidates: cands, Seats: n}
	}
	p.PersonSeats = s.personSeats(p.Electorate)
	return nil
}

// schedulePanels fixes the first draw round and the window of every open case's panel waiting for them, from the
// round a rules-7 tick that made no draw just moved to: policy.review's delay_rounds on, and its window_rounds. As a
// review draw's, they wait for a tick, since the swarm's round is only as recent as its last one.
func (s *State) schedulePanels() {
	if s.RulesIn() < 7 {
		return
	}
	delay, window, _ := s.reviewPolicy()
	for _, p := range s.Proposals { // each case's schedule depends only on itself and the round
		if p.Status != "open" || p.Panel == nil || p.Panel.Round != 0 {
			continue
		}
		s.touchProposal(p)
		c := *p.Panel
		c.Round, c.Window = satAdd(s.Round, delay), window
		p.Panel = &c
		s.panels = append(s.panels, p.ID)
	}
	slices.Sort(s.panels)
}

// panelWaits are the seats of case p's panel c, from 1, waiting for a member: every seat before its first draw, then
// each whose member was struck, or hasn't voted, or that no candidate was left for.
func panelWaits(p *Proposal, c *CasePanel) []int {
	var out []int
	for k := 1; k <= c.Seats; k++ {
		if c.Drawn == nil {
			out = append(out, k)
			continue
		}
		if m := c.Drawn[k-1]; m == "" || !slices.Contains(p.Electorate, m) || p.Votes[m] == "" {
			out = append(out, k)
		}
	}
	return out
}

// panelCandidates are the candidates of a case's panel c that may still be drawn, sorted: not drawn now, never passed
// over, still current members, and of no juror's or held principal.
func (s *State) panelCandidates(c *CasePanel) []string {
	var out []string
	for _, a := range c.Candidates {
		m := s.Members[a]
		switch {
		case slices.Contains(c.Drawn, a) || slices.Contains(c.Passed, a), m.Left || m.Removed:
		case s.juror(m.Principal) || s.held(m.Principal):
		default:
			out = append(out, a)
		}
	}
	return out
}

// panelDue is the round of case p's next panel draw, if one is due: the first round of its grid, its first draw round
// and every window after, past the round after and before max_round, while the case is open, a seat waits for a member
// and a candidate is left to fill it.
func (s *State) panelDue(p *Proposal, after uint64) (uint64, bool) {
	c := p.Panel
	if p.Status != "open" || c == nil || c.Round == 0 {
		return 0, false
	}
	if s.byMembers() {
		return c.Round, c.Until == 0
	}
	r := c.Round
	if after >= r {
		r = satAdd(after-(after-r)%c.Window, c.Window)
	}
	if r >= p.MaxRound || len(panelWaits(p, c)) == 0 || len(s.panelCandidates(c)) == 0 {
		return 0, false
	}
	return r, true
}

// NextPanelDraw is the earliest round at which a seat of an open case's panel is still to be drawn, and the case (the
// least id of those due then); 0 and "" when none is. Under rules 7 no tick may pass it.
func (s *State) NextPanelDraw() (round uint64, pid string) {
	if s.RulesIn() < 7 {
		return 0, ""
	}
	for _, p := range s.Proposals {
		if r, ok := s.panelDue(p, s.Round); ok && (pid == "" || r < round || (r == round && p.ID < pid)) {
			round, pid = r, p.ID
		}
	}
	return round, pid
}

// checkPanelTick refuses a rules-7 tick to round that passes a round at which a panel seat is still to be drawn, and
// one at such a round whose signature gives no randomness.
func (s *State) checkPanelTick(round uint64, sig string) error {
	next, pid := s.NextPanelDraw()
	if pid == "" || round < next {
		return nil
	}
	if round > next {
		return fmt.Errorf("tick round %d passes round %d, at which a seat of case %s's panel is drawn: the host ticks "+
			"at round %d first", round, next, pid, next)
	}
	if _, err := TickRandomness(sig); err != nil {
		return fmt.Errorf("the tick at round %d draws a panel seat: %w", round, err)
	}
	return nil
}

// drawPanels makes every panel draw due at the round a rules-7 tick just moved to from prev, from the tick's
// randomness, and says whether it made any.
func (s *State) drawPanels(prev uint64, sig string) bool {
	if s.RulesIn() < 7 {
		return false
	}
	var due []*Proposal
	for _, p := range s.Proposals {
		if r, ok := s.panelDue(p, prev); ok && r <= s.Round {
			due = append(due, p)
		}
	}
	// Each case's draw depends only on itself, so the order doesn't matter; checkPanelTick checked the signature.
	sort.Slice(due, func(i, j int) bool { return due[i].ID < due[j].ID })
	rnd, _ := TickRandomness(sig)
	for _, p := range due {
		s.drawPanel(p, rnd)
	}
	return len(due) > 0
}

// drawPanel draws each seat of case p's panel that waits for a member, in seat order, while a candidate is left: a
// seat's member that hadn't voted, or was struck, is passed over and unseated, and never drawn again for the case. A
// seat no candidate is left for keeps its member.
func (s *State) drawPanel(p *Proposal, rnd [32]byte) {
	s.touchProposal(p)
	c := *p.Panel
	waits, key := panelWaits(p, &c), s.filingKey(p.Type, p.Value)
	if c.Drawn == nil {
		c.Drawn = make([]string, c.Seats)
	} else {
		c.Drawn = slices.Clone(c.Drawn)
	}
	c.Passed = slices.Clone(c.Passed)
	for _, k := range waits {
		left := s.panelCandidates(&c)
		if len(left) == 0 {
			break
		}
		if old := c.Drawn[k-1]; old != "" {
			c.Passed = append(c.Passed, old)
			unseat(p, old)
		}
		who := DrawPanelSeat(rnd, key, p.OpenedEntry, k, left)
		c.Drawn[k-1] = who
		p.Electorate = insertSorted(slices.Clone(p.Electorate), who)
		if s.personSeats([]string{who}) != nil {
			p.PersonSeats = insertSorted(slices.Clone(p.PersonSeats), who)
		}
	}
	p.Panel = &c
}

// DrawPanelSeat is seat k (from 1) of a case's panel from a round's randomness: of the candidates left, sorted, the one
// at the SHA-256 of
//
//	"oas-case-draw-7\n" + hex(randomness) + "\n" + key + "\n" + decimal(entry) + "\n" + decimal(k)
//
// read as a big-endian integer modulo their number, each weighing the same. key is the case's type and subject
// (filingKey) and entry the one that opened it, not its id, which its filer could sign again until it liked the draw.
// It is "" when none is left.
func DrawPanelSeat(randomness [32]byte, key string, entry int64, k int, left []string) string {
	if len(left) == 0 {
		return ""
	}
	h := sha256.Sum256([]byte("oas-case-draw-7\n" + hex.EncodeToString(randomness[:]) + "\n" + key + "\n" +
		strconv.FormatInt(entry, 10) + "\n" + strconv.Itoa(k)))
	return left[modBytes(h[:], uint64(len(left)))]
}

// emptySeats are case p's panel seats without a member: every seat before its first draw, then each whose member was
// struck or that no candidate was left for. Each still counts in N.
func (p *Proposal) emptySeats() int {
	c := p.Panel
	if c == nil {
		return 0
	}
	if c.Drawn == nil {
		return c.Seats
	}
	n := 0
	for _, m := range c.Drawn {
		if m == "" || !slices.Contains(p.Electorate, m) {
			n++
		}
	}
	return n
}

// onPanel says whether agent holds one of case p's panel seats.
func (p *Proposal) onPanel(agent string) bool {
	return p.Panel != nil && slices.Contains(p.Panel.Drawn, agent)
}

// endPanel drops a closed case's panel candidates, keeping whom it drew and passed over. Call after touchProposal.
func endPanel(p *Proposal) {
	if p.Panel != nil && p.Panel.Candidates != nil {
		c := *p.Panel
		c.Candidates = nil
		p.Panel = &c
	}
}

// whyNotPanel says why mem has no seat on case p because of its panel, or is nil: it was passed over, or it is a
// candidate the panel hasn't drawn, before its first draw or after.
func (s *State) whyNotPanel(p *Proposal, mem *Member) error {
	c := p.Panel
	switch {
	case c == nil:
		return nil
	case slices.Contains(c.Passed, mem.ID):
		return fmt.Errorf("%s was drawn for case %s's panel and didn't vote within %d rounds of its draw, so its seat "+
			"was drawn again: its late vote isn't taken (a panel is filled by members who answer)", mem.ID, p.ID,
			c.Window)
	case !slices.Contains(c.Candidates, mem.ID):
		return nil
	}
	var b strings.Builder
	switch {
	case c.Round == 0:
		fmt.Fprintf(&b, "case %s's panel of %d is drawn from its %d candidates at rounds the swarm's next tick fixes, "+
			"and until then no panel member votes", p.ID, c.Seats, len(c.Candidates))
	case c.Drawn == nil:
		fmt.Fprintf(&b, "case %s's panel of %d is drawn at drand round %d (the swarm is at round %d) from its %d "+
			"candidates, and until then no panel member votes", p.ID, c.Seats, c.Round, s.Round, len(c.Candidates))
	default:
		fmt.Fprintf(&b, "case %s's panel of %d is drawn from its %d candidates, and %s wasn't drawn", p.ID, c.Seats,
			len(c.Candidates), mem.ID)
		if next, ok := s.panelDue(p, s.Round); ok {
			fmt.Fprintf(&b, "; a seat whose member hasn't voted is drawn again at round %d", next)
		}
	}
	b.WriteString(" (rules 7 draws a panel so that no one picks who decides a case)")
	return errors.New(b.String())
}

// filingKey is the filings key of a case of typ about value: its type and its subject, a removal's member's principal,
// a retraction's task or a reset's repository and first dropped step, as its value names them.
func (s *State) filingKey(typ, value string) string {
	if typ == "member.remove" {
		return typ + "/" + s.Members[value].Principal
	}
	return typ + "/" + value
}

// refiling is the filings record a case of typ about value filed by the principals filers would be a refiling against,
// or nil: one whose dismissal was within refile.rounds, under a governance with a refile. It refuses the case while the
// cap is reached for them (refileCapped).
func (s *State) refiling(typ, value string, filers []string) (string, *Filing, error) {
	if s.governance().Refile == nil {
		return "", nil, nil
	}
	key := s.filingKey(typ, value)
	f, err := s.refileWindow(typ, key, filers)
	if f == nil || err != nil {
		return "", nil, err
	}
	return key, f, nil
}

// refileWindow is filings/<key> while a case of typ about its subject would be a refiling against it, or nil, and the
// refiling cap's refusal of one by the principals filers.
func (s *State) refileWindow(typ, key string, filers []string) (*Filing, error) {
	r := s.governance().Refile
	f := s.Filings[key]
	if r == nil || f == nil || s.Round >= satAdd(f.SinceRound, r.Rounds) {
		return nil, nil
	}
	return f, s.refileCapped(typ, key, f, r, filers)
}

// checkRefile checks a case of typ about value filed by the principals filers, citing the entries cites, against the
// refiling cap: a refiling opens only while refile.max allows and only citing an entry logged after the dismissal. It
// returns the filings key to count the refiling on once the case opens (countRefile), "" for none.
func (s *State) checkRefile(typ, value string, filers []string, cites []int64) (string, error) {
	key, f, err := s.refiling(typ, value, filers)
	if err != nil || f == nil {
		return "", err
	}
	if !slices.ContainsFunc(cites, func(e int64) bool { return e > f.ClosedEntry }) {
		return "", fmt.Errorf("a %s case about %s was dismissed at entry %d, round %d: a refiling within %d rounds "+
			"cites an entry logged after it", typ, strings.TrimPrefix(key, typ+"/"), f.ClosedEntry, f.SinceRound,
			s.governance().Refile.Rounds)
	}
	return key, nil
}

// countRefile counts a refiling by the principals filers that opened against filings/<key>.
func (s *State) countRefile(key string, filers []string) {
	if key == "" {
		return
	}
	f := *s.Filings[key]
	f.Count++
	f.Filers = s.refiledBy(f.Filers, filers, s.governance().Refile)
	s.setFiling(key, &f)
}

// dismissed records case p's dismissal at entry at: its round and entry, and the refilings counted so far when the
// dismissal before it was within refile.rounds, else none; and so for each principal that filed it.
func (s *State) dismissed(p *Proposal, at int64) {
	key := s.filingKey(p.Type, p.Value)
	f := &Filing{SinceRound: s.Round, ClosedEntry: at}
	if old, r := s.Filings[key], s.governance().Refile; old != nil && r != nil &&
		s.Round < satAdd(old.SinceRound, r.Rounds) {
		f.Count = old.Count
	}
	var filers map[string]FilerFiling
	if old := s.Filings[key]; old != nil {
		filers = old.Filers
	}
	f.Filers = s.dismissedFor(filers, s.caseFilers(p))
	s.setFiling(key, f)
}

// setFiling sets filings/<key>. The map and its records are replaced, never changed in place, so the undo log keeps
// the old ones.
func (s *State) setFiling(key string, f *Filing) {
	fs := maps.Clone(s.Filings)
	if fs == nil {
		fs = map[string]*Filing{}
	}
	fs[key] = f
	s.Filings = fs
}

// cites are the entries a challenge's case cites: the challenge's and each confirmation's.
func (c *Challenge) cites() []int64 {
	out := slices.Clone(c.Evidence)
	for _, f := range c.Confirmations {
		out = append(out, f.Evidence...)
	}
	return out
}
