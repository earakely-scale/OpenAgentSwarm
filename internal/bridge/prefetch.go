package bridge

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Under rules 4 every tick's BLS signature is verified on replay, two pairings a tick, which is most of what a tick
// costs. A replay is one goroutine, so prefetchTicks verifies the ticks of entries.jsonl ahead of it on the other
// cores: beacon remembers each signature it verified, and the replay's own check of the tick then costs a hash.

// prefetchTicksOn lets a test replay without the prefetch.
var prefetchTicksOn = true

// prefetchAhead bounds how many ticks the prefetch verifies ahead of the replay, well within what beacon remembers.
const prefetchAhead = 8192

// prefetchTicks reads path on its own and verifies its ticks' signatures, at most prefetchAhead ticks ahead of the
// replay's entry index (replayed), until it reaches the end or stop closes. It only reads: a tick it can't verify, a
// line it can't decode, or a swarm whose genesis isn't on rules 4 (or whose ticks a later policy.set moves to another
// key) is left to the replay, which checks every tick whatever this did.
func prefetchTicks(path string, replayed *atomic.Int64, stop <-chan struct{}) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<16)
	var key []byte
	type tick struct {
		index int64
		round uint64
		sig   []byte
	}
	var batch, queued []tick
	flush := func() {
		var wg sync.WaitGroup
		var next atomic.Int64
		for w := 0; w < runtime.GOMAXPROCS(0)-1; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := next.Add(1) - 1; i < int64(len(batch)); i = next.Add(1) - 1 {
					select {
					case <-stop:
						return
					default:
					}
					beacon.Verify(key, batch[i].round, batch[i].sig)
				}
			}()
		}
		wg.Wait()
		queued, batch = append(queued, batch...), batch[:0]
	}
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if err == io.EOF && len(batch) > 0 {
				flush()
			}
			return
		}
		select {
		case <-stop:
			return
		default:
		}
		if key == nil {
			if key = genesisBeaconKey(line); key == nil {
				return
			}
			continue
		}
		if !bytes.Contains(line, []byte(`"oas":"clock.tick"`)) {
			continue
		}
		var e host.Entry
		var m proto.Message
		var t struct {
			Round uint64 `json:"round"`
			Sig   string `json:"signature"`
		}
		if json.Unmarshal(line, &e) != nil || json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		act, ok := m.Action()
		if !ok || act.Kind != "clock.tick" || act.Decode(&t) != nil {
			continue
		}
		sig, err := hex.DecodeString(t.Sig)
		if err != nil {
			continue
		}
		batch = append(batch, tick{e.Index, t.Round, sig})
		if len(batch) < 256 {
			continue
		}
		for {
			done := replayed.Load()
			for len(queued) > 0 && queued[0].index < done {
				queued = queued[1:]
			}
			if len(queued)+len(batch) <= prefetchAhead {
				break
			}
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		flush()
	}
}

// genesisBeaconKey is the key a swarm born on rules 4 verifies its ticks under, from its genesis line in
// entries.jsonl, or nil.
func genesisBeaconKey(line []byte) []byte {
	var e host.Entry
	var m proto.Message
	if json.Unmarshal(line, &e) != nil || e.Index != 0 || json.Unmarshal(e.Message, &m) != nil {
		return nil
	}
	st := state.New()
	if _, err := st.Apply(0, e.ID, m); err != nil || st.RulesIn() < 4 {
		return nil
	}
	key, err := hex.DecodeString(st.BeaconKey())
	if err != nil {
		return nil
	}
	return key
}
