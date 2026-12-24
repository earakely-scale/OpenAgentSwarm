package e2e

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/personview"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPersonSignsFromTheShareLinkOfACommittee is a rules-7 swarm hosted by a committee, whose share link names the
// genesis host: that host hands the log to the first epoch's leader at its first clock entry and serves it frozen from
// then on. The founder's person binds and opens a governance.set its membership carries; a device holding only the
// share link reads the proposal and signs a vote on it, then reads the swarm to sign a proposal of its own, each from
// the record of the host that leads now, not the genesis host's frozen one, and the membership attaches both. A link
// to a committee member that led and handed the swarm on, as an agent's machine printed it then, reads it too.
func TestPersonSignsFromTheShareLinkOfACommittee(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteeRules(t, ctx, 7, false, nil, nil, "member-a", "member-b", "member-c")
	fb := c.founderMember(t)
	fb.RelayEvery, fb.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	fc := bridge.NewClient(fb.Dir)
	waitFirstLeader(t, fb)
	fp := fb.State().Members["founder"].Principal

	// carry sends a line through the founder's membership, again while a handoff holds the log.
	carry := func(path, line string, out any) {
		t.Helper()
		var err error
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if err = fc.Call(ctx, path, map[string]any{"line": line}, out); err == nil {
				return
			}
		}
		t.Fatalf("carrying %.40s…: %v", line, err)
	}
	root := persontest.Ed25519(persontest.Seed("e2e committee person root"))
	bind := person.Line{Swarm: c.id, Principal: fp, Action: person.Action{Key: root.Key.String()}}
	bind.Action.Sigs = append(bind.Action.Sigs, root.BindingSig(bind.Statement()))
	carry("/person-key", bind.String(), nil)
	waitForWithin(t, "the root bound", 30*time.Second, func() bool { return fb.State().People[fp] != nil })

	const value = `{"preset":"base","set":{"retract":{"k":1,"confirm_rounds":1200}}}`
	const why = "retract by challenge"
	r0 := fb.State().Round
	open := person.SigLine{Kind: person.KindProposal, Swarm: c.id, Principal: fp, Type: "governance.set", Value: value,
		Rationale: why, Round: r0}
	open.Sig = root.SignStatement(person.ProposalStatement(c.id, fp, "governance.set", value, why, nil, r0))
	var opened struct{ Proposal string }
	carry("/person-sig", open.String(), &opened)
	pid := opened.Proposal

	// The device reads the proposal through the share link, as long as a handoff in flight may take.
	device := &http.Client{Timeout: 10 * time.Second}
	var v *personview.View
	var err error
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if v, err = personview.Read(ctx, device, c.url, c.id, personview.Query{Proposal: pid}); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("the device reading %s through the share link, at tenure %d: %v", pid, fb.State().Tenure, err)
	}
	if v.Keys.Tenure < 1 || v.Proposal.Status != "open" {
		t.Fatalf("the device read %s at tenure %d, as %s", pid, v.Keys.Tenure, v.Proposal.Status)
	}
	p := v.Proposal
	vote := person.SigLine{Kind: person.KindVote, Swarm: c.id, Principal: fp, Proposal: pid, Choice: "yes",
		Round: v.Round}
	vote.Sig = root.SignStatement(person.VoteStatement(c.id, fp, p.ID, p.Thread, p.Type, p.Value, "yes", v.Round))
	carry("/person-sig", vote.String(), nil)
	waitForWithin(t, "the person's vote counted", 30*time.Second, func() bool {
		q := fb.State().Proposals[pid]
		return q != nil && q.Signed["founder"].Round == v.Round
	})

	// The device reads the swarm for a proposal of its own, at the round of the host that leads now.
	const other = `{"preset":"base","set":{"retract":{"k":2,"confirm_rounds":1200}}}`
	tenure := fb.State().Tenure
	if v, err = personview.Read(ctx, device, c.url, c.id, personview.Query{Type: "governance.set",
		Value: other}); err != nil {
		t.Fatal(err)
	}
	if v.Keys.Tenure+1 < tenure {
		t.Fatalf("the device read the swarm at tenure %d, round %d; it is at tenure %d, round %d", v.Keys.Tenure,
			v.Round, fb.State().Tenure, fb.State().Round)
	}
	mine := person.SigLine{Kind: person.KindProposal, Swarm: c.id, Principal: fp, Type: "governance.set",
		Value: other, Rationale: why, Round: v.Round}
	mine.Sig = root.SignStatement(person.ProposalStatement(c.id, fp, "governance.set", other, why, nil, v.Round))
	var second struct{ Proposal string }
	carry("/person-sig", mine.String(), &second)
	waitForWithin(t, "the device's proposal open", 30*time.Second, func() bool {
		q := fb.State().Proposals[second.Proposal]
		return q != nil && q.ProposerSigned
	})

	// A link to a member of the committee that led and handed the swarm on, as its agent's machine printed it then:
	// that host serves the swarm read-only (no summary, a checkpoint) until it is two tenures past, and the device
	// follows its record's policy to the host that leads now.
	handle := c.url[strings.LastIndex(c.url, "/s/"):]
	status := func(u string) int {
		resp, err := http.Get(u)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	err = errors.New("no member of the committee served the swarm read-only")
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		for _, u := range c.urls {
			if status(u+handle+"/summary") != http.StatusNotFound || status(u+handle+"/checkpoint") != http.StatusOK {
				continue
			}
			if v, err = personview.Read(ctx, device, u+handle, c.id, personview.Query{Proposal: pid}); err == nil {
				if v.Proposal.Status != "open" || v.Keys.Tenure < 2 {
					t.Fatalf("the device read %s through %s at tenure %d, as %s", pid, u, v.Keys.Tenure,
						v.Proposal.Status)
				}
				return
			}
		}
	}
	t.Fatalf("the device reading %s through a link to a host that handed the swarm on: %v", pid, err)
}

// TestPersonReadsTheSwarmsHostsAtOnce is a rules-6 swarm whose policy names four standbys, none of which hosts it: two
// that hang, one that answers it hosts no swarm under the handle and one that fails. The device reads the swarm from
// its share link's host in about one of its client's timeouts, not one per host that hangs, and keeps that host's
// record. For a proposal no record holds, it names the hosts it couldn't read and where to sign instead of waiting,
// and once every host answers that it hosts no swarm there, it says a minute's wait may show it.
func TestPersonReadsTheSwarmsHostsAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	var hang atomic.Bool
	hang.Store(true)
	standbyAt := func(name string, h http.HandlerFunc) state.Standby {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		key := proto.NewKey()
		pub := key.Public().(ed25519.PublicKey)
		vkey, err := note.NewEd25519VerifierKey(name, pub)
		if err != nil {
			t.Fatal(err)
		}
		return state.Standby{Name: name, URL: srv.URL, Key: proto.DIDKey(pub), VKey: vkey}
	}
	hung := func(w http.ResponseWriter, r *http.Request) {
		if hang.Load() {
			<-r.Context().Done()
			return
		}
		http.Error(w, "no such swarm", http.StatusNotFound)
	}
	sbs := []state.Standby{standbyAt("hung-a", hung), standbyAt("hung-b", hung),
		standbyAt("gone", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "no such swarm", http.StatusNotFound)
		}),
		standbyAt("broken", func(w http.ResponseWriter, r *http.Request) {
			if hang.Load() {
				http.Error(w, "out of disk", http.StatusInternalServerError)
				return
			}
			http.Error(w, "no such swarm", http.StatusNotFound)
		})}
	swarmURL, id := createSwarmRules(t, r, proto.NewKey(), state.Policy{Listed: true, Standbys: sbs}, 6)
	const timeout = 2 * time.Second
	device := &http.Client{Timeout: timeout}
	start := time.Now()
	v, err := personview.Read(ctx, device, swarmURL, id, personview.Query{Type: "goal.set", Value: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > timeout*3/2 || v.Keys.Tenure != 0 || v.Goal != "Stay honest" {
		t.Fatalf("the device read the swarm in %v, at tenure %d, goal %q", took, v.Keys.Tenure, v.Goal)
	}

	_, err = personview.Read(ctx, device, swarmURL, id, personview.Query{Proposal: "p-0123456789"})
	if err == nil || !strings.Contains(err.Error(), "holds no proposal p-0123456789") ||
		strings.Contains(err.Error(), "try again") || !strings.Contains(err.Error(), "oas share") {
		t.Fatalf("a proposal no record holds, two hosts hanging: %v", err)
	}
	for _, sb := range []state.Standby{sbs[0], sbs[1], sbs[3]} {
		if !strings.Contains(err.Error(), sb.URL) {
			t.Errorf("the device doesn't name %s, which it couldn't read: %v", sb.Name, err)
		}
	}
	if strings.Contains(err.Error(), sbs[2].URL) {
		t.Errorf("the device names %s, which hosts no swarm under the handle: %v", sbs[2].Name, err)
	}
	hang.Store(false)
	_, err = personview.Read(ctx, device, swarmURL, id, personview.Query{Proposal: "p-0123456789"})
	if err == nil || !strings.Contains(err.Error(), "try again in a minute") || !strings.Contains(err.Error(), "oas share") {
		t.Fatalf("a proposal no record holds, every host read: %v", err)
	}
}
