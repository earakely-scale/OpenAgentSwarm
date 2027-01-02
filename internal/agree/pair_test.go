package agree

import (
	"maps"
	"slices"
	"testing"
	"time"
)

// Two seats that a cut parts may end with two logs. These simulations cut them apart, have each computer compare its log
// with those it can reach, as its program does, and check that one log is left.

// partings cuts the network between the two seats, and heals it, again and again.
func (s *sim) partings() {
	for i, h := range s.helper {
		h.side = i % 2
		if s.g.Intn(3) == 0 {
			h.side = 0
		}
	}
	var cut, heal func()
	cuts := 0
	cut = func() {
		cuts++
		for i := range s.side {
			s.side[i] = s.g.Intn(2)
		}
		s.side[0] = s.g.Intn(2)
		s.side[1] = 1 - s.side[0]
		s.at(s.o.parts/2+time.Duration(s.g.Int63n(int64(s.o.parts))), heal)
	}
	heal = func() {
		clear(s.side)
		for _, h := range s.helper {
			h.side = 0
		}
		no := cuts
		s.at(time.Duration(s.g.Int63n(int64(2*time.Hour))), func() {
			if !s.calm && cuts == no {
				cut()
			}
		})
	}
	// Some cuts come just when an epoch of both ends.
	if s.o.torn {
		var tears func()
		tears = func() {
			if !slices.ContainsFunc(s.side, func(x int) bool { return x > 0 }) && !s.calm && s.g.Intn(2) == 0 && slices.ContainsFunc(s.seats, func(p *toySeat) bool {
				return p.core != nil && p.core.core.n == 2 && p.core.core.leaving()
			}) {
				cut()
			}
			s.at(100*time.Millisecond, tears)
		}
		s.at(0, tears)
	}
	for _, h := range s.helper {
		var turns func()
		turns = func() {
			h.down = !h.down && s.g.Intn(3) == 0
			s.at(time.Duration(s.g.Int63n(int64(s.o.parts))), turns)
		}
		s.at(0, turns)
	}
	for range 20 {
		s.at(time.Duration(s.g.Int63n(int64(s.o.until))), s.second)
	}
	s.at(time.Duration(s.g.Int63n(int64(30*time.Minute))), cut)
	var meet func()
	meet = func() {
		s.meet()
		s.at(20*second, meet)
	}
	s.at(20*second, meet)
}

// known is what one computer knows of its log and another's, whose first starts after the two parted helpers may have seen.
func (s *sim) known(p *toySeat, at int) Known {
	k := Known{Path: p.path, Clock: s.newest(p).head.Round}
	if i, _ := p.path.claim(at, nil); i >= 0 && p.path[i].Alone != "" {
		for _, h := range s.helper {
			if r := h.seen[p.path[i].ID]; r > 0 && (k.Seen == 0 || r < k.Seen) {
				k.Seen = r
			}
		}
		k.Settled = k.Seen > 0 && k.Clock >= k.Seen+dayRounds
	}
	return k
}

// ended is a log that was given up, as directories keep it.
type ended struct {
	path Path
	end  End
}

// stray is a second version of a log, written with the key of someone who had one of two seats once. Only some of the
// directories know it.
type stray struct {
	Known
	by string
	to []bool // by helper
}

// second writes one that goes another way from some place in a seat's log, before a start in it.
func (s *sim) second() {
	p := s.seats[s.g.Intn(len(s.seats))]
	var starts []int
	for i, l := range p.path {
		if l.parts() && i > 0 {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return
	}
	i := starts[s.g.Intn(len(starts))]
	l := p.path[i]
	at := i
	for at > 1 && p.path[at-1].Epoch == l.Epoch && !p.path[at-1].Ends && s.g.Intn(3) > 0 {
		at--
	}
	round := l.At
	if round == 0 || s.g.Intn(3) == 0 {
		round = s.round()
	}
	x := stray{by: l.Old[s.g.Intn(2)]}
	x.Path = append(slices.Clone(p.path[:at]), Link{ID: hashOf("stray", s.g.Int()), Alone: x.by, At: round, Old: l.Old, By: []string{x.by}, Epoch: l.Epoch, Ends: true})
	for range s.g.Intn(3) {
		x.Path = append(x.Path, Link{ID: hashOf("stray", s.g.Int()), Final: true, By: []string{x.by}, Epoch: l.Epoch + 1})
	}
	x.Clock = round + uint64(s.g.Intn(2*dayRounds))
	x.Seen = round + uint64(s.g.Intn(2*dayRounds))
	for range s.helper {
		x.to = append(x.to, s.g.Intn(2) == 0)
	}
	s.strays = append(s.strays, x)
}

// checkStrays has a computer compare its log with the versions that the directories show it. Software goes over to one by
// itself only if that takes nothing back that both seats had signed, and the log has not settled.
func (s *sim) checkStrays(p *toySeat, voted []string) {
	for _, x := range s.strays {
		if !slices.ContainsFunc(s.reached(p), func(h int) bool { return x.to[h] }) {
			continue
		}
		at, apart := Apart(p.path, x.Path)
		if !apart {
			continue
		}
		mine := s.known(p, at)
		c, _ := Choose([2]Known{mine, x.Known}, voted)
		if c.Keep == 0 {
			continue
		}
		s.count["stray: "+string(c.Bar)]++
		if c.Bar != NoBar {
			continue
		}
		if mine.Settled {
			s.fail("seat %d would drop a log that has settled for a version by %s", p.i, x.by)
		}
		from := -1
		for i, l := range p.path[at:] {
			if l.parts() && from < 0 {
				from = at + i
				if l.Alone == "" {
					s.fail("seat %d would drop a log that both signed for after its epoch", p.i)
				}
			}
			for e, ids := range s.whole {
				if slices.Contains(ids, l.ID) && (from < 0 || slices.ContainsFunc(s.panel[e].seats, func(x Seat) bool {
					return slices.Contains(p.path[from].Old, x.Person) && x.Person != p.path[from].Alone
				})) {
					s.fail("seat %d would drop what both seats made final for a version by %s", p.i, x.by)
				}
			}
		}
	}
}

// reached are the directories that a computer reaches now.
func (s *sim) reached(p *toySeat) (out []int) {
	for i, h := range s.helper {
		if s.calm || !h.down && h.side == s.side[p.i] {
			out = append(out, i)
		}
	}
	return out
}

// meet has each computer compare its log with the others that it reaches. One that the rule lets go goes. Where something bars
// that, the person with a seat there gives it up a while later, and everyone who follows it goes over once they know. Where too
// few sign there to make that final, each person chooses for themselves.
func (s *sim) meet() {
	names := slices.Sorted(slices.Values(s.names))
	for _, p := range s.seats {
		if !p.up || p.naps {
			continue
		}
		s.checkStrays(p, names)
		asks := false
		for _, q := range s.seats {
			if p == q || !q.up || q.naps || !s.calm && s.side[p.i] != s.side[q.i] {
				continue
			}
			at, apart := Apart(p.path, q.path)
			if !apart || s.newest(q).over {
				continue
			}
			c, _ := Choose([2]Known{s.known(p, at), s.known(q, at)}, names)
			if c.Keep == 0 {
				continue
			}
			how := string(c.Bar)
			if c.Bar != NoBar {
				asks = true
				if p.asks == 0 {
					p.asks = s.now
				}
				if s.now-p.asks < 15*time.Minute {
					continue
				}
				if !s.leftFor(p, q.path, names) {
					if s.press(p, q.path, names); s.now-p.asks < 30*time.Minute {
						continue
					}
					how = "by itself, " + how
				}
			}
			s.count["goes: "+how]++
			if slices.ContainsFunc([]Path{p.path[at:], q.path[at:]}, func(l Path) bool {
				i, _ := l.claim(0, nil)
				return i >= 0 && l[i].On != nil && l[i].On.All
			}) {
				s.count["goes: both had begun one after a loss"]++
			}
			s.log("%v seat %d leaves its log for that of seat %d: %q", s.now, p.i, q.i, c.Bar)
			s.adopt(p, q, at)
			asks = false
			break
		}
		if !asks {
			p.asks = 0
		}
	}
}

// leftFor says whether a computer's log was given up for another one, by its own last entry or by a longer version of the
// log that a directory has.
func (s *sim) leftFor(p *toySeat, kept Path, voted []string) bool {
	if s.newest(p).over {
		return p.end.Fits(p.path, kept, voted)
	}
	return len(s.reached(p)) > 0 && slices.ContainsFunc(s.ends, func(x ended) bool {
		_, apart := Apart(p.path, x.path)
		return !apart && len(x.path) > len(p.path) && x.end.Fits(x.path, kept, voted)
	})
}

// logOf is the log at the end of a path that some computer has.
func (s *sim) logOf(path Path) *toyLog {
	for _, p := range s.seats {
		if len(p.path) == len(path) && p.path[len(path)-1].ID == path[len(path)-1].ID {
			return s.newest(p)
		}
	}
	return nil
}

// press gives a log up with the last entry that it has.
func (s *sim) press(p *toySeat, kept Path, voted []string) {
	l := s.newest(p)
	e, ok := EndOf(p.path, kept, voted)
	if !ok || l.over || !slices.ContainsFunc(l.Seats(), func(x Seat) bool { return x.Person == s.names[p.i] }) {
		return
	}
	if !l.givesUp(&e) {
		s.fail("seat %d can't give its log up in epoch %d with %+v: it has %+v", p.i, l.epoch, e, l.starts)
	}
	if k := s.logOf(kept); k != nil && k.givesUp(&e) {
		s.fail("what gives up seat %d's log fits the one that is kept", p.i)
	}
	name := "end by " + s.names[p.i]
	n, prev := l.Next(name)
	t := toyEntry{Author: name, N: n, Prev: prev, End: &e, Seen: l.head}
	s.made[t.entry().ID] = t
	s.log("%v seat %d gives its log up after epoch %d: %+v", s.now, p.i, l.epoch, e)
	entry := t.entry()
	s.handle(p, Event{Entry: &entry})
}

// adopt gives a computer another one's log in place of its own.
func (s *sim) adopt(p, q *toySeat, at int) {
	var parted EpochName
	for _, l := range slices.Concat(p.path[at:], q.path[at:]) {
		if l.On != nil {
			parted = l.On.EpochName
			break
		}
	}
	s.stop(p)
	lost := p.logged
	p.path, p.chain, p.old, p.logged, p.past = slices.Clone(q.path), slices.Clone(q.chain), maps.Clone(q.old), maps.Clone(q.logged), maps.Clone(q.past)
	p.epoch, p.final, p.disk, p.end = q.epoch, q.final, map[string][]byte{}, nil
	for _, r := range p.records {
		data, err := Moved(r.data, parted)
		if err != nil {
			s.fail("%v", err)
		}
		r.data = data
	}
	for _, id := range slices.Sorted(maps.Keys(lost)) {
		if t, ok := s.made[id]; ok && !p.logged[id] && t.End == nil {
			s.submit(t.entry(), 1<<30)
		}
	}
	s.start(p)
}

// checkLones looks at every start of a seat that went on alone: nothing that had both finals before is missing below it. In
// the end there is one log.
func (s *sim) checkLones() {
	if s.o.parts == 0 {
		return
	}
	for _, p := range s.seats[1:] {
		a, b := s.seats[0].chain, p.chain
		if n := min(len(a), len(b)); !slices.Equal(a[:n], b[:n]) {
			at, _ := Apart(s.seats[0].path, p.path)
			c, _ := Choose([2]Known{s.known(s.seats[0], at), s.known(p, at)}, slices.Sorted(slices.Values(s.names)))
			s.fail("seats 0 and %d end with two logs: %+v, given up %v, %v, seats %v, %v", p.i, c, s.newest(s.seats[0]).over, s.newest(p).over, people(s.newest(s.seats[0]).Seats()), people(s.newest(p).Seats()))
		}
	}
	// A key that signed in two logs, one after the other, never signed twice.
	for key, all := range s.ours {
		by := map[uint64][]placed{} // by view
		for _, x := range all {
			x.List, x.Back, x.At = nil, nil, 0
			if x.Kind == Vote || x.Kind == Final || x.Kind == Skip {
				by[x.View] = append(by[x.View], x)
			}
		}
		for _, l := range by {
			for i, x := range l {
				for _, y := range l[:i] {
					if x.Number != y.Number || x.Start == y.Start || !x.contradicts(y.Signed) {
						continue
					}
					s.count["a key in two logs"]++
					for _, e := range []EpochName{x.EpochName, y.EpochName} {
						if (Twice{Epoch: e, Signed: []Signed{x.Signed, y.Signed}}).Check(e.Swarm, []byte(key), s.cfg.Verify) == nil {
							s.fail("%s of %s and %s in two logs proves that the key signed twice", x.Seat, x.Kind, y.Kind)
						}
					}
				}
			}
		}
	}
	for _, l := range s.lones {
		below := map[ID]bool{}
		for id := l.On.Batch; id != (ID{}); id = s.parent[id] {
			below[id] = true
		}
		for _, id := range s.whole[l.On.EpochName] {
			if !below[id] {
				s.fail("%s went on alone without a batch that both had made final", l.Signed.Seat)
			}
		}
	}
}

func TestPairsApart(t *testing.T) {
	for name, o := range map[string]toyOptions{
		"minutes":   {parts: 20 * time.Minute, until: 8 * time.Hour},
		"hours":     {parts: 3 * time.Hour, until: 12 * time.Hour},
		"grown":     {parts: 2 * time.Hour, joiners: 2, until: 12 * time.Hour},
		"torn":      {parts: time.Hour, joiners: 2, torn: true, day: 200, until: 12 * time.Hour},
		"crash":     {parts: 40 * time.Minute, crash: .0005, naps: 3, until: 8 * time.Hour},
		"lost":      {parts: time.Hour, losers: 2, until: 8 * time.Hour},
		"lost torn": {parts: 40 * time.Minute, losers: 2, joiners: 2, torn: true, day: 200, until: 10 * time.Hour},
		"days":      {parts: 30 * time.Hour, until: 60 * time.Hour, entries: 100},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o.seats, o.helpers, o.apart, o.loss = 2, 2, true, .02
			if o.entries == 0 {
				o.entries = 80
			}
			simulate(t, o)
		})
	}
}
