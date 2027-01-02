package agree

import (
	"bytes"
	"math"
	"slices"
)

// Link is one step of a log, as the rule for two logs reads it: a batch, a start of those who went on without the rest, or
// the release of the next epoch.
type Link struct {
	ID ID
	// Alone is who went on without the other of two seats here, and At the beacon's newest round then.
	Alone string
	At    uint64
	// On is that start, or the one that everyone signed since a record was lost. A release has none.
	On *Onward
	// Old are the two seats that the epoch had which ends here, if Alone went on or both began the next one.
	Old []string
	// Epoch is the number of the one that the link is in, and Ends says that it is the last of it.
	Epoch uint64
	Ends  bool
	// Final is a batch with a certificate of finals, and By who signed here, as far as the log keeps it.
	Final bool
	By    []string
}

// parts says whether a log of two seats goes one of two ways here.
func (l Link) parts() bool { return len(l.Old) == 2 }

// Path is a log's links from its first one, or from any that both logs have.
type Path []Link

// Add puts a finality at the path's end.
func (p Path) Add(f *Finality) Path {
	for _, b := range f.Batches {
		p = append(p, Link{ID: b.Batch.Header.ID(), Epoch: f.Epoch.Number, Final: len(f.Cert) > 0})
	}
	if len(f.Batches) > 0 {
		p[len(p)-1].By = signers(f.Cert, f.Votes)
	}
	if !f.Over() {
		return p
	}
	l := Link{ID: f.End.id(), Epoch: f.Epoch.Number, Ends: true}
	if n := len(p); n > 0 && f.End.On != nil && p[n-1].ID == released(f.End.On.Batch) && p[n-1].Epoch == f.Epoch.Number {
		p = slices.Clip(p[:n-1]) // it follows others who went on from there
	}
	var old []string
	for _, s := range f.End.Seats {
		old = append(old, s.Person)
	}
	if o := f.End.On; o == nil {
		l.ID = released(l.ID)
		l.By = signers(f.End.Released)
	} else if len(old) == 2 && o.Alone != nil {
		l.Alone, l.At, l.On, l.By = o.Seats[0].Person, o.Alone.Round, o, signers(f.End.Finals)
	} else if o.All {
		l.On, l.By = o, signers(f.End.Finals)
	} else {
		return append(p, l)
	}
	if len(old) == 2 {
		l.Old = old
	}
	return append(p, l)
}

// released names the release of the epoch after a batch, which is called like that batch itself.
func released(batch ID) ID { return hashOf("released", batch) }

func signers(by ...[]Signed) (people []string) {
	for _, s := range slices.Concat(by...) {
		people = append(people, s.Seat)
	}
	slices.Sort(people)
	return slices.Compact(people)
}

// Apart is how many links two logs have in common, and whether they are two logs: otherwise one is the beginning of the other.
func Apart(x, y Path) (common int, apart bool) {
	for common < min(len(x), len(y)) && x[common].ID == y[common].ID {
		common++
	}
	return common, common < min(len(x), len(y))
}

// Known is what is known of one of two logs beside its links.
type Known struct {
	Path
	// Clock is the log's newest round, and Settled whether the log itself says that its start stands.
	Clock   uint64
	Settled bool
	// Seen is the round at which a named directory first signed for its first start after the two parted, or 0.
	Seen uint64
}

// Bar is why software drops neither of two logs by itself.
type Bar string

const (
	NoBar       Bar = ""
	NoStart     Bar = "one of them has no start of a seat that went on alone"
	WasReleased Bar = "both seats began the next epoch in one of them"
	SameClaim   Bar = "no start is by someone who had a vote before the other"
	NotSeen     Bar = "no named directory saw both starts within a day"
	IsSettled   Bar = "one of them is settled"
	IsOld       Bar = "one of them went on for more than a day"
	HadFinal    Bar = "both seats had made final what the other one leaves out"
	BothSigned  Bar = "the other seat has signed in it since"
)

const dayRounds = 28800

// Choice is what the rule says of two logs.
type Choice struct {
	// Keep is the log to keep, 0 or 1. The other is the one to give up.
	Keep int
	// Bar is why the other isn't dropped without asking anyone.
	Bar Bar
}

// Choose says which of two logs stays, the same for everyone. voted are those with a vote after the last link that both have,
// whoever got it first in front: the log stays whose first start after that place is by the first of them.
func Choose(logs [2]Known, voted []string) (c Choice, apart bool) {
	at, apart := Apart(logs[0].Path, logs[1].Path)
	if !apart {
		return Choice{}, false
	}
	keep, start, same := keeps(logs[0].Path, logs[1].Path, at, voted)
	return Choice{Keep: keep, Bar: bar(logs, 1-keep, at, start, same)}, true
}

// keeps is which of two logs that part at a link stays, where each has its first start after that, and whether neither start
// has the better claim.
func keeps(x, y Path, at int, voted []string) (keep int, start [2]int, same bool) {
	var claim [2]int
	for i, p := range []Path{x, y} {
		start[i], claim[i] = p.claim(at, voted)
	}
	same = claim[0] == claim[1]
	if claim[1] < claim[0] || same && bytes.Compare(y[at].ID[:], x[at].ID[:]) < 0 {
		keep = 1
	}
	return keep, start, same
}

// End is what the entry says with which a log is given up for another one. Since is the epoch after the one in which the two
// went different ways, and Before the newest start that both have. Own is the start with which this log went on from there,
// and Start the kept one's, if one seat went on alone, or everyone did since a record was lost. Kept and Last are the
// newest batch of each. Until something else is ordered after they parted, both logs could take the entry, and the kept one
// has to refuse it.
type End struct {
	Since       uint64
	Before, Own ID
	Start       *Onward
	Kept, Last  ID
}

// EndOf is what there is to say in the first of two logs to give it up for the other, if that is the one that stays. Where
// neither went on with a start, nothing would tell the two apart.
func EndOf(goes, kept Path, voted []string) (End, bool) {
	at, apart := Apart(goes, kept)
	if !apart {
		return End{}, false
	}
	if keep, _, _ := keeps(goes, kept, at, voted); keep == 0 {
		return End{}, false
	}
	e := End{Since: goes[at].Epoch + 1, Kept: kept.newest(), Last: goes.newest()}
	for _, l := range goes[:at] {
		if l.On != nil {
			e.Before = l.ID
		}
	}
	if on := goes[at:].wentOn(goes[at].Epoch); on != nil {
		e.Own = on.ID()
	}
	e.Start = kept[at:].wentOn(goes[at].Epoch)
	return e, e.Start != nil || e.Own != ID{}
}

// wentOn is the start with which the log went on from an epoch, if there is one.
func (p Path) wentOn(epoch uint64) *Onward {
	for _, l := range p {
		if l.Ends && l.Epoch == epoch {
			return l.On
		}
	}
	return nil
}

// Fits says whether a log may be given up for another with e. The rules of the log that holds e can't see the other one, so
// everyone's software checks that before it signs for e, and before it goes over. Both may have gone on since e was made.
func (e End) Fits(goes, kept Path, voted []string) bool {
	now, ok := EndOf(goes, kept, voted)
	at, _ := Apart(goes, kept)
	return ok && e.Since == now.Since && e.Before == now.Before && e.Own == now.Own && e.Start.named() == now.Start.named() &&
		goes[at:].has(e.Last) && kept[at:].has(e.Kept)
}

func (o *Onward) named() ID {
	if o == nil {
		return ID{}
	}
	return o.ID()
}

func (p Path) has(id ID) bool {
	return slices.ContainsFunc(p, func(l Link) bool { return !l.Ends && l.ID == id })
}

// newest is the path's last batch.
func (p Path) newest() ID {
	for _, l := range slices.Backward(p) {
		if !l.Ends {
			return l.ID
		}
	}
	return ID{}
}

// claim is the place of the first link after at where a log of two seats went one of two ways, or -1, and how good its claim
// to stay is: less is better. A release counts as the start of whoever of the two didn't go on alone, so it stands between them,
// and so does a start of both.
func (p Path) claim(at int, voted []string) (start, claim int) {
	place := func(who string) int {
		if i := slices.Index(voted, who); i >= 0 {
			return 2 * i
		}
		return 2 * len(voted)
	}
	i := slices.IndexFunc(p[at:], Link.parts)
	if i < 0 {
		return -1, math.MaxInt
	}
	l := p[at+i]
	if l.Alone != "" {
		return at + i, place(l.Alone)
	}
	return at + i, min(place(l.Old[0]), place(l.Old[1])) + 1
}

// bar is why the log that goes isn't dropped without asking anyone.
func bar(logs [2]Known, goes, at int, start [2]int, same bool) Bar {
	if start[0] < 0 || start[1] < 0 {
		return NoStart
	}
	first := [2]Link{logs[0].Path[start[0]], logs[1].Path[start[1]]}
	if first[0].Alone == "" || first[1].Alone == "" {
		return WasReleased
	}
	if same {
		return SameClaim
	}
	a, b := logs[0].Seen, logs[1].Seen
	if a == 0 || b == 0 || max(a, b)-min(a, b) > dayRounds {
		return NotSeen
	}
	for i, l := range logs {
		if l.Settled {
			return IsSettled
		}
		if l.Clock > first[i].At+dayRounds {
			return IsOld
		}
	}
	l, s := logs[goes].Path, first[goes]
	if slices.ContainsFunc(l[at:start[goes]], func(l Link) bool { return l.Final }) {
		return HadFinal
	}
	for _, later := range l[start[goes]+1:] {
		for _, who := range s.Old {
			if who != s.Alone && slices.Contains(later.By, who) {
				return BothSigned
			}
		}
	}
	return NoBar
}
