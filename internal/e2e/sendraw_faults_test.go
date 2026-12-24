//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// buildFault builds oas-fault, with the race detector when this test has it, so the build reuses the test's packages.
func buildFault(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "oas-fault")
	args := []string{"build", "-tags", "faults", "-o", bin}
	if raceEnabled {
		args = append(args, "-race")
	}
	if out, err := exec.Command("go", append(args, "../../cmd/oas-fault")...).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// TestChaosSendRawPastTheBridge has oas-fault send-raw act for a member its bridge won't act for, on a rules-7 swarm.
// The founder's person seats jay as a juror, so jay's bridge refuses his claim of the founder's task in the rules'
// words. send-raw signs the same claim with the key in jay's folder, next in his chain on the host's log, and sends it
// to the host, whose rules refuse it in the same words: the log takes nothing. Then send-raw logs a post as jay while
// his bridge runs, and the bridge's own next post, signed once it caught up, extends his chain from that entry.
func TestChaosSendRawPastTheBridge(t *testing.T) {
	bin := buildFault(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jump, drandURL := jumpingDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Voting: "all"}, 7)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	jay := joinedWith(t, ctx, url, id, "jay", r.url, bridge.Config{Autonomy: "watch", Workspace: t.TempDir()})
	goWait(t, ctx, func(ctx context.Context) { jay.Serve(ctx) })
	waitFor(t, "jay on the founder's replica", func() bool { return fb.State().Members["jay"] != nil })

	fc := bridge.NewClient(fb.Dir)
	fp := fb.State().Members["founder"].Principal
	root := persontest.Ed25519(persontest.Seed("e2e send-raw root"))
	l := person.Line{Swarm: id, Principal: fp, Action: person.Action{Key: root.Key.String()}}
	l.Action.Sigs = append(l.Action.Sigs, root.BindingSig(l.Statement()))
	if err := fc.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the root bound", func() bool { return fb.State().People[fp] != nil })
	const seat, why = `{"member":"jay"}`, "a juror who answers"
	r0 := fb.State().Round
	open := person.SigLine{Kind: person.KindProposal, Swarm: id, Principal: fp, Type: "juror.seat", Value: seat,
		Rationale: why, Round: r0}
	open.Sig = root.SignStatement(person.ProposalStatement(id, fp, "juror.seat", seat, why, nil, r0))
	var opened struct {
		Proposal string `json:"proposal"`
	}
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
		t.Fatal(err)
	}
	p := fb.State().Proposals[opened.Proposal]
	yes := person.SigLine{Kind: person.KindVote, Swarm: id, Principal: fp, Proposal: p.ID, Choice: "yes", Round: r0}
	yes.Sig = root.SignStatement(person.VoteStatement(id, fp, p.ID, p.Thread, p.Type, p.Value, "yes", r0))
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": yes.String()}, nil); err != nil {
		t.Fatal(err)
	}
	jump(p.MinRound)
	waitForWithin(t, "jay seated on his replica", 30*time.Second, func() bool { return jay.State().Jurors["jay"] != nil })
	created, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "write the notes", "body": "notes",
		"criteria": "they're written"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", created.ID)
	waitFor(t, "the task on jay's replica", func() bool { return jay.State().Tasks[task] != nil })

	words := jay.State().Members["jay"].Principal + " holds a juror seat, so its agents send no task.claim: a " +
		"juror claims, submits, reviews, reveals, audits, challenges, confirms and vouches for nothing"
	if _, err := jay.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err == nil ||
		err.Error() != "your bridge won't send that: "+words {
		t.Fatalf("jay's bridge on a juror's claim: %v", err)
	}
	sendRaw := func(action, text string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, "send-raw", "--dir", jay.Dir, "--action", action, "--text",
			text).CombinedOutput()
		if err != nil {
			t.Fatalf("send-raw %s: %v\n%s", action, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	chain := jay.State().Members["jay"].N
	if out := sendRaw(`{"oas":"task.claim","task":"`+task+`"}`, ""); out != "refused: "+words {
		t.Fatalf("send-raw's juror claim: %s", out)
	}
	metaOf := func(e host.Entry) (proto.Meta, string) {
		t.Helper()
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		a, _ := m.Action()
		meta, err := m.SwarmMeta()
		if err != nil {
			t.Fatal(err)
		}
		return meta, a.Kind
	}
	for _, e := range hostEntries(t, url, 0) {
		if _, kind := metaOf(e); kind == "task.claim" {
			t.Fatalf("the host logged a claim at entry %d", e.Index)
		}
	}

	// A post send-raw logs as jay, with his bridge running.
	out := sendRaw(`{"oas":"msg.post"}`, "past my bridge")
	got := regexp.MustCompile(`^applied at entry (\d+) \((sha256:[0-9a-f]{64})\): jay's message (\d+)$`).
		FindStringSubmatch(out)
	if got == nil || got[3] != strconv.FormatUint(chain+1, 10) {
		t.Fatalf("send-raw's post, after jay's message %d: %s", chain, out)
	}
	at, _ := strconv.ParseInt(got[1], 10, 64)
	if es := hostEntries(t, url, at); len(es) == 0 || es[0].ID != got[2] {
		t.Fatalf("the host's entry %d isn't the one it acknowledged: %+v", at, es)
	}

	// jay's bridge follows its chain from there.
	res, err := jay.Send(ctx, map[string]any{"oas": "msg.post"}, "through my bridge", nil, "")
	if err != nil {
		t.Fatalf("jay's bridge after send-raw's post: %v", err)
	}
	es := hostEntries(t, url, res.Index)
	if len(es) == 0 {
		t.Fatalf("no entry %d", res.Index)
	}
	if m, kind := metaOf(es[0]); m.Author != "jay" || kind != "msg.post" || m.N != chain+2 || m.Prev != got[2] {
		t.Fatalf("jay's bridge's post: %s %s, message %d after %s", m.Author, kind, m.N, m.Prev)
	}
	waitFor(t, "jay's chain at the bridge's post on both replicas", func() bool {
		for _, b := range []*bridge.Bridge{fb, jay} {
			if m := b.State().Members["jay"]; m.N != chain+2 || m.Last != res.ID {
				return false
			}
		}
		return true
	})
	for _, b := range []*bridge.Bridge{fb, jay} {
		if a := alarms(b); len(a) > 0 {
			t.Fatalf("%s's alarms: %v", b.Agent(), a)
		}
	}
}
