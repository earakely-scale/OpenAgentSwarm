package agree

import (
	"encoding/json"
	"testing"
)

func TestRecordAllows(t *testing.T) {
	x, y := ID{1}, ID{2}
	vote := func(v uint64, b ID) Signed { return Signed{Kind: Vote, View: v, Batch: b} }
	final := func(v uint64, b ID) Signed { return Signed{Kind: Final, View: v, Batch: b} }
	skip := func(v uint64, saw Saw, b ID) Signed { return Signed{Kind: Skip, View: v, Saw: saw, Batch: b} }
	here := func(v, round uint64) Signed { return Signed{Kind: Here, View: v, Round: round} }
	for name, c := range map[string]struct {
		had  []Signed
		next Signed
		ok   bool
	}{
		"a first vote":                     {nil, vote(5, x), true},
		"a vote at the floor":              {nil, vote(4, x), false},
		"a second vote":                    {[]Signed{vote(5, x)}, vote(5, y), false},
		"a vote below a vote":              {[]Signed{vote(7, x)}, vote(6, x), false},
		"a vote below a skip":              {[]Signed{skip(7, Nothing, ID{})}, vote(6, x), false},
		"a vote above a skip":              {[]Signed{skip(7, Nothing, ID{})}, vote(8, x), true},
		"a vote after a final below":       {[]Signed{vote(5, x), final(5, x)}, vote(6, x), true},
		"a final":                          {[]Signed{vote(5, x)}, final(5, x), true},
		"a final without a vote":           {nil, final(5, x), true},
		"a second final":                   {[]Signed{final(5, x)}, final(5, y), false},
		"a final after a skip":             {[]Signed{skip(5, Invalid, x)}, final(5, x), false},
		"a final below a vote":             {[]Signed{vote(7, x)}, final(6, x), true},
		"a skip":                           {nil, skip(5, Nothing, ID{}), true},
		"a skip after its vote":            {[]Signed{vote(5, x)}, skip(5, Invalid, y), true},
		"a skip after a final":             {[]Signed{vote(5, x), final(5, x)}, skip(5, Invalid, y), false},
		"a skip below a vote":              {[]Signed{vote(7, x)}, skip(6, Nothing, ID{}), false},
		"a skip that has now seen a batch": {[]Signed{skip(5, Nothing, ID{})}, skip(5, Invalid, x), true},
		"a skip that changes its mind":     {[]Signed{skip(5, Invalid, x)}, skip(5, Late, y), false},
		"a skip again":                     {[]Signed{skip(5, Nothing, ID{})}, skip(5, Nothing, ID{}), false},
		"a note":                           {nil, here(5, 100), true},
		"a newer note":                     {[]Signed{here(5, 100)}, here(5, 105), true},
		"an older note":                    {[]Signed{here(5, 100)}, here(5, 99), false},
		"a note after a skip":              {[]Signed{skip(5, Nothing, ID{})}, here(5, 100), false},
		"an unknown kind":                  {nil, Signed{Kind: "other", View: 5}, false},
	} {
		r := record{Floor: 4}
		for _, s := range c.had {
			if !r.allows(s) {
				t.Errorf("%s: it can't come to that", name)
			}
			r.add(s)
		}
		if r.allows(c.next) != c.ok {
			t.Errorf("%s: allowed is %v", name, !c.ok)
		}
	}
}

// Going on without the rest has the same kind of rules, once a seat has given the epoch up.
func TestRecordAllowsOn(t *testing.T) {
	x, y := ID{1}, ID{2}
	in := func(k Kind, at uint64, b ID) Signed { return Signed{Kind: k, Attempt: at, Batch: b} }
	joins := Signed{Kind: Joins}
	for name, c := range map[string]struct {
		had  []Signed
		next Signed
		ok   bool
	}{
		"a vote in a view after joining":    {[]Signed{joins}, Signed{Kind: Vote, View: 9, Batch: x}, false},
		"a final in a view after joining":   {[]Signed{{Kind: Vote, View: 9, Batch: x}, joins}, Signed{Kind: Final, View: 9, Batch: x}, false},
		"a skip of a view after joining":    {[]Signed{joins}, Signed{Kind: Skip, View: 9}, false},
		"joining twice":                     {[]Signed{joins}, joins, false},
		"moving after joining":              {[]Signed{joins}, Signed{Kind: Moves, Batch: x}, false},
		"joining after moving":              {[]Signed{{Kind: Moves, Batch: x}}, joins, true},
		"a vote after going on alone":       {[]Signed{{Kind: Alone, Batch: x}}, Signed{Kind: Vote, View: 1, Batch: x}, false},
		"joining after that":                {[]Signed{{Kind: Alone, Batch: x}}, joins, false},
		"moving after that":                 {[]Signed{{Kind: Alone, Batch: x}}, Signed{Kind: Moves, Batch: x}, false},
		"going on alone once more":          {[]Signed{{Kind: Alone, Batch: x}}, Signed{Kind: Alone, Batch: y}, false},
		"moving to another end":             {[]Signed{{Kind: Moves, Batch: x}}, Signed{Kind: Moves, Batch: y}, false},
		"a vote without joining":            {nil, in(Vote, 1, x), false},
		"a vote":                            {[]Signed{joins}, in(Vote, 1, x), true},
		"a second vote":                     {[]Signed{joins, in(Vote, 1, x)}, in(Vote, 1, y), false},
		"a vote in an earlier attempt":      {[]Signed{joins, in(Vote, 2, x)}, in(Vote, 1, x), false},
		"a vote below a skip":               {[]Signed{joins, in(Skip, 2, ID{})}, in(Vote, 1, x), false},
		"holding without a vote":            {[]Signed{joins}, in(Holds, 1, x), true},
		"holding what it voted for":         {[]Signed{joins, in(Vote, 1, x)}, in(Holds, 1, x), true},
		"holding another than it voted for": {[]Signed{joins, in(Vote, 1, x)}, in(Holds, 1, y), false},
		"holding after a skip":              {[]Signed{joins, in(Skip, 1, ID{})}, in(Holds, 1, x), false},
		"a skip after its vote":             {[]Signed{joins, in(Vote, 1, x)}, in(Skip, 1, ID{}), true},
		"a skip after holding":              {[]Signed{joins, in(Vote, 1, x), in(Holds, 1, x)}, in(Skip, 1, ID{}), false},
		"a vote after holding":              {[]Signed{joins, in(Holds, 1, x)}, in(Vote, 1, x), false},
		"a final without holding":           {[]Signed{joins, in(Vote, 1, x)}, in(Final, 1, x), false},
		"a final":                           {[]Signed{joins, in(Holds, 1, x)}, in(Final, 1, x), true},
		"a final for another":               {[]Signed{joins, in(Holds, 1, x)}, in(Final, 1, y), false},
		"a late final":                      {[]Signed{joins, in(Holds, 1, x), in(Skip, 2, ID{})}, in(Final, 1, x), true},
	} {
		r := record{Floor: 4}
		for _, s := range c.had {
			if !r.allows(s) {
				t.Errorf("%s: it can't come to that", name)
			}
			r.add(s)
		}
		if r.allows(c.next) != c.ok {
			t.Errorf("%s: allowed is %v", name, !c.ok)
		}
	}
}

func TestLoadRecord(t *testing.T) {
	e := EpochName{Swarm: "test", Number: 3, Start: ID{1}}
	name, fresh := NewRecord()
	disk := func(r record) map[string][]byte { return map[string][]byte{name: r.bytes()} }
	used := record{EpochName: e, Number: 7, Floor: 2, Signed: []Signed{{Kind: Vote, View: 3, Batch: ID{9}}}, Led: map[uint64]ID{4: {8}}}
	for _, k := range []Kind{Final, Skip, Here, Joins, Moves, Starts, Alone, Holds} {
		used.Signed = append(used.Signed, Signed{Kind: k, View: 3, Attempt: 2, Batch: ID{9}, Round: 5})
	}
	another := used
	another.EpochName = EpochName{Swarm: "test", Number: 3, Start: ID{2}}
	later, before := used, used
	later.EpochName, before.EpochName = EpochName{Swarm: "test", Number: 4, Start: ID{1}}, EpochName{Swarm: "test", Number: 2, Start: ID{1}}
	nameless := used
	nameless.EpochName = EpochName{}
	for what, c := range map[string]struct {
		disk   map[string][]byte
		raised uint64
		ok     bool
	}{
		"a new key's":                       {map[string][]byte{name: fresh}, 0, true},
		"a new key's, and it has signed":    {map[string][]byte{name: fresh}, 1, false},
		"none":                              {nil, 0, false},
		"the newest":                        {disk(used), 7, true},
		"stopped before the number went up": {disk(used), 6, true},
		"an old one":                        {disk(used), 8, false},
		"another history's":                 {disk(another), 7, false},
		"a later epoch's":                   {disk(later), 7, false},
		"the epoch before's":                {disk(before), 7, true},
		"an old one of the epoch before":    {disk(before), 8, false},
		"one that names no epoch":           {disk(nameless), 7, false},
		"a broken one":                      {map[string][]byte{name: []byte(`{"number":`)}, 0, false},
	} {
		r, err := loadRecord(e, c.disk, c.raised)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", what, err)
		}
		if c.ok && r.EpochName != e {
			t.Errorf("%s: it is of %+v", what, r.EpochName)
		}
	}
	if r, _ := loadRecord(e, disk(before), 7); r.Number != 7 || r.Floor != 0 || len(r.Signed)+len(r.Led) != 0 {
		t.Errorf("of the epoch before's, it keeps %+v", r)
	}
	r, _ := loadRecord(e, disk(used), 7)
	a, _ := json.Marshal(r)
	b, _ := json.Marshal(used)
	if string(a) != string(b) {
		t.Errorf("it comes back as %s, and was %s", a, b)
	}
}

func TestRecordKnows(t *testing.T) {
	r := record{Floor: 4, Signed: []Signed{{Kind: Vote, View: 5, Batch: ID{1}}, {Kind: Skip, View: 6, Saw: Invalid, Batch: ID{2}}, {Kind: Here, View: 7, Round: 100}}}
	for name, c := range map[string]struct {
		s  Signed
		ok bool
	}{
		"settled long ago":     {Signed{Kind: Vote, View: 4, Batch: ID{7}}, true},
		"its vote":             {Signed{Kind: Vote, View: 5, Batch: ID{1}}, true},
		"another vote":         {Signed{Kind: Vote, View: 5, Batch: ID{2}}, false},
		"a vote it never gave": {Signed{Kind: Vote, View: 8, Batch: ID{1}}, false},
		"its skip":             {Signed{Kind: Skip, View: 6, Saw: Invalid, Batch: ID{2}}, true},
		"the skip before that": {Signed{Kind: Skip, View: 6, Saw: Nothing}, true},
		"another skip":         {Signed{Kind: Skip, View: 6, Saw: Late, Batch: ID{2}}, false},
		"an earlier note":      {Signed{Kind: Here, View: 7, Round: 95}, true},
		"a later note":         {Signed{Kind: Here, View: 7, Round: 101}, false},
	} {
		if r.knows(c.s) != c.ok {
			t.Errorf("%s: known is %v", name, !c.ok)
		}
	}
}
