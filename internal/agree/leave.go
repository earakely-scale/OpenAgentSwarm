package agree

// An epoch's seats leave it together. Whoever holds the final certificate of the batch that ends it says so and passes that
// on, and the next epoch begins once more than half of the seats did. Otherwise a few of them could begin it with newcomers,
// while the rest, who know of no end, go on without them. A seat that gave the epoch up before says it no more. So those who
// did and those who agree on another start can't both be more than half. If neither are, the seats choose in attempts, and
// whoever moved chooses nothing but the next epoch as the log has it.

// leaving says whether the epoch's last batch is final and the next one can't begin yet.
func (a *Core) leaving() bool { return a.end != nil && !a.Over() }

// plain is the next epoch as the log has it.
func (a *Core) plain() Onward { return a.end.plain() }

func (s Start) plain() Onward {
	return Onward{EpochName: s.Epoch, Batch: s.Batch.Header.ID(), Head: s.Batch.Header.Head}
}

// leave says that this seat holds the end of the epoch, and ends it once enough do.
func (a *Core) leave() {
	if !a.leaving() || a.parted() {
		return
	}
	first := a.sign(Signed{Kind: Moves, Batch: a.last.id})
	if first {
		a.gap = resendFirst
	}
	if by := a.on.moved[a.last.id]; len(by) >= a.more() {
		a.release(list(by)) // a new key can't have signed any
		return
	}
	if a.me >= 0 && !a.rec.joined() && (first || a.now-a.resent >= a.gap) {
		if !first {
			a.gap = min(2*a.gap, resendMost)
		}
		a.resent = a.now
		a.send("", a.latest())
	}
}

// release lets the next epoch begin.
func (a *Core) release(by []Signed) {
	end := *a.end
	end.Released = by
	a.end = &end
	tail := a.finality.Tail
	a.finality = &Finality{Epoch: a.c.Epoch, Tail: tail[max(0, len(tail)-1):], Cert: a.cert, Votes: a.finality.Votes, Log: a.last.log, End: a.end}
	a.out = append(a.out, Effect{Final: a.finality})
}
