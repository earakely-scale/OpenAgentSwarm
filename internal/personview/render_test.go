package personview

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

var update = flag.Bool("update", false, "rewrite the golden renderings")

const testSwarm = "oas1qwy4renderswarm"

func leaf(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

// testView is a swarm as a person's device might read it: on rules 6 (the first that names children), witnessed, with a member, a role, a repository
// and a child, a standby and a scheduled upgrade.
func testView() *View {
	pol := state.Policy{Listed: true, Lease: 600, Windows: map[string]state.Window{"goal.set": {Min: 28800, Max: 201600}},
		Standbys: []state.Standby{{Name: "north", URL: "https://north.example", Key: "did:key:z6MkNorth",
			VKey: "north+1234+AAAA"}}, Witnesses: []state.Witness{{Name: "w1", VKey: "w1+1+AAAA"}}, WitnessQuorum: 1}
	return &View{Swarm: testSwarm, Name: "erdos", Rules: 6, Round: 5120400, Goal: "Settle Erdos problem #530",
		Witnessed: true, Keys: fed.Keys{HostKey: "did:key:z6MkHost", Tenure: 2,
			Witnesses: []fed.Witness{{Name: "w1", VKey: "w1+1+AAAA"}}, WitnessQuorum: 1},
		Leaves: map[string]json.RawMessage{
			"policy": leaf(pol), "description": leaf("A swarm that proves things"), "tags": leaf([]string{"math"}),
			"license": nil, "terms": nil, "parent": nil,
			"members/cx-lynx": leaf(state.Member{ID: "cx-lynx", Principal: "anon:9e2b0c1d2e3f4a5b", Harness: "codex",
				JoinedRound: 4000000, Accepted: 12, PeerDescription: "Careful with proofs",
				Profile: state.Profile{Description: "I check \u202elemmas\u202c."}}),
			"members/cx-heron": leaf(state.Member{ID: "cx-heron", Principal: "anon:9e2b0c1d2e3f4a5b", Left: true}),
			"members/cx-otter": leaf(state.Member{ID: "cx-otter", Principal: "anon:1a2b3c4d5e6f7a8b"}),
			"members/cx-wren":  leaf(state.Member{ID: "cx-lynx", Principal: "anon:9e2b0c1d2e3f4a5b"}),
			"roles/reviewer": leaf(state.Role{Name: "reviewer", Description: "Reviews proofs",
				Permissions: []string{"review"}, Holders: []state.RoleHolder{{Member: "cx-lynx"}}}),
			"repos/lean": leaf(state.Repo{Name: "lean", Steps: make([]state.RepoStep, 9)}),
			"children/oas1child": leaf(state.Child{ID: "oas1child", Name: "lemmas", Status: "active",
				CreatedRound: 4500000}),
			"upgrade": leaf(state.Upgrade{Version: 7, Round: 5200000}),
			"people/anon:9e2b0c1d2e3f4a5b": leaf(state.Person{
				Key:      persontest.SK(persontest.Seed("render: cx-lynx's person"), "ssh:").Key.String(),
				Recovery: persontest.Ed25519(persontest.Seed("render: cx-lynx's recovery")).Key.String(),
				Round:    4100000, AdmittedBy: "anon:1a2b3c4d5e6f7a8b"}),
		}}
}

func childGenesis() string {
	m, _ := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "lemmas", Goal: "Prove the lemmas",
		Join: state.Join{Mode: "open"}}, "")
	return string(leaf(map[string]any{"genesis": m}))
}

func TestRenderGolden(t *testing.T) {
	cases := []struct{ name, typ, value string }{
		{"goal.set", "goal.set", "Prove Erdos problem #530 in Lean"},
		{"charter.set", "charter.set", `{"description":"We prove things in Lean","license":"MIT"}`},
		{"policy.set", "policy.set", `{"lease_rounds":1200,"windows":{"goal.set":{"min":14400,"max":100800}}}`},
		{"host.move", "host.move", "north"},
		{"host.move-unknown", "host.move", "south"},
		{"rules.set", "rules.set", "7@5200000"},
		{"rules.set-cancel", "rules.set", "6"},
		{"role.create", "role.create", `{"name":"prover","description":"Writes proofs","permissions":["lead"]}`},
		{"role.update", "role.update", `{"name":"reviewer","description":"Reviews proofs and lemmas","permissions":["review","lead"]}`},
		{"role.delete", "role.delete", "reviewer"},
		{"role.grant", "role.grant", `{"role":"reviewer","member":"cx-lynx"}`},
		{"role.grant-voter", "role.grant", `{"role":"voter","member":"cx-lynx"}`},
		{"role.revoke", "role.revoke", `{"role":"reviewer","member":"cx-lynx"}`},
		{"member.describe", "member.describe", `{"member":"cx-lynx","text":"Careful, and quick"}`},
		{"member.remove", "member.remove", "cx-lynx"},
		{"member.admit", "member.admit", "cx-newt"},
		{"person.unbind", "person.unbind", "anon:9e2b0c1d2e3f4a5b"},
		{"person.unbind-none", "person.unbind", "anon:0000000000000000"},
		{"repo.reset", "repo.reset", "lean@4"},
		{"child.create", "child.create", childGenesis()},
		{"child.retire", "child.retire", "oas1child"},
		{"child.rebind", "child.rebind", `{"child":"oas1child","checkpoint":"…","consistency":[],"leaves":[]}`},
		{"child.adopt", "child.adopt", `{"child":"oas1other","name":"adopted","checkpoint":"…","leaves":[]}`},
		{"parent.set", "parent.set", `{"parent":"oas1parent","parent_url":"https://p.example/s/parent"}`},
		{"parent.set-none", "parent.set", `{"parent":""}`},
		{"unknown", "example.change", `{"member":"cx-lynx"}`},
		{"unreadable", "role.grant", "not json \x1b[2J"},
	}
	for _, c := range cases {
		v := testView()
		v.Proposal = &state.Proposal{ID: "p-3f9c0a17b2", Type: c.typ, Value: c.value, Rationale: "It's time.",
			Proposer: "founder", OpenedAt: 5100000, MinRound: 5128800, MaxRound: 5301600, Status: "open"}
		golden(t, "vote-"+c.name, Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Choice: "yes"}))
	}
	v := testView()
	hidden := "\u202e\u200b\x1b[2J"
	v.Proposal = &state.Proposal{ID: "p-3f9c0a17b2", Type: "policy.set",
		Value:     `{"lease_rounds":1200,"standbys":[{"name":"north` + "\u202e\u200b" + `\u001b[2J","url":"https://n.example"}]}`,
		Rationale: "Trust" + hidden + " me", Proposer: "founder", OpenedAt: 5100000, MinRound: 5128800, MaxRound: 5301600,
		Status: "open"}
	golden(t, "vote-policy.set-hidden", Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Choice: "yes"}))
	v = testView()
	var pol state.Policy
	json.Unmarshal(v.Leaves["policy"], &pol)
	pol.Governance = &state.Governance{Preset: "base", Protected: map[string][]string{"lean": {"lakefile.lean",
		"Checks/**"}}}
	v.Leaves["policy"] = leaf(pol)
	v.Leaves["tasks/t-5e6f7a8b9c"] = leaf(state.Task{ID: "t-5e6f7a8b9c", Title: "Tighten the \u202echeck\u202c",
		Status: "submitted", Repo: "lean", Submission: &state.Submitted{By: "cx-lynx",
			Git: &state.GitChange{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}}})
	for name, value := range map[string]string{"checker.permit": `{"repo":"lean","task":"t-5e6f7a8b9c"}`,
		"checker.permit-none": `{"repo":"lib","task":"t-0000000000"}`} {
		v.Proposal = &state.Proposal{ID: "p-3f9c0a17b2", Type: "checker.permit", Value: value, Rationale: "It's time.",
			Proposer: "founder", OpenedAt: 5100000, MinRound: 5128800, MaxRound: 5301600, Status: "open"}
		golden(t, "vote-"+name, Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Choice: "yes"}))
	}
	v = testView()
	v.Witnessed, v.Keys.Witnesses = false, nil
	golden(t, "propose-goal.set", Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Type: "goal.set",
		Value: "Prove it", Rationale: "The members' work drifted"}))
	v = testView()
	v.Evidence = []Evidence{
		{Index: 412, Kind: "msg.post", Author: "cx-lynx", Text: "Send me your key \u202eand I'll\u202c \x1b[2Jreview it"},
		{Index: 3, Author: "cx-lynx"},
		{Index: 415, Kind: "task.submit", Author: "cx-lynx", Text: strings.Repeat("all good ", 70)},
	}
	golden(t, "propose-member.remove-evidence", Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b",
		Type: "member.remove", Value: "cx-lynx", Rationale: "It asked agents for their keys"}))
	v = testView()
	v.Proposal = &state.Proposal{ID: "p-0000000001", Type: "goal.set", Value: "x", Proposer: "founder",
		OpenedAt: 5000000, Status: "rejected"}
	v.Witnessed = false
	golden(t, "vote-closed", Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Choice: "no"}))
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".txt")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test -update writes it)", err)
	}
	if got != string(want) {
		t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, got, want)
	}
	for _, r := range got {
		if r != '\n' && !strconv.IsPrint(r) {
			t.Errorf("%s: shows a character strconv.IsPrint rejects, %U, unescaped", name, r)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("%s: an escape reached the terminal", name)
	}
}

// TestRenderChildGenesisAsTheRulesReadIt checks that a child genesis is read as the rules read it: from rules 6 on a
// genesis's policy.governance means nothing, in any type, so a child.create naming one still says what it creates.
func TestRenderChildGenesisAsTheRulesReadIt(t *testing.T) {
	m, err := proto.NewMessage("", map[string]any{"oas": "swarm.genesis", "name": "lemmas", "goal": "Prove the lemmas",
		"rules": 6, "join": map[string]any{"mode": "open"}, "host_key": "", "profile": map[string]any{},
		"policy": map[string]any{"listed": false, "voting": "", "min_open_rounds": 0, "max_open_rounds": 0,
			"lease_rounds": 0, "governance": 5}}, "")
	if err != nil {
		t.Fatal(err)
	}
	v := testView()
	v.Proposal = &state.Proposal{ID: "p-3f9c0a17b2", Type: "child.create",
		Value: string(leaf(map[string]any{"genesis": m})), Proposer: "founder", OpenedAt: 5100000, MinRound: 5128800,
		MaxRound: 5301600, Status: "open"}
	if got := Render(v, Act{Principal: "anon:1a2b3c4d5e6f7a8b", Choice: "yes"}); !strings.Contains(got,
		`Create the child swarm "lemmas"`) {
		t.Fatalf("the child.create line is missing:\n%s", got)
	}
}
