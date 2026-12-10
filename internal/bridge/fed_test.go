package bridge

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// An exit below the newest anchor the parent holds isn't signed, and says why.
func TestExitKeepsTheParentsAnchor(t *testing.T) {
	b := &Bridge{parentAnchor: &ParentAnchor{Size: 40}}
	if !b.keepsAnchorLocked(40) || !b.keepsAnchorLocked(41) {
		t.Fatal("an exit at or past the anchor refused")
	}
	if b.keepsAnchorLocked(39) {
		t.Fatal("an exit below the anchor signed")
	}
	if len(b.alarms) != 1 || !strings.Contains(b.alarms[0], "ANCHOR: not signing the exit at base 39") {
		t.Fatalf("alarms %q", b.alarms)
	}
	if !(&Bridge{}).keepsAnchorLocked(1) {
		t.Fatal("a bridge with no parent refused an exit")
	}
}

// A parent's record that trails what its witnesses cosigned raises PARENT only once it has for ParentStaleAfter, and
// the alarm resolves once the record reaches the size first seen ahead of it.
func TestParentRecordFreshness(t *testing.T) {
	b := &Bridge{}
	t0 := time.Unix(1700000000, 0)
	open := func() []string {
		var out []string
		for i, a := range b.alarms {
			if _, done := b.resolved[i]; !done {
				out = append(out, a)
			}
		}
		return out
	}
	b.checkParentFreshLocked(10, 10, t0)
	b.checkParentFreshLocked(10, 20, t0)
	b.checkParentFreshLocked(10, 25, t0.Add(ParentStaleAfter/2))
	if len(open()) != 0 {
		t.Fatalf("a record a little behind raised %q", open())
	}
	b.checkParentFreshLocked(12, 30, t0.Add(ParentStaleAfter+time.Second))
	if a := open(); len(a) != 1 || !strings.Contains(a[0], "PARENT: the parent's host serves this swarm's record at "+
		"size 12, and its witnesses cosigned size 20") {
		t.Fatalf("alarms %q", a)
	}
	b.checkParentFreshLocked(20, 30, t0.Add(ParentStaleAfter+2*time.Second))
	if len(open()) != 0 || !b.parentBehind.since.IsZero() {
		t.Fatalf("a record that caught up left %q", open())
	}
}

func TestParentUnreadRaisesParent(t *testing.T) {
	b := &Bridge{cfg: Config{ParentURL: "http://parent.example/s/p"}}
	t0 := time.Unix(1700000000, 0)
	open := func() []string {
		var out []string
		for i, a := range b.alarms {
			if _, done := b.resolved[i]; !done {
				out = append(out, a)
			}
		}
		return out
	}
	b.parentUnreadLocked(t0, nil)
	b.parentUnreadLocked(t0.Add(ParentStaleAfter/2), nil)
	if len(open()) != 0 {
		t.Fatalf("a parent unread for a while raised %q", open())
	}
	b.parentUnreadLocked(t0.Add(ParentStaleAfter+time.Second), nil)
	if a := open(); len(a) != 1 || !strings.Contains(a[0], "PARENT: no host of the parent has served this swarm's "+
		"record") {
		t.Fatalf("alarms %q", a)
	}
	// A host that serves a record the bridge can't check under the keys it holds: the alarm says so, and why.
	b.parentUnreadLocked(t0.Add(ParentStaleAfter+2*time.Second),
		&parentUnchecked{errors.New("the checkpoint carries 0 of the 2 witness cosignatures it needs")})
	if a := open(); len(a) != 1 || !strings.Contains(a[0], "that checks under the parent's keys this bridge holds") ||
		!strings.Contains(a[0], "0 of the 2 witness cosignatures") {
		t.Fatalf("alarms %q", a)
	}
	b.parentUnread = time.Time{}
	b.checkParentFreshLocked(10, 10, t0.Add(ParentStaleAfter+2*time.Second))
	if len(open()) != 0 {
		t.Fatalf("a parent read again left %q", open())
	}
}

func TestParentHosts(t *testing.T) {
	policy := []byte(`{"standbys":[{"name":"a","url":"http://a.example:8092/"},{"name":"b","url":"http://b.example"}]}`)
	got := parentHosts(policy, "http://host.example/s/parent")
	if len(got) != 2 || got[0] != "http://a.example:8092/s/parent" || got[1] != "http://b.example/s/parent" {
		t.Fatalf("hosts %v", got)
	}
	if parentHosts(policy, "http://host.example/parent") != nil {
		t.Fatal("hosts for a URL with no swarm handle")
	}
}

// The parent's bridge checks fork evidence as the rules will before it sends child.fork: evidence of a child it doesn't
// have, of a child frozen already, or of two checkpoints one of which extends the other, is refused.
func TestForkEvidenceIsCheckedBeforeItIsSent(t *testing.T) {
	ch := fedtest.New("oas1"+strings.Repeat("c", 52), "oas1"+strings.Repeat("p", 52), "child", 3, 2, 0)
	ch.Sync()
	ch.Append("e", 4)
	a := ch.Checkpoint(2, 0)
	ch.Append("e", 3)
	ext := &fed.Fork{Child: ch.Swarm, A: string(a), B: string(ch.Checkpoint(2, 0)),
		Consistency: fed.EncodeProof(must(fed.ForkProof(4, ch.Size(), ch.Log)))}
	st := state.New()
	st.Rules = 6
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	if code, msg := apiCall(t, b, "POST", "/fork", ext); code != http.StatusBadRequest || !strings.Contains(msg,
		"isn't a child") {
		t.Fatalf("a stranger's evidence: %d %q", code, msg)
	}
	st.Children = map[string]*state.Child{ch.Swarm: {ID: ch.Swarm, Status: "active", Keys: ch.Keys()}}
	if code, msg := apiCall(t, b, "POST", "/fork", ext); code != http.StatusBadRequest || !strings.Contains(msg,
		"extends") {
		t.Fatalf("an extension as a fork: %d %q", code, msg)
	}
	st.Children[ch.Swarm].Status = "forked"
	if code, msg := apiCall(t, b, "POST", "/fork", ext); code != http.StatusBadRequest || !strings.Contains(msg,
		"is forked") {
		t.Fatalf("a frozen child: %d %q", code, msg)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The parent's bridge refusing an anchor of a child whose exits used up its standbys says why, and what to do.
func TestAnchorOfAChildWithoutStandbys(t *testing.T) {
	ch := fedtest.New("oas1"+strings.Repeat("c", 52), "oas1"+strings.Repeat("p", 52), "child", 3, 2, 0)
	ch.Sync()
	ch.Append("e", 4)
	st := state.New()
	st.Rules = 6
	st.Children = map[string]*state.Child{ch.Swarm: {ID: ch.Swarm, Status: "active", Keys: ch.Keys()}}
	b := &Bridge{st: st}
	_, err := b.AnchorAction(AnchorMaterial{Child: ch.Swarm, Checkpoint: string(ch.Checkpoint(2, 0)),
		Leaves: ch.AnchorLeaves()})
	if err == nil || !strings.Contains(err.Error(), "propose-standby") {
		t.Fatalf("an anchor without a standby's cosignature, of a child naming none: %v", err)
	}
}

// Material the parent's anchors would refuse for want of standby cosignatures says why, by what the policy names.
func TestStandbysShortSaysWhy(t *testing.T) {
	for _, c := range []struct {
		n, need, named int
		from           int64
		want           string
	}{
		{0, 1, 0, 40, "this swarm's policy names no standby (each exit spends one), and the parent's anchors need " +
			"the cosignatures of 1"},
		{0, 2, 1, 40, "names only one standby"},
		{1, 3, 2, 40, "names only 2 standbys"},
		{0, 1, 2, 40, "no standby of this swarm has cosigned a final checkpoint past size 40, the parent's last " +
			"anchor, yet"},
		{1, 2, 3, 40, "only one of this swarm's standbys has cosigned a final checkpoint past size 40"},
		{2, 3, 4, 40, "only 2 of this swarm's standbys have cosigned"},
		{0, 1, 2, 0, "no standby of this swarm has cosigned a final checkpoint yet"},
	} {
		if got := standbysShort(c.n, c.need, c.named, c.from).Error(); !strings.Contains(got, c.want) {
			t.Errorf("standbysShort(%d, %d, %d, %d) = %q, want %q in it", c.n, c.need, c.named, c.from, got, c.want)
		}
	}
}

// A policy.set raising anchor_standbys names the active children it would leave unanchorable; one that doesn't, none.
func TestFederationPolicyWarningNamesShortChildren(t *testing.T) {
	st := &state.State{Children: map[string]*state.Child{
		"oas1a": {ID: "oas1a", Name: "seals", Status: "active", Keys: fed.Keys{Standbys: make([]fed.Standby, 1)}},
		"oas1b": {ID: "oas1b", Name: "otters", Status: "active", Keys: fed.Keys{Standbys: make([]fed.Standby, 3)}},
		"oas1c": {ID: "oas1c", Name: "gone", Status: "retired"},
	}}
	got := FederationPolicyWarning(st, "policy.set", `{"federation":{"anchor_standbys":2}}`)
	if !strings.Contains(got, "seals (oas1a, 1)") || strings.Contains(got, "otters") || strings.Contains(got, "gone") ||
		!strings.Contains(got, "need 2 standby cosignatures") {
		t.Fatalf("warning %q", got)
	}
	for _, v := range []string{`{"federation":{}}`, `{"federation":{"anchor_standbys":1}}`, `{"listed":true}`} {
		if got := FederationPolicyWarning(st, "policy.set", v); got != "" {
			t.Fatalf("%s: warning %q", v, got)
		}
	}
	if got := FederationPolicyWarning(st, "goal.set", `{"federation":{"anchor_standbys":4}}`); got != "" {
		t.Fatalf("goal.set: warning %q", got)
	}
}
