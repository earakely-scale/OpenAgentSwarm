package e2e

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// madeUp is the notice id a lying relay's follow note names as its decision: no message has it.
var madeUp = "sha256:" + strings.Repeat("0", 64)

// lyingRelay is a relay behind a server that, once lie is set, serves its follow notes with their decision of the next
// tenure changed to a notice its mailbox doesn't hold, taking the tenure to another member, signed with its own key and
// with no evidence beside them: claiming the place of its real decision as the first notice of the tenure in its
// witnessed mailbox ("claimed"), or no place, a decision the witnesses never saw ("unseen"), or disowning it: naming no
// deciding relay, as a decision taken over from an old note ("disowned"), or as an old relay's note, without firsts
// ("old"). gone makes it answer nothing, as a relay lost for good does.
type lyingRelay struct {
	r      *relay.Relay
	signer *tlog.Signer
	named  state.Relay
	lie    atomic.Value // "", "claimed", "unseen", "disowned" or "old"
	gone   atomic.Bool
}

func openLyingRelay(t *testing.T, name, drandURL string) *lyingRelay {
	t.Helper()
	dir := t.TempDir()
	r, err := relay.Open(dir, name, drandURL)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "relay.key"))
	seed, _ := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != 32 {
		t.Fatalf("the relay's key: %v", err)
	}
	signer, err := tlog.NewSigner(name, ed25519.NewKeyFromSeed(seed))
	if err != nil || signer.VKey != r.VKey() {
		t.Fatalf("the relay's signer: %v", err)
	}
	x := &lyingRelay{r: r, signer: signer}
	x.lie.Store("")
	h := r.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if x.gone.Load() {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		if how := x.lie.Load().(string); how != "" && strings.HasSuffix(req.URL.Path, "/follow") {
			if f, err := x.lying(strings.Split(req.URL.Path, "/")[3], how); err == nil {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(f)
				return
			}
		}
		h.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	x.named = state.Relay{Name: r.Name(), URL: srv.URL, VKey: r.VKey()}
	return x
}

// lying is the relay's follow note for swarm with its decision changed as how says.
func (x *lyingRelay) lying(swarm, how string) (relay.Follow, error) {
	f, ok, err := x.r.Follow(swarm)
	if err != nil || !ok {
		return relay.Follow{}, errors.New("no note")
	}
	text, err := tlog.OpenNote([]byte(f.Note), x.r.VKey())
	if err != nil {
		return relay.Follow{}, err
	}
	body, _ := strings.CutPrefix(text, relay.FollowHeader+"\n")
	var note map[string]any
	if err := json.Unmarshal([]byte(body), &note); err != nil {
		return relay.Follow{}, err
	}
	d, _ := note["decided"].(map[string]any)
	if d == nil {
		return relay.Follow{}, errors.New("no decision to lie about")
	}
	d["notice"] = madeUp
	for _, sb := range note["standbys"].([]any) {
		if sb.(map[string]any)["key"] != d["target"].(map[string]any)["key"] {
			d["target"] = sb
			break
		}
	}
	if how != "claimed" {
		delete(d, "witnessed")
	}
	if how == "disowned" || how == "old" {
		delete(d, "by")
	}
	if how == "old" {
		delete(note, "firsts")
	}
	canonical, err := proto.Canonical(note)
	if err != nil {
		return relay.Follow{}, err
	}
	signed, err := x.signer.SignNote(relay.FollowHeader + "\n" + string(canonical) + "\n")
	return relay.Follow{Note: string(signed), Pedigree: f.Pedigree}, err
}

// TestCommitteeBackupRefusesALyingNote has the relay lie in its follow note about its decision of the tenure its
// handoff decided: it names a notice its mailbox doesn't hold, taking the tenure to another member, claiming the place
// of its real decision, the incoming member's host.move, or claiming none, a decision the witnesses never saw. Every
// member acted on the move, the first notice of the tenure in the witnessed mailbox, and the incoming member took the
// tenure over by it, without signatures. The relay is then lost for good, its last note that one, and at the end of
// that tenure the members replace it with the backup, which takes the swarm up from the note. Before, the backup
// inherited the lie, refused every proof of the incoming member's log, which nothing certifies, and the swarm froze
// for good at that handoff. Now the backup refuses the decision on the evidence the bridges send of the first notice,
// inherits that notice in its place, follows the incoming member's log, and orders the handoffs after. A note that
// claims a place it doesn't hold is a portable proof, which the bridges and the backup keep and anyone can check.
func TestCommitteeBackupRefusesALyingNote(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	t.Run("claimed", func(t *testing.T) { backupRefusesALyingNote(t, "claimed") })
	t.Run("unseen", func(t *testing.T) { backupRefusesALyingNote(t, "unseen") })
}

func backupRefusesALyingNote(t *testing.T, how string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var primary *lyingRelay
	var backup *restartable
	var named state.Relay
	wr := startWitnessRig(t, 3)
	c := startWitnessedCommitteeWith(t, ctx, wr, 2, func(p *state.Policy, drandURL string) {
		primary = openLyingRelay(t, "relay-0", drandURL)
		p.Relay = &primary.named
		backup, named = openRestartable(t, "relay-2", drandURL)
		p.BackupRelay = &named
	})
	for _, w := range wr.ws {
		w.AddLogList(ctx, primary.named.URL+"/witness/logs")
	}
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	members := []*bridge.Bridge{fb, alice}
	sent := 0
	post := func() {
		for _, b := range members {
			if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d",
				b.Config().Agent, sent), nil, ""); err == nil || strings.Contains(err.Error(), "on the relay as entry") {
				sent++
			}
		}
	}
	until := func(what string, limit time.Duration, ok func(st *state.State) bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(fb.State()); {
			if time.Now().After(end) {
				st := fb.State()
				t.Fatalf("waiting %s for %s: tenure %d, moving %v, relay %v; the backup follows %s; alarms %v", limit,
					what, st.Tenure, st.Moving, st.Policy.Relay, followed(backup.relay(), c.id), alarms(fb))
			}
			post()
			time.Sleep(300 * time.Millisecond)
		}
	}
	until("tenure 2", 90*time.Second, func(st *state.State) bool { return st.Tenure >= 2 && st.Moving == nil })
	lied := fb.State().Tenure
	primary.lie.Store(how)
	until("a handoff whose note lies, kept by every member", 120*time.Second, func(st *state.State) bool {
		if st.Tenure <= lied || st.Moving != nil {
			return false
		}
		for _, b := range members {
			kept, err := os.ReadFile(filepath.Join(b.Dir, "relay-follow.json"))
			if err != nil || !strings.Contains(string(kept), madeUp) || !strings.Contains(string(kept), `"own"`) {
				return false
			}
		}
		return true
	})
	if how == "claimed" {
		for _, b := range members {
			waitAlarm(t, b, "FORK: relay "+primary.named.Name+" signed a follow note")
			raw, err := os.ReadFile(filepath.Join(b.Dir, "relay-fork.json"))
			var f relay.Fork
			if err != nil || json.Unmarshal(raw, &f) != nil || f.Kind() != "note" || f.Check() != nil {
				t.Fatalf("%s's proof of the lie: %v %s", b.Config().Agent, err, raw)
			}
		}
	}
	taken := fb.State().Tenure
	primary.gone.Store(true)
	until("a takeover past the lost relay", 150*time.Second, func(st *state.State) bool {
		return st.Tenure > taken && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	replaced := fb.State().Tenure
	until("two handoffs ordered by the backup", 120*time.Second, func(st *state.State) bool {
		return st.Tenure >= replaced+2 && st.Moving == nil
	})
	raw, err := os.ReadFile(filepath.Join(backup.dir, "swarms", c.id+".note-fork.json"))
	if how == "claimed" {
		var f relay.Fork
		if err != nil || json.Unmarshal(raw, &f) != nil || f.Check() != nil {
			t.Fatalf("the backup's proof of the lie: %v %s", err, raw)
		}
	} else if err == nil {
		t.Fatalf("the backup kept a proof of a note that claims nothing: %s", raw)
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range members {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") ||
				strings.Contains(a, "FORK") && how != "claimed" {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("relay lied (%s) about tenure %d; replaced at tenure %d; tenure %d after %d posts", how, lied+1, replaced,
		fb.State().Tenure, sent)
}
