package state

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The words of a log that members hold are kept beside it (form8.go), and so are its files. People with a seat can have
// one of either held for three days, and a vote can withdraw it: software that keeps the rules then stops serving it, or
// deletes it. The entry that named it stays as it is.

const (
	contentHold     = "content.hold"
	contentWithdraw = "content.withdraw"
	membersRemove   = "members.remove"

	holdRounds  = 3 * DayRounds
	maxAsked    = 8 // the most holds that one person asks for at a time
	maxRemovals = 256
)

// memberWindows are the windows of the changes that only a log held by its members takes. A withdrawal can't be undone, so
// it applies only once the time to object is over.
var memberWindows = map[string]Window{contentWithdraw: {DayRounds, DayRounds}}

// ItemRef names all the text of one entry, or a file.
type ItemRef struct {
	Entry *int64 `json:"entry,omitempty"`
	File  string `json:"file,omitempty"`
}

func (r ItemRef) key() string {
	if r.Entry != nil {
		return entryItem(*r.Entry)
	}
	return fileItem(r.File)
}

func entryItem(n int64) string      { return "entry/" + strconv.FormatInt(n, 10) }
func fileItem(digest string) string { return "file/" + digest }
func (r ItemRef) entries() (n []int64) {
	if r.Entry != nil {
		n = []int64{*r.Entry}
	}
	return n
}

// Item is a text or a file that someone asked to have held, or that a vote withdrew. Its records are replaced, never
// changed in place.
type Item struct {
	Asked     []ItemAsk `json:"asked,omitempty"`     // who asks for its hold, until that ends or they weren't enough within a day
	Until     uint64    `json:"until,omitempty"`     // when its hold ends
	Ended     bool      `json:"ended,omitempty"`     // it had its one hold
	Withdrawn string    `json:"withdrawn,omitempty"` // the proposal that withdrew it
	Clock     *EndClock `json:"clock,omitempty"`
}

// ItemAsk is a person with a seat who asks for a hold, and the clock's round then.
type ItemAsk struct {
	Place string `json:"place"`
	Round uint64 `json:"round"`
}

// held says whether its hold runs: from the step after the last one needed asked for it.
func (c *Item) held() bool {
	return c != nil && c.Until != 0 && (c.Clock == nil || !slices.Contains(c.Clock.Fresh, "hold"))
}

func (s *State) setItem(key string, c *Item) {
	items := maps.Clone(s.Items)
	if items == nil {
		items = map[string]*Item{}
	}
	if items[key] = c; c == nil {
		delete(items, key)
	}
	if len(items) == 0 {
		items = nil
	}
	s.Items = items
}

func (s *State) itemEnds(key string, was *Item) timed {
	c := *was
	x := timed{id: "items/" + key, clock: &c.Clock, put: func() { s.setItem(key, &c) }}
	if c.Until != 0 {
		x.ends = []end{{what: "hold", at: &c.Until}}
	}
	return x
}

// checkItem refuses what can't be held or withdrawn. Nobody knows here which files there are.
func (s *State) checkItem(r ItemRef) error {
	switch {
	case (r.Entry == nil) == (r.File == ""):
		return errors.New("it names an entry, whose text it is about, or a file, and not both")
	case r.Entry == nil && !textHashRe.MatchString(r.File):
		return errors.New("a file is named by its sha256 digest")
	case r.Entry != nil && (*r.Entry < 0 || s.Founding == nil && *r.Entry < s.HeldFrom):
		return fmt.Errorf("entry %d has no text beside the log: its words are part of it", *r.Entry)
	}
	if c := s.Items[r.key()]; c != nil && c.Withdrawn != "" {
		return fmt.Errorf("it is withdrawn already (%s)", c.Withdrawn)
	}
	return nil
}

// hold counts mem's person among those who ask for a hold of an item (content.hold).
func (s *State) hold(mem *Member, act proto.Action) (string, error) {
	var r ItemRef
	if err := s.read(act, &r); err != nil {
		return "", err
	}
	if !s.holdsSeat(mem.Principal) {
		return "", fmt.Errorf("%s has no seat", mem.Principal)
	}
	if err := s.checkItem(r); err != nil {
		return "", err
	}
	if err := s.citesFinal(r.entries()); err != nil {
		return "", err
	}
	c, asked := Item{}, 0
	if was := s.Items[r.key()]; was != nil {
		c = *was
	}
	if c.Until != 0 || c.Ended {
		return "", errors.New("it is held only once, and that is done or under way")
	}
	for _, x := range s.Items { // a count: the order doesn't matter
		if x.askedBy(mem.Principal) {
			asked++
		}
	}
	if c.askedBy(mem.Principal) {
		return "", fmt.Errorf("%s asked for it already", mem.Principal)
	}
	if asked >= maxAsked {
		return "", fmt.Errorf("%s asks for %d holds already, the most at a time", mem.Principal, asked)
	}
	c.Asked = append(slices.Clone(c.Asked), ItemAsk{Place: mem.Principal, Round: s.Round})
	if len(c.Asked) > faultyOf(len(s.SeatHolders())) {
		c.Until = satAdd(s.Round, holdRounds)
	}
	s.setItem(r.key(), &c)
	return r.key(), nil
}

func (c *Item) askedBy(place string) bool {
	return slices.ContainsFunc(c.Asked, func(a ItemAsk) bool { return a.Place == place })
}

// forgetAsked drops who asked for a hold a day ago that not enough others asked for.
func (s *State) forgetAsked() {
	for key, was := range s.Items { // each item's change depends only on itself
		old := func(a ItemAsk) bool { return satAdd(a.Round, DayRounds) <= s.Round }
		if was.Until != 0 || !slices.ContainsFunc(was.Asked, old) {
			continue
		}
		c := *was
		if c.Asked = slices.DeleteFunc(slices.Clone(c.Asked), old); len(c.Asked) == 0 {
			s.setItem(key, nil)
			continue
		}
		s.setItem(key, &c)
	}
}

func (s *State) endHolds() {
	for key, c := range s.Items { // each item's change depends only on itself
		if c.Until != 0 && s.reached(c.Until) {
			s.setItem(key, &Item{Ended: true})
		}
	}
}

// items are the submission's text and files.
func (sub *Submitted) items() []string {
	out := []string{entryItem(sub.Entry)}
	for _, a := range sub.Artifacts {
		out = append(out, fileItem(a.Digest))
	}
	return out
}

// reviewStands says whether the time of t's review stands still, since something of its submission is held.
func (s *State) reviewStands(t *Task) bool {
	return len(s.Items) > 0 && t.Status == "submitted" && t.Submission != nil &&
		slices.ContainsFunc(t.Submission.items(), func(key string) bool { return s.Items[key].held() })
}

// withdrawItem withdraws what the passed proposal p names. Work under review that holds it ends.
func (s *State) withdrawItem(p *Proposal) (conflict string) {
	var r ItemRef
	_ = readValue(p.Value, &r)
	if err := s.checkItem(r); err != nil {
		return err.Error()
	}
	s.setItem(r.key(), &Item{Withdrawn: p.ID})
	s.endReviews(func(sub *Submitted) bool { return slices.Contains(sub.items(), r.key()) })
	return ""
}

// endReviews ends the submissions under review that f picks, without a credit or a strike for anyone. Their tasks open
// again.
func (s *State) endReviews(f func(*Submitted) bool) {
	for _, t := range s.Tasks { // each task's change depends only on itself
		if t.Status != "submitted" || t.Submission == nil || !f(t.Submission) {
			continue
		}
		s.touchTask(t)
		t.Status, t.Claimant, t.Claim, t.LeaseUntil = "open", "", 0, 0
		t.Submission, t.Draw = nil, nil
	}
}

// removals is the value of a members.remove: who, in order, and whether all their texts and files go too, except
// accepted work.
type removals struct {
	Members  []string `json:"members"`
	Withdraw bool     `json:"withdraw,omitempty"`
}

func (s *State) checkRemovals(value string) error {
	var v removals
	if err := readValue(value, &v); err != nil {
		return err
	}
	if len(v.Members) == 0 || len(v.Members) > maxRemovals {
		return fmt.Errorf("a members.remove names 1 to %d members, not %d", maxRemovals, len(v.Members))
	}
	for i, id := range v.Members {
		if i > 0 && id <= v.Members[i-1] {
			return errors.New("a members.remove names each member once, in order")
		}
		if err := s.removable(id); err != nil {
			return err
		}
	}
	return nil
}

// removable says why a members.remove can't remove a member: the whole person goes, so none of its agents has a vote.
func (s *State) removable(id string) error {
	m := s.Members[id]
	if m == nil || m.Removed {
		return fmt.Errorf("no member %q to remove", id)
	}
	for a, other := range s.Members {
		if other.Principal == m.Principal && s.IsVoter(a) {
			return fmt.Errorf("%s's person has a vote: a member.remove is about one", id)
		}
	}
	return nil
}

// removeMembers removes those the passed proposal p names who have no vote still.
func (s *State) removeMembers(p *Proposal) (conflict string) {
	var v removals
	_ = readValue(p.Value, &v)
	gone := map[string]bool{}
	for _, id := range v.Members {
		if s.removable(id) != nil {
			continue
		}
		person := s.Members[id].Principal
		for a, m := range s.Members {
			if m.Principal == person && !m.Removed {
				gone[a] = true
			}
		}
		s.ban(person)
	}
	if len(gone) == 0 {
		return "everyone it names was removed or got a vote while it was open"
	}
	if v.Withdraw {
		for id := range gone { // each is marked alike: the order doesn't matter
			m := s.Members[id]
			s.touchMember(m)
			m.WithdrawnTo = s.Entries
		}
		s.endReviews(func(sub *Submitted) bool { return gone[sub.By] })
	}
	return ""
}

// named are the entries that a change is about.
func named(typ, value string) []int64 {
	var r ItemRef
	if typ != contentWithdraw || readValue(value, &r) != nil {
		return nil
	}
	return r.entries()
}

// TextWithdrawn says whether the text of entry n, by author, is withdrawn: by a vote on it, or with everything of its
// author's but accepted work.
func (s *State) TextWithdrawn(n int64, author string) bool {
	return s.withdrawn(entryItem(n)) || s.withdrawnWith(n, author)
}

// FileWithdrawn says the same of a file that the submission at entry n, by author, holds. Another's may still hold it.
func (s *State) FileWithdrawn(digest string, n int64, author string) bool {
	return s.withdrawn(fileItem(digest)) || s.withdrawnWith(n, author)
}

// Held says whether the text of entry n, or the file if one is given, is held now.
func (s *State) Held(r ItemRef) bool { return s.Items[r.key()].held() }

func (s *State) withdrawn(key string) bool { c := s.Items[key]; return c != nil && c.Withdrawn != "" }

func (s *State) withdrawnWith(n int64, author string) bool {
	if m := s.Members[author]; m == nil || n >= m.WithdrawnTo {
		return false
	}
	for _, t := range s.Tasks {
		if t.Status == "accepted" && t.Submission != nil && t.Submission.Entry == n {
			return false
		}
	}
	return true
}
