package state

import "testing"

// BenchmarkOpenBatches is the cost of an entry while batches of 16 are open, eight deep, against ApplyTx alone.
func BenchmarkOpenBatches(b *testing.B) {
	var logs [][]genEntry
	entries := 0
	for seed := uint64(1); seed <= 10; seed++ {
		logs = append(logs, randomLog7(seed, 400).log)
		entries += len(logs[len(logs)-1])
	}
	for _, c := range []struct {
		name string
		size int
	}{{"alone", 0}, {"batched", 16}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, log := range logs {
					st := New()
					for i, e := range log {
						if c.size > 0 && i%c.size == 0 {
							st.OpenBatch()
							if st.OpenBatches() > 8 {
								_ = st.SettleBatches(1)
							}
						}
						_, _ = st.ApplyTx(int64(i), e.id, e.m)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*entries), "us/entry")
		})
	}
}
