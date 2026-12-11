package alloc

// Pool runs cfg with seeds 1 to n and adds up what they measured.
func Pool(cfg Config, n int) Result {
	var out Result
	for seed := 1; seed <= n; seed++ {
		cfg.Seed = uint64(seed)
		out.Add(Run(cfg))
	}
	return out
}

// Add adds what run r measured to out.
func (out *Result) Add(r Result) {
	out.Makespan += r.Makespan
	out.Accepted += r.Accepted
	out.Idle += r.Idle
	out.MemberRounds += r.MemberRounds
	out.Blocked += r.Blocked
	out.High += r.High
	out.RingHigh += r.RingHigh
	out.RingAll += r.RingAll
	out.Resets += r.Resets
	out.Released += r.Released
	out.Contests += r.Contests
	out.Griefed += r.Griefed
	out.HandedOn += r.HandedOn
	out.Held += r.Held
	out.Lost += r.Lost
	out.Claims += r.Claims
	out.FastHigh += r.FastHigh
	out.FastAll += r.FastAll
	out.SlowHigh += r.SlowHigh
	out.SlowAll += r.SlowAll
	out.Unfinished = out.Unfinished || r.Unfinished
	out.Runs++
}

// Rate is a/b, or 0 when b is.
func Rate(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// Hours is the mean makespan in hours (a round is 3 seconds).
func (r Result) Hours() float64 { return Rate(r.Makespan, float64(r.Runs)) * 3 / 3600 }

// Throughput is tasks accepted per hour of makespan.
func (r Result) Throughput() float64 { return Rate(float64(r.Accepted), r.Makespan*3/3600) }

// IdleShare is the share of member time spent free while a task it could have claimed was open.
func (r Result) IdleShare() float64 { return Rate(r.Idle, r.MemberRounds) }

// RingShare is the share of the high-value tasks the ring was accepted for.
func (r Result) RingShare() float64 { return Rate(float64(r.RingHigh), float64(r.High)) }

// RingAllShare is the share of all tasks the ring was accepted for.
func (r Result) RingAllShare() float64 { return Rate(float64(r.RingAll), float64(r.Accepted)) }

// BlockedPer100 is claims of blocked tasks per 100 tasks accepted.
func (r Result) BlockedPer100() float64 { return 100 * Rate(float64(r.Blocked), float64(r.Accepted)) }

// ContestsPer100 is contested claims per 100 tasks accepted.
func (r Result) ContestsPer100() float64 { return 100 * Rate(float64(r.Contests), float64(r.Accepted)) }

// LostPerTask is the minutes of work members lost per task accepted, on claims lost or given up.
func (r Result) LostPerTask() float64 { return Rate(r.Lost, float64(r.Accepted)) * 3 / 60 }

// FastSlow is how much more of their work is high-value for the honest members who react fastest than for those who
// react slowest: 1 is fair.
func (r Result) FastSlow() float64 {
	return Rate(Rate(float64(r.FastHigh), float64(r.FastAll)), Rate(float64(r.SlowHigh), float64(r.SlowAll)))
}
