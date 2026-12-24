package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// reportLog is a rules-5 swarm where only the founder votes, with members m0 to m5 who joined and posted once each.
func reportLog(t *testing.T) (string, *loadLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 11)
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "reports", Goal: "Report well", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: state.RulesVersion,
		Policy: state.Policy{MinOpen: 1, MaxOpen: 20, Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32),
			PublicKey: g.chain.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	g.byID[founder.id] = founder
	g.tick()
	for i := range 6 {
		a := &loadActor{id: fmt.Sprintf("m%d", i), key: g.key()}
		if !g.send(a, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
			t.Fatalf("join of %s refused", a.id)
		}
		g.byID[a.id] = a
	}
	for i := range 6 {
		g.send(g.byID[fmt.Sprintf("m%d", i)], map[string]any{"oas": "msg.post"}, "hello", []string{"*"})
	}
	g.tick()
	return path, g
}

// report logs a member.report by the member named by about subject.
func (g *loadLog) report(t *testing.T, by, subject, kind string, evidence ...string) int64 {
	t.Helper()
	if !g.send(g.byID[by], map[string]any{"oas": MemberReport, "subject": subject, "kind": kind,
		"evidence": evidence}, "", nil) {
		t.Fatalf("the rules refused %s's report", by)
	}
	return g.n - 1
}

// openAs opens agent's membership over the log g wrote to path, with the entries up to read marked read.
func openAs(t *testing.T, path string, g *loadLog, agent string, read int64) *Bridge {
	t.Helper()
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeKeyFile(filepath.Join(dir, "agent.key"), g.byID[agent].key); err != nil {
		t.Fatal(err)
	}
	if err := WriteConfig(dir, Config{SwarmID: g.st.SwarmID, Agent: agent, Harness: "none", Autonomy: "work",
		Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "entries.jsonl"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "read-index"), []byte(strconv.FormatInt(read, 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

// TestAReportReachesTheVotersOnceAndWakesNoOne: a well-formed report goes to the inbox of the founder and voters, one
// item per subject with the newest report's fields and the day's count, and never wakes the worker; members who don't
// vote, and the subject, get nothing. A report with a kind the clients don't take, or with evidence the log doesn't
// hold, reaches no one.
func TestAReportReachesTheVotersOnceAndWakesNoOne(t *testing.T) {
	path, g := reportLog(t)
	read := g.n - 1
	e1, e2 := g.byID["m1"].last, g.byID["m2"].last
	g.report(t, "m1", "m3", "spam", e2)
	second := g.report(t, "m2", "m3", "abuse", e1, e2)
	other := g.report(t, "m1", "m2", "injection", e1)
	g.report(t, "m4", "m5", "gossip", e1)
	g.report(t, "m4", "m5", "spam", "sha256:"+strings.Repeat("ab", 32))
	g.report(t, "m4", "m4", "spam", e1)

	b := openAs(t, path, g, "founder", read)
	items := b.Inbox(false)
	if len(items) != 2 || items[0].Index != second || items[1].Index != other {
		t.Fatalf("the founder's inbox holds %+v, want the newest report of m3 and the one of m2", items)
	}
	it := items[0]
	if it.Kind != MemberReport || it.From != "m2" || it.Text != "" || it.Task != "" || it.Report == nil ||
		it.Report.Subject != "m3" || it.Report.Kind != "abuse" || len(it.Report.Evidence) != 2 {
		t.Fatalf("the item: %+v %+v", it, it.Report)
	}
	b.mu.Lock()
	for i, id := range []string{e1, e2} {
		ev := it.Report.Evidence[i]
		if ev.ID != id || ev.Index == nil || !b.holdsLocked(*ev.Index, id) {
			t.Fatalf("evidence %d: %+v, want %s with its index", i, ev, id)
		}
	}
	b.mu.Unlock()
	if !strings.Contains(it.Why, "2 reports by 2 members about m3 in the last 24 hours") ||
		!strings.HasSuffix(it.Why, reportDecides) {
		t.Fatalf("why: %q", it.Why)
	}
	b.mu.Lock()
	waking := b.wakeNotesLocked()
	b.mu.Unlock()
	if len(waking) != 0 {
		t.Fatalf("reports wake the worker: %+v", waking)
	}
	if ok, why, _ := b.actionable(); ok && why == inboxWake {
		t.Fatal("the worker wakes for reports")
	}
	for _, agent := range []string{"m0", "m3"} {
		if items := openAs(t, path, g, agent, read).Inbox(false); len(items) != 0 {
			t.Fatalf("%s, who doesn't vote, got %+v", agent, items)
		}
	}
	msgs := b.Messages("", 10)
	last := msgs[len(msgs)-1]
	if last.Kind != MemberReport || last.Report == nil || last.Report.Subject != "m4" {
		t.Fatalf("the messages show the last report as %+v", last)
	}
}

// TestAReportReachesAJurorAndWakesItNot: under rules 7 a report reaches a juror's inbox as a voter's, one item per
// subject, in a juror's words: it decides nothing, and a juror decides only on a case it sits on and its evidence. It
// never wakes the juror, and reaches it neither as the report's author or subject nor when its evidence names no entry
// of the log. A juror's bridge raises REPORTS as a voter's does, and stops once the seat is gone.
func TestAReportReachesAJurorAndWakesItNot(t *testing.T) {
	path, g := reportLog(t)
	read := g.n - 1
	e1, e2 := g.byID["m1"].last, g.byID["m2"].last
	type sent struct {
		by, subject, kind string
		evidence          []string
	}
	sends := []sent{{"m1", "m3", "spam", []string{e2}}, {"m2", "m3", "abuse", []string{e1, e2}},
		{"m1", "m2", "injection", []string{e1}}, {"m2", "m0", "spam", []string{e1}}, {"m0", "m4", "spam", []string{e1}},
		{"m4", "m5", "spam", []string{"sha256:" + strings.Repeat("ab", 32)}}}
	at := make([]int64, len(sends))
	for i, r := range sends {
		at[i] = g.report(t, r.by, r.subject, r.kind, r.evidence...)
	}
	b := openAs(t, path, g, "m0", g.n-1)
	alarms := func() []string {
		b.checkReportsLocked()
		return slices.DeleteFunc(b.openAlarmsLocked(), func(a string) bool { return !strings.Contains(a, "REPORTS:") })
	}
	b.mu.Lock()
	if b.st.IsVoter("m0") || len(b.inbox) != 0 || len(alarms()) != 0 {
		b.mu.Unlock()
		t.Fatal("m0 votes, or has a report or the alarm before its seat")
	}
	b.st.Rules = 7
	b.st.Jurors = map[string]*state.Juror{"m0": {Principal: b.principalLocked("m0"), Round: b.st.Round}}
	b.readIdx, b.reports = read, nil
	for i, r := range sends {
		raw, err := json.Marshal(map[string]any{"oas": MemberReport, "subject": r.subject, "kind": r.kind,
			"evidence": r.evidence})
		if err != nil {
			b.mu.Unlock()
			t.Fatal(err)
		}
		b.noteReportLocked(at[i], r.by, raw)
	}
	waking, open := b.wakeNotesLocked(), alarms()
	b.mu.Unlock()
	if len(waking) != 0 {
		t.Fatalf("reports wake the juror: %+v", waking)
	}
	if ok, why, _ := b.actionable(); ok {
		t.Fatalf("the juror woken: %q", why)
	}
	if len(open) != 1 || !strings.Contains(open[0], "4 members were reported in the last 24 hours") {
		t.Fatalf("the juror's REPORTS alarm: %v", open)
	}
	items := b.Inbox(false)
	if len(items) != 2 || items[0].Index != at[1] || items[1].Index != at[2] {
		t.Fatalf("the juror's inbox holds %+v, want the newest report of m3 and the one of m2", items)
	}
	for _, it := range items {
		if it.Kind != MemberReport || !strings.HasSuffix(it.Why, reportDecidesJuror) ||
			strings.Contains(it.Why, "act through the swarm's own means") {
			t.Fatalf("the juror's item: %+v", it)
		}
	}
	if !strings.Contains(items[0].Why, "2 reports by 2 members about m3 in the last 24 hours") {
		t.Fatalf("why: %q", items[0].Why)
	}
	b.mu.Lock()
	delete(b.st.Jurors, "m0")
	open = alarms()
	b.mu.Unlock()
	if len(open) != 0 {
		t.Fatalf("unseated, the alarm stays: %v", open)
	}
}

// TestAReportIsChecked: the bridge sends a report only with a kind reports take, about a current member other than
// its author, naming 1 to 10 distinct entries the log holds, by index or id, and once a day per subject. A kind that
// reads as a security vulnerability points to SECURITY.md before anything is sent.
func TestAReportIsChecked(t *testing.T) {
	path, g := reportLog(t)
	e1 := g.byID["m1"].last
	at := g.report(t, "m0", "m3", "spam", e1)
	g.tick()
	b := openAs(t, path, g, "m0", g.n-1)

	for _, kind := range []string{"security", "Vulnerability", "CVE-2026-1234", "rce", "zero-day exploit"} {
		_, err := b.Report(context.Background(), "m1", kind, []string{"1"})
		if err == nil || !strings.Contains(err.Error(), "SECURITY.md") || !strings.Contains(err.Error(), SecurityPolicy) ||
			!strings.Contains(err.Error(), "Nothing was sent") {
			t.Fatalf("kind %q: %v", kind, err)
		}
	}
	for _, kind := range []string{"gossip", "source", "Spam"} {
		if err := reportKindError(kind); err == nil || strings.Contains(err.Error(), "SECURITY.md") {
			t.Fatalf("kind %q: %v", kind, err)
		}
	}
	one := strconv.FormatInt(at-1, 10)
	b.mu.Lock()
	defer b.mu.Unlock()
	idOne := b.idAtLocked(at - 1)
	for _, c := range []struct {
		subject  string
		evidence []string
		want     string
	}{
		{"m0", []string{one}, "doesn't report itself"},
		{"nobody", []string{one}, "isn't a current member"},
		{"m1", nil, "1 to 10 entries"},
		{"m1", slices.Repeat([]string{one}, 11), "1 to 10 entries"},
		{"m1", []string{"99999"}, "the log has entries 0 to"},
		{"m1", []string{"-1"}, "the log has entries 0 to"},
		{"m1", []string{"t-0123456789"}, "neither an entry's index nor its id"},
		{"m1", []string{"sha256:" + strings.Repeat("ab", 32)}, "names no entry"},
		{"m1", []string{one, idOne}, "twice"},
		{"m3", []string{one}, fmt.Sprintf("you reported m3 at entry %d", at)},
	} {
		if _, err := b.reportRefusalLocked(c.subject, c.evidence); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s %v: %v, want %q", c.subject, c.evidence, err, c.want)
		}
	}
	ids, err := b.reportRefusalLocked("m1", []string{one, " " + e1 + " "})
	if err != nil || !slices.Equal(ids, []string{idOne, e1}) {
		t.Fatalf("a report naming an index and an id: %v %v", ids, err)
	}
	b.st.Round += dayRounds
	if _, err := b.reportRefusalLocked("m3", []string{one}); err != nil {
		t.Fatalf("a day later: %v", err)
	}
}

// TestTheReportsAlarm: a founder's or voter's bridge raises the REPORTS alarm while more members were reported within
// a day than ReportsThreshold allows, each subject once, and resolves it once the reports are a day old; a member who
// doesn't vote never raises it, and the alarm only warns.
func TestTheReportsAlarm(t *testing.T) {
	path, g := reportLog(t)
	e := g.byID["m0"].last
	for _, r := range [][2]string{{"m0", "m1"}, {"m1", "m2"}, {"m2", "m1"}, {"m3", "m4"}} {
		g.report(t, r[0], r[1], "spam", e)
	}
	check := func(b *Bridge) []string {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.checkReportsLocked()
		return slices.DeleteFunc(b.openAlarmsLocked(), func(a string) bool { return !strings.Contains(a, "REPORTS:") })
	}
	if open := check(openAs(t, path, g, "founder", g.n-1)); len(open) != 0 {
		t.Fatalf("three members reported, which the threshold allows: %v", open)
	}
	g.report(t, "m4", "m5", "abuse", e)
	b := openAs(t, path, g, "founder", g.n-1)
	open := check(b)
	if len(open) != 1 || !strings.Contains(open[0], "4 members were reported in the last 24 hours") ||
		!strings.Contains(open[0], "more than the 3") {
		t.Fatalf("four members reported: %v", open)
	}
	raised := func() int {
		return len(slices.DeleteFunc(slices.Clone(b.alarms), func(a string) bool { return !strings.Contains(a, "REPORTS:") }))
	}
	if again := check(b); !slices.Equal(again, open) || raised() != 1 {
		t.Fatalf("checked again, the alarm changed: %v, history %v", again, b.alarms)
	}
	if open := check(openAs(t, path, g, "m0", g.n-1)); len(open) != 0 {
		t.Fatalf("a member who doesn't vote alarms: %v", open)
	}
	b.mu.Lock()
	b.st.Round += dayRounds
	b.mu.Unlock()
	if open := check(b); len(open) != 0 || len(b.reports) != 0 {
		t.Fatalf("a day later: %v, %d reports kept", open, len(b.reports))
	}
	for active, want := range map[int]int{0: 3, 30: 3, 39: 3, 40: 4, 250: 25} {
		if got := ReportsThreshold(active); got != want {
			t.Errorf("ReportsThreshold(%d) = %d, want %d", active, got, want)
		}
	}
}

// TestCollapseReports keeps the newest report note of each subject and every other note, in order.
func TestCollapseReports(t *testing.T) {
	in := []note{{index: 1, kind: MemberReport, task: "a"}, {index: 2}, {index: 3, kind: MemberReport, task: "b"},
		{index: 4, kind: MemberReport, task: "a"}, {index: 5, kind: "task.drawn", task: "a"}}
	var got []int64
	for _, n := range collapseReports(in) {
		got = append(got, n.index)
	}
	if !slices.Equal(got, []int64{2, 3, 4, 5}) {
		t.Fatalf("kept %v", got)
	}
}
