//go:build faults

package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A test-bed build (go build -tags faults) has fault modes for the chaos suite; release builds leave this file out.

// faultHeader carries the reader's name (ReaderContext) on a request to a relay in a faults build.
const faultHeader = "X-Oas-Fault-Reader"

var faults = struct {
	sync.Mutex
	hide     map[*Relay]func(reader string) bool
	after    map[*Relay]int64
	views    map[*Relay]map[string]*lieView // by swarm and the true mailbox's size
	asPosted map[*Relay]bool
}{hide: map[*Relay]func(string) bool{}, after: map[*Relay]int64{}, views: map[*Relay]map[string]*lieView{},
	asPosted: map[*Relay]bool{}}

// lieView is the history a lying relay shows the readers it deceives: the mailbox with its host.move notices moved
// to its end, and served without them, so those readers see every other notice first.
type lieView struct {
	size    int64 // the true mailbox's size it was made from
	entries []Entry
	served  int64 // how many of the entries it serves: those before the moved notices
	tree    tlog.Tree
	cp      []byte
}

func init() {
	faultAsPosted = func(r *Relay) bool {
		faults.Lock()
		defer faults.Unlock()
		return faults.asPosted[r]
	}
	faultReader = func(ctx context.Context, req *http.Request) {
		if name, _ := ctx.Value(readerKey{}).(string); name != "" {
			req.Header.Set(faultHeader, name)
		}
	}
	faultServe = func(r *Relay, w http.ResponseWriter, req *http.Request, what string) bool {
		faults.Lock()
		hide := faults.hide[r]
		faults.Unlock()
		reader := req.Header.Get(faultHeader)
		if hide == nil || reader == "" || !hide(reader) {
			return false
		}
		v := r.lie(req.PathValue("swarm"))
		if v == nil {
			return false
		}
		switch what {
		case "messages":
			from, _ := strconv.ParseInt(req.URL.Query().Get("from"), 10, 64)
			out := []Entry{}
			for i := max(from, 0); i < v.served && len(out) < 500; i++ {
				out = append(out, v.entries[i])
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(out)
		case "checkpoint":
			if v.cp == nil {
				http.Error(w, "no checkpoint of this swarm's mailbox yet", http.StatusNotFound)
				return true
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(v.cp)
		case "consistency":
			m, _ := strconv.ParseInt(req.URL.Query().Get("old"), 10, 64)
			n, _ := strconv.ParseInt(req.URL.Query().Get("new"), 10, 64)
			p, err := v.tree.ConsistencyProof(n, m)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(p)
		default:
			return false
		}
		return true
	}
}

// KeepAsPosted makes the relay keep each post's swarm metadata as it arrived, as relays did before they kept it as the
// rules read it.
func (r *Relay) KeepAsPosted(on bool) {
	faults.Lock()
	defer faults.Unlock()
	faults.asPosted[r] = on
}

// HideMovesFrom makes the relay lie about order: each reader hide names (by the name its reads carry, ReaderContext:
// a member's agent id, or a standby copy's) is shown the swarm's mailbox with the host.move notices from entry after
// on moved to its end, the entries after them moved up under receipts the relay signs for their new places, and is
// served the entries before the moved notices, with a mailbox checkpoint of the whole history, which the relay also
// has the witnesses cosign where they will. Such a reader sees every other notice of a handoff before its incoming
// member's move. Every other reader sees the mailbox as it is. nil stops the lie.
func (r *Relay) HideMovesFrom(after int64, hide func(reader string) bool) {
	faults.Lock()
	defer faults.Unlock()
	delete(faults.views, r)
	if hide == nil {
		delete(faults.hide, r)
		return
	}
	faults.hide[r], faults.after[r] = hide, after
}

// lie is the view of a swarm's mailbox the relay shows the readers it deceives, made again when the mailbox grew.
func (r *Relay) lie(swarm string) *lieView {
	r.mu.Lock()
	b, err := r.box(swarm)
	if err != nil || b == nil {
		r.mu.Unlock()
		return nil
	}
	size := int64(len(b.entries))
	faults.Lock()
	if faults.views[r] == nil {
		faults.views[r] = map[string]*lieView{}
	}
	if v := faults.views[r][swarm]; v != nil && v.size == size {
		faults.Unlock()
		r.mu.Unlock()
		return v
	}
	after := faults.after[r]
	faults.Unlock()
	v := &lieView{size: size}
	var kept, moved []Entry
	for _, e := range b.entries {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			if a, ok := m.Action(); ok && a.Kind == "host.move" && e.Index >= after {
				moved = append(moved, e)
				continue
			}
		}
		kept = append(kept, e)
	}
	v.served = int64(len(kept))
	var count noticeCount // the lie's receipts name each notice's place in the lie, as a relay that lies signs them
	for _, e := range append(kept, moved...) {
		rec, err := OpenReceipt(e.Receipt, r.VKey())
		if err != nil {
			continue
		}
		var m proto.Message
		if rec.Notice != nil && json.Unmarshal(e.Message, &m) == nil {
			rec.Notice = count.stamp(m)
		}
		count.next(rec, e.Message)
		rec.Index = int64(len(v.entries))
		signed, err := r.signer.SignNote(rec.text())
		if err != nil {
			continue
		}
		v.entries = append(v.entries, Entry{Index: rec.Index, Message: e.Message, Receipt: string(signed)})
		v.tree.Add(rec.Leaf())
	}
	t, _ := r.trustLocked(swarm)
	ws, keys, quorum := cosignersLocked(t)
	r.mu.Unlock()
	n := v.tree.Size()
	if n > 0 {
		root, _ := v.tree.Root(n)
		cp, err := r.signer.Checkpoint(MailboxOrigin(r.VKey(), swarm), n, root)
		if err == nil {
			copies := make([][]byte, len(ws))
			for i, w := range ws {
				// Asked from scratch: a witness that cosigned the true mailbox names its size, and the lie can't prove
				// it extends that.
				copies[i], _, _ = askWitness(w, cp, n, 0, func(n, m int64) (sumtlog.TreeProof, error) {
					return v.tree.ConsistencyProof(n, m)
				})
			}
			v.cp = tlog.MergeCosignatures(cp, copies...)
			if c := tlog.Cosigners(v.cp, keys); c > 0 {
				r.log.Printf("%s: the lie about the mailbox has %d of the %d cosignatures it needs", swarm, c, quorum)
			}
		}
	}
	faults.Lock()
	faults.views[r][swarm] = v
	faults.Unlock()
	return v
}
