//go:build faults

package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"strings"
	"sync"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A test-bed build (go build -tags faults) has fault modes for the chaos suite and the bed. Release builds leave this
// file out, so they have none. On the bed, the file OAS_FAULT_CENSOR_FILE names lists agents to refuse,
// comma-separated, read at every message. CI looks for that name in a release binary, so keep it.
var faults = struct {
	sync.Mutex
	refused          map[*Swarm]map[string]bool
	hostRefused      map[*Host]map[string]bool
	stalled, rewrite map[*Swarm]bool
	noTick, asSent   map[*Host]bool
	stopImport       map[*Host]bool
	importStopped    map[*Host]bool
	unwitnessed      map[*Host]bool
	noHandover       map[*Swarm]bool
}{refused: map[*Swarm]map[string]bool{}, hostRefused: map[*Host]map[string]bool{}, stalled: map[*Swarm]bool{},
	rewrite: map[*Swarm]bool{}, noTick: map[*Host]bool{}, asSent: map[*Host]bool{}, stopImport: map[*Host]bool{},
	importStopped: map[*Host]bool{}, unwitnessed: map[*Host]bool{}, noHandover: map[*Swarm]bool{}}

func init() {
	faultRefuse = func(s *Swarm, author string) bool {
		faults.Lock()
		on := faults.refused[s][author] || faults.hostRefused[s.h][author]
		faults.Unlock()
		if on {
			return true
		}
		raw, err := os.ReadFile(os.Getenv("OAS_FAULT_CENSOR_FILE"))
		if err != nil {
			return false
		}
		for _, a := range strings.Split(strings.TrimSpace(string(raw)), ",") {
			if a == author {
				return true
			}
		}
		return false
	}
	faultStall = func(s *Swarm) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.stalled[s]
	}
	faultNoHandover = func(s *Swarm) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.noHandover[s]
	}
	faultNoTick = func(s *Swarm) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.noTick[s.h]
	}
	faultAsSent = func(s *Swarm) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.asSent[s.h]
	}
	faultStopImport = func(ctx context.Context, h *Host) bool {
		faults.Lock()
		on := faults.stopImport[h]
		faults.importStopped[h] = faults.importStopped[h] || on
		faults.Unlock()
		if on {
			<-ctx.Done()
		}
		return on
	}
	faultUnwitnessed = func(h *Host) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.unwitnessed[h]
	}
	faultServe = func(s *Swarm, out []Entry) []Entry {
		faults.Lock()
		on := faults.rewrite[s]
		faults.Unlock()
		if !on {
			return out
		}
		changed := make([]Entry, len(out))
		for i, e := range out {
			e.Message = bytes.Replace(e.Message, []byte(`"ROLE_USER"`), []byte(`"ROLE_AGENT"`), 1)
			changed[i] = e
		}
		return changed
	}
}

// Refuse makes the host refuse an author's messages to this swarm (and so drop its votes) with a rules error the rules
// don't make.
func (s *Swarm) Refuse(author string, on bool) {
	faults.Lock()
	defer faults.Unlock()
	if faults.refused[s] == nil {
		faults.refused[s] = map[string]bool{}
	}
	faults.refused[s][author] = on
}

// RefuseEverywhere makes the host refuse an author's messages in every swarm it serves or takes over, and leave them
// out of what it logs from the relay when it takes a swarm over: a committee member that censors from its first entry.
func (h *Host) RefuseEverywhere(author string, on bool) {
	faults.Lock()
	defer faults.Unlock()
	if faults.hostRefused[h] == nil {
		faults.hostRefused[h] = map[string]bool{}
	}
	faults.hostRefused[h][author] = on
}

// NoTicksEverywhere makes the host log no clock.tick in any swarm it serves or takes over, while it logs everything
// else, epoch.end at its term's end included: a committee member whose tenures carry no state root of their own.
func (h *Host) NoTicksEverywhere(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.noTick[h] = on
}

// LogAsSent makes the host log each message's swarm metadata as it arrived, in every swarm it serves or takes over, as
// hosts did before they logged it as the rules read it.
func (h *Host) LogAsSent(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.asSent[h] = on
}

// StopImports makes the host's imports stop once the swarm is built, before it is moved into place, until the import's
// context ends: the folder it was built in stays as a host killed there leaves it, a takeover a crash cut short.
func (h *Host) StopImports(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.stopImport[h] = on
}

// ImportStopped says whether an import of the host's has stopped where StopImports stops it.
func (h *Host) ImportStopped() bool {
	faults.Lock()
	defer faults.Unlock()
	return faults.importStopped[h]
}

// Unwitnessed makes the host's takeovers find the relay's mailbox unwitnessed past messages they owe, as while the
// swarm's witnesses are down: an import waits for the witnesses until its time runs out, and takes nothing over.
func (h *Host) Unwitnessed(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.unwitnessed[h] = on
}

// FaultSwarm is a swarm this host serves, for setting its faults.
func (h *Host) FaultSwarm(handle string) *Swarm { return h.swarm(handle) }

// Stall makes the host take no messages and tick no more for this swarm, while it keeps serving what it has.
func (s *Swarm) Stall(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.stalled[s] = on
}

// Rewrite makes the host serve this swarm's entries with altered bytes.
func (s *Swarm) Rewrite(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.rewrite[s] = on
}

// ForceAppend logs m without checking it against the rules: a forged message, a minted member, or a tick that bends
// time. The host's own replica skips it, as every honest replica must.
func (s *Swarm) ForceAppend(m proto.Message) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, canonical, err := proto.ID(m)
	if err != nil {
		return 0, err
	}
	index := s.log.Size()
	leaf := tlog.LeafFor(canonical)
	if err := s.writeMsg(leaf, canonical); err != nil {
		return 0, err
	}
	if _, err := s.log.Append(leaf); err != nil {
		return 0, err
	}
	s.st.Entries = index + 1
	s.sinceTick++
	for ch := range s.subs {
		select {
		case ch <- index + 1:
		default:
		}
	}
	return index, nil
}

// ForgeTick logs a clock tick, signed with the host's key, whose state root replay doesn't give: the host fault a
// bridge proves with a signed fraud proof. The test bed runs it on a stopped host's folder.
func (s *Swarm) ForgeTick(key ed25519.PrivateKey) (int64, error) {
	s.mu.Lock()
	st := s.st
	tick, err := proto.NewMessage(st.SwarmID, map[string]any{"oas": "clock.tick", "round": st.Round + 1,
		"signature": "00", "root": "sha256:" + strings.Repeat("0", 64)}, "")
	if err == nil {
		err = proto.Sign(&tick, proto.Meta{Swarm: st.SwarmID, Author: "host", N: st.HostN + 1, Prev: st.HostLast}, key)
	}
	s.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return s.ForceAppend(tick)
}

// ForgetHandovers makes the host hold, as the swarm's last handover, keys of another host in its tenure: keys no
// checkpoint of its own hands over from, as after an exit to a standby the last handover's keys don't name.
func (s *Swarm) ForgetHandovers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := keysOf(s.st)
	k.HostKey = proto.DIDKey(ed25519.PrivateKey(proto.NewKey()).Public().(ed25519.PublicKey))
	s.ho = handovers{ready: true, keys: k, witnesses: s.st.Policy.Witnesses}
}

// HoldHandovers makes the host hand over no change of the swarm's keys while on: as when its old witnesses are gone
// before any cosigns a checkpoint past the change.
func (s *Swarm) HoldHandovers(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.noHandover[s] = on
}
