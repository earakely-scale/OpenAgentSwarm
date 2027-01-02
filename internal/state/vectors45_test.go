package state

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"unicode"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The rules-4, rules-5 and rules-6 state vectors in conformance/state4/, state5/ and state6/, and rules 7's people in
// state7/people/, constitutional voting in state7/constitutional/ and governance in state7/governance/
// (docs/conformance.md): random logs of each version, and the logs the hand-written vectors in this package drive,
// recorded entry by entry as they run. A file's "applies" is the newest rules the replica that wrote it applies, and
// "default_beacon" the drand key it verifies ticks under when a swarm's policy names no beacon: the test chain's, as
// every test here does (beacon4_test.go). TestStateVectors45Current writes them and fails if the files differ;
// TestStateVectors45 replays them from their bytes.

// vectorSeeds4 and vectorSeeds5 are the random logs written as state vectors (randomLog4(seed, logLength45) and
// randomLogRules(seed, logLength45, 5)), picked so that together they reach every situation reached4 (reached5, and a
// member.vouch sent, for rules 5) reports of the first 400 seeds, every kind applied and every class of refusal.
// vectorSeeds6 (randomLogRules(seed, logLength45, 6)) reach every federation situation reached6 reports of the first
// 400 seeds: a child created, conflicted, rejected, still open and passed, active, forked and retired, a retirement
// rejected, a rebind open, a task delegated and cited, anchors settled, after an exit too, a live swarm adopted and an
// adoption refused, a parent.set applied and refused, and the federation policy set by vote. vectorSeeds7
// (randomLogRules(seed, logLength45, 7), written to state7/people/) reach every situation reached7 reports of the first
// 400 seeds: the root, admissions and person.admit, each kind of change of binding and strike, keys reused, a recovery
// key alone, keys retired, members joining and rotating to person keys, a key recovery, person.unbind open, passed,
// applied, rejected and conflicted, with a dormant seat and with a quorum, governance.set open, passed, applied,
// rejected and conflicted, each preset applied and in policy.governance, each knob set otherwise and protected paths
// set, person-signed votes and proposals of other types taken and refused: fresh, a day old, stale, early, at an equal
// round, over another choice, replacing a signed vote, and unsigned over a signed vote, a signed vote on another type
// moved by a delegation and a leave and kept by a key recovery, challenges open, heard and lapsed, with a confirmation
// too, task.retract rejected and unheard, a retracted task open again, repo.reset cases filed, open, applied and
// rejected, juror.seat open, passed, applied, rejected and conflicted, juror.unseat open, passed, applied and rejected,
// jurors seated, member.remove cases filed, by a juror too, open, passed, applied, rejected and unheard, on a short
// bench too, a dismissal on file, checker.permit open, passed, applied and rejected, a permit held, and the
// federation floor's: a floor set, a child held, an anchor below the floor and one lifting a hold, a delegation refused
// to a held child, a citation under a floor and one refused for work the child accepted before its governance stood, a
// cited child task retracted, task.uncite applied and refused, the task it reopened cited again, and parent.set opened
// by a person, applied and rejected. Seed 400 is never picked: a push of its file was refused once, and no situation
// needs it. No seed of the first 2,400 seats a removal on a bench, so none reaches a hold: the hold group's random
// vectors (randomHold) do. Nor does a random log name audit in a role, so none reaches an auditor: the audit group's
// random vectors (randomAudit) do. No seed of the first 400 has a step use a permit: the floor group's vectors do.
var (
	vectorSeeds4 = []uint64{5, 65, 174, 259, 285, 289, 335}
	vectorSeeds5 = []uint64{7, 16, 20, 56, 109, 126, 149, 239}
	vectorSeeds6 = []uint64{4, 8, 13, 20, 26, 71, 134, 299}
	vectorSeeds7 = []uint64{9, 12, 19, 21, 26, 34, 36, 44, 46, 51, 59, 61, 75, 77, 78, 84, 86, 94, 100, 101, 110, 133,
		139, 150, 166, 185, 191, 218, 237, 247, 255, 317, 349, 363, 366, 371}
)

const logLength45 = 240

// vectorGroup is a group of hand-written vectors, written as one file. They are written as they run under the
// default profile, the design's windows and durations; the test profile's logs differ in their rounds, not their
// rules, and would double the files' size.
type vectorGroup struct {
	name    string // the file's name: state<rules>/vectors-<name>.json, or in its folder (groupDirs)
	rules   int    // the rules the group is about, which its file applies
	vectors func() []vector
	about   string
}

// groupDirs are the groups written in a folder of their own under state<rules>/, by name: rules 7's pieces.
var groupDirs = map[string]string{"people": "people", "constitutional": "constitutional", "governance": "governance",
	"retract": "retract", "reset": "reset", "jurors": "jurors", "panels": "panels", "refile": "refile",
	"hold": "hold", "audit": "audit", "floor": "floor", "fedfloor": "fedfloor", "knobs": "knobs", "presets": "presets"}

// file is where the group is written, under the conformance root.
func (g vectorGroup) file() string {
	if dir := groupDirs[g.name]; dir != "" {
		return fmt.Sprintf("state%d/%s/vectors-%s.json", g.rules, dir, g.name)
	}
	return fmt.Sprintf("state%d/vectors-%s.json", g.rules, g.name)
}

// notWritten are vectors left out of the files for their size: a hundred joins and votes for a quorum the others
// check at smaller sizes.
var notWritten = map[string]bool{"quorum/N=100/Q yes passes": true, "quorum/N=100/Q-1 yes fails": true}

func vectorGroups() []vectorGroup {
	return []vectorGroup{
		{"quorum", 4, quorumVectors, "the quorum Q(N), through whole proposals"},
		{"threshold", 4, thresholdVectors, "the majority and two-thirds rules at the end of a window"},
		{"type", 4, typeVectors, "the rule each change type takes and its window"},
		{"lazy", 4, lazyVectors, "lazy consensus: objections, the quorum of objections, re-confirms"},
		{"voter-grant", 4, voterGrantVectors, "voter grants: the accepts they need and who they seat"},
		{"electorate", 4, electorateVectors, "electorates: tenure, dormancy, principals and their agents"},
		{"extension", 4, extensionVectors, "a late quorum extends a window"},
		{"order", 4, orderVectors, "the order proposals close and apply in, and conflicts"},
		{"cooldown", 4, cooldownVectors, "the goal's cooldown"},
		{"activation", 4, activationVectors, "support for the next rules and its activation"},
		{"upgrade-end", 4, upgradeEndVectors, "a scheduled upgrade cancelled or lapsed"},
		{"sponsor", 4, sponsorVectors, "sponsorship under rules 4"},
		{"beacon", 4, beaconVectors, "drand beacons: ticks, switches and their signatures"},
		{"role", 4, roleVectors, "roles: grants, revocations and what they permit"},
		{"charter", 4, charterVectors, "the charter: delegation, key rotation and recovery"},
		{"older-rules", 4, olderRulesVectors, "what rules 4 leaves as rules 3 had it"},
		{"misc", 4, miscVectors, "rules 4's other edges"},
		{"draw", 4, drawVectors, "reviewers drawn with the beacon's randomness"},
		{"seen-round", 4, seenRoundVectors, "the round a member was last seen at"},
		{"strict", 4, strictVectors, "rules 4's strict reading of actions"},
		{"proof", 4, proofVectors, "a key rotation's proof of possession"},
		{"edge", 4, edgeVectors4, "rules no other rules-4 log reaches: a vote lost, conflicts the preconditions " +
			"don't show, an objection a delegation keeps, a rules-3 proposal on rules 4"},
		{"unknown-kinds", 4, unknownKindVectors(4), "a challenge and its verdicts in every form, and repair tasks " +
			"naming it: unknown kinds and an unread field"},
		{"person", 4, personVectors4, "person keys bound through principal.person_key, an unknown kind until " +
			"rules 7, and a proposal and its votes carrying person_sig, which rules 4 reads past"},
		{"electorate-leaf", 5, electorateLeafVectors, "rules 5's exit electorate leaf"},
		{"exit-signature", 5, exitSignatureVectors, "rules 5's form of exit.sign"},
		{"certificate", 5, certificateVectors, "exits by certificate"},
		{"committee-policy", 5, committeePolicyVectors, "a committee in the genesis and in policy.set"},
		{"term", 5, termVectors, "a committee host's term"},
		{"epoch-end", 5, epochEndVectors, "epoch.end"},
		{"handoff", 5, handoffVectors, "a committee's handoff from one host to the next"},
		{"skip", 5, skipVectors, "a committee skipping a member that is down"},
		{"committee-exit", 5, committeeExitVectors, "exits from a committee"},
		{"older-rules-committee", 5, olderRulesCommitteeVectors, "what rules 4 makes of a committee"},
		{"hosting-attack", 5, hostingAttackVectors, "attacks on a committee's hosting: a move to the host, a schedule " +
			"change under a term"},
		{"relay-replacement", 5, relayReplacementVectors, "a committee's relay: a voted change at the next " +
			"takeover, a backup relay, and the exit that replaces a lost relay"},
		{"unknown-kinds", 5, unknownKindVectors(5), "a challenge and its verdicts in every form, and repair tasks " +
			"naming it: unknown kinds and an unread field"},
		{"vouch-policy", 5, vouchPolicyVectors, "vouching in the policy"},
		{"vouch-action", 5, vouchActionVectors, "member.vouch"},
		{"vouch-seat", 5, vouchSeatVectors, "the seats unvouched voters take"},
		{"vouch-lifecycle", 5, vouchLifecycleVectors, "vouches through leaves, removals and rotations"},
		{"vouch-red-team", 5, vouchRedTeamVectors, "attacks on vouches and seats, and the rules that hold"},
		{"vouch-third", 5, thirdVectors, "the vouched quorum a vote with a third needs"},
		{"vouch-left-removal", 5, leftRemovalVectors, "under vouching, removing a member that left"},
		{"review", 5, review5Vectors, "rules 5's review: verdicts, audits, a third review, lapses, records, weighted " +
			"draws and the policy"},
		{"alloc", 5, allocVectors, "rules 5's work allocation: needs, claim windows, contests and their draws"},
		{"review-red-team", 5, review5RedTeamVectors, "attacks on rules 5's review, and the rules that hold: an audit a " +
			"moved head doesn't cut short, a verdict audited only if a third reviewer could follow, refusals that name " +
			"no verdict"},
		{"alloc-red-team", 5, allocRedTeamVectors, "attacks on rules 5's work allocation that hold: a contest won and " +
			"released, a claim renewed without end, a principal's second bid"},
		{"edge", 5, edgeVectors5, "rules no other rules-5 log reaches: exit.sign in another form, a voted move " +
			"under a committee, a record back at zero"},
		{"person", 5, personVectors5, "person keys bound through principal.person_key, an unknown kind until " +
			"rules 7, and a proposal and its votes carrying person_sig, which rules 5 reads past"},
		{"unknown-kinds", 6, unknownKindVectors(6), "a challenge and its verdicts in every form, and repair tasks " +
			"naming it: unknown kinds and an unread field"},
		{"fed", 6, fedVectors, "rules 6's federation: children created, retired and rebound by vote, anchors and " +
			"their settling, overtaking anchors, fork evidence, delegations and citations, and what rules 6 reserves " +
			"for a later version"},
		{"exact", 6, exactVectors, "rules 6's exact reading of every entry: each form encoding/json reads as an " +
			"honest writer's message refused, in entries of every kind, the signatures a host.exit or beacon.switch " +
			"holds and a child's genesis, read as before on earlier rules and from an upgrade's activation"},
		{"people", 7, peopleVectors, "rules 7's people: the root, admissions, rotations with and without a recovery " +
			"key, strike, keys bound once and never a member's, removal, person.unbind, and bindings logged again " +
			"after an upgrade"},
		{"constitutional", 7, constitutionalVectors, "rules 7's constitutional voting: person_sig on proposals and " +
			"votes, its window and replacements, the people rule with its dormant seats, late quorum and N = 0, " +
			"withheld votes, and the removals, delegations, leaves, recoveries, strikes and unbinds that reach a " +
			"counted vote or don't"},
		{"governance", 7, governanceVectors, "rules 7's policy object: governance.set's presets, overrides, ranges " +
			"and combinations, policy.governance and policy.audit as it stores them, and the policy.set fields it " +
			"takes over"},
		{"retract", 7, retractVectors, "rules 7's challenges and task.retract: k reached and one short, the confirm " +
			"window and the lapse past it, who stands behind a challenge, evidence, the filing cap, retraction off, " +
			"a cited task, cases applied, passed, dismissed, unheard and conflicted, with a code task's repair, and a " +
			"case's rule by its adjudicator"},
		{"reset", 7, resetVectors, "rules 7's fair repo.reset: the case's parties, seats and window, one per " +
			"repository, the filing cap, no re-confirm and no seat; the first dropped step retracted and the later " +
			"ones returned, accepted again in time, late, after a send-back, by another worker or never, a gone or " +
			"leaving worker, a repair owed again, challenges and cases on dropped steps, two resets in a row, a step " +
			"whose task moved on or was cited, and rules 5's needs"},
		{"jurors", 7, jurorsVectors, "rules 7's jurors and how cases are seated and decided: juror.seat and " +
			"juror.unseat, what a juror can't send and the draws that pass it over, jurors leaving and removed, a " +
			"case's seats under each adjudicator, a short bench, recusal and ties, a bench case with one seat or two, " +
			"N at max_round with absent jurors, the late-quorum extension, unheard and dismissed cases, member.remove " +
			"as a case, a fair reset's step whose worker is a juror, and random cases on a bench of five"},
		{"panels", 7, panelsVectors, "rules 7's panels: a panel case's candidates and seats, the tick that fixes " +
			"its first draw and no tick past it, each seat drawn with drand's randomness, seats drawn again when " +
			"their members don't vote and kept when no candidate is left, fewer candidates than seats and none, a " +
			"seat struck by a removal, panel+jurors with a drawn member seated as a juror, and random panel cases"},
		{"refile", 7, refileVectors, "rules 7's refiling cap: filings as dismissals write them, a refiling's new " +
			"evidence, refile.max within refile.rounds from every filer, the span's end, the count kept or dropped, " +
			"unheard and passed cases, a retraction's challenge refused at once, a reset's evidence, and a record " +
			"kept with no refile"},
		{"hold", 7, holdVectors, "rules 7's hold: a removal's jurors' yes votes at hold and one short, panel members " +
			"and a juror subject that hold no one, cases with no hold, votes changed before and after, what a held " +
			"principal's agents don't send and still do, its claims released, its submissions waiting and drawn " +
			"afresh or sent back to rebase at the lift, its sealed verdicts withheld without the cost, the draws " +
			"that pass it over, its seats set aside and back, the lifts, two removals of one principal, a hold a " +
			"lift brings about, and a fair reset's step whose worker is held"},
		{"audit", 7, auditVectors, "rules 7's auditors: the audit permission under rules 6 and 7, an auditor's " +
			"principal's claims and submissions refused, a grant or a role.update that would make a principal with " +
			"work in flight an auditor's refused, and conflicted as it applies or becomes final, a role its holder " +
			"gives up at once, a revoke objected to, the accepts drawn for and not, the tick that fixes a draw and none past it, the coin at permille " +
			"and one above, the candidates, task.audit's answers and refusals, the last round to answer and the " +
			"lapse, a fail's challenge under retract.k 2 and 1 and a fail that stands alone, lapses that cost " +
			"nothing, accepts taken back, a revoked auditor answering, and random audits while members work"},
		{"floor", 7, floorVectors, "rules 7's checker floor: checker.permit as a constitutional change people sign, " +
			"its value's refusals, the repository's permits, a permit checked again as it applies, a task's next " +
			"accepted step using its permit and naming it, through a send-back, a lapsed lease and a rebase, a fair " +
			"reset's returned step holding its permit again, a retraction reopening a task without it, and a " +
			"governance.set that adds, changes or removes a repository's floor recording floor_at"},
		{"fedfloor", 7, fedfloorVectors, "rules 7's federation floor: policy.federation.floor set by a governance.set " +
			"and refused everywhere else, an anchor below and at the floor holding a child and lifting the hold, " +
			"part by part, a floor raised over a child, lowered and removed, delegations and citations refused " +
			"while a child is held, a citation of work accepted before the child's governance stood refused, " +
			"task.uncite reopening a cited task and each of its refusals, parent.set as a constitutional change, " +
			"governance.since moving only with the knobs the floor reads, and child.hold kept and not read"},
		{"knobs", 7, knobsVectors, "rules 7's knobs at the ends of their ranges, each in effect: a case's rule at " +
			"its exact counts, its window at one round and at 576,000, hold at 1 and at jurors, a bench larger than " +
			"jurors, jurors and hold at 15, a panel of 15, retract.k at 7, confirm_rounds at 1,200 and 201,600, " +
			"refile.max at 0 and 3 with refile.rounds at 2,016,000, the auditors' window_rounds at 1,200 and " +
			"201,600, 64 protected patterns of 200 bytes, and the federation floor at its ends"},
		{"presets", 7, presetsVectors, "rules 7's presets end to end: small-trusted, open-public, research and the " +
			"base with knobs set otherwise, each deciding a removal, retracting work through a challenge and " +
			"running an audit, and a rules-6 swarm moved onto rules 7 and open-public with proposals, cases, " +
			"windows, a claim, a binding and an audit policy from before"},
	}
}

// recorded is an entry a world applied, at the index it applied it at, with the newest rules the build applied then
// and the beacon key it took ticks under when a policy names none (a vector may change either as it runs).
type recorded struct {
	index  int64
	id     string
	m      proto.Message
	rules  int
	beacon string
}

// exportRun is the recording of one vector under one profile: the worlds it applied entries to, and the counters
// that make its keys and message ids deterministic.
type exportRun struct {
	seed   string
	keys   uint64
	msgs   uint64
	worlds []*world
}

// exporting is the run being recorded, nil when no vector is.
var exporting *exportRun

// newKey is proto.NewKey, but while a vector is being recorded, a key derived from the vector's name and profile.
func newKey() ed25519.PrivateKey {
	if exporting == nil {
		return proto.NewKey()
	}
	exporting.keys++
	s := sha256.Sum256(fmt.Appendf(nil, "oas state vector key\n%s\n%d", exporting.seed, exporting.keys))
	return ed25519.NewKeyFromSeed(s[:])
}

// newMessage is proto.NewMessage, but while a vector is being recorded, with a message id derived from the vector's
// name and profile.
func newMessage(contextID string, action any, text string) (proto.Message, error) {
	m, err := proto.NewMessage(contextID, action, text)
	if err == nil && exporting != nil {
		exporting.msgs++
		s := sha256.Sum256(fmt.Appendf(nil, "oas state vector message\n%s\n%d", exporting.seed, exporting.msgs))
		m.MessageID = hex.EncodeToString(s[:16])
	}
	return m, err
}

// applyTx applies an entry to the world's state, recording it while a vector is being recorded.
func (w *world) applyTx(index int64, id string, m proto.Message) (Effect, error) {
	eff, err := w.st.ApplyTx(index, id, m)
	if exporting != nil {
		if w.rec == nil {
			exporting.worlds = append(exporting.worlds, w)
		}
		w.rec = append(w.rec, recorded{index, id, m, appliedRules, defaultBeaconKey})
	}
	return eff, err
}

// applyFirst applies an entry as the first of a new state: a world of its own, whose log is that entry.
func applyFirst(index int64, id string, m proto.Message) (Effect, error) {
	return (&world{st: New()}).applyTx(index, id, m)
}

// recordAt replays recorded entries on a new state, each at its index, with each one's verdict and root, as a build
// applying the rules and beacon key they were applied under, which must be the same for every entry.
func recordAt(rec []recorded) ([]stateEntry, *State, error) {
	for _, e := range rec {
		if e.rules != rec[0].rules || e.beacon != rec[0].beacon {
			return nil, nil, fmt.Errorf("its entries were applied under rules up to %d and %d, or beacon keys %s and %s",
				rec[0].rules, e.rules, rec[0].beacon, e.beacon)
		}
	}
	defer capRules(rec[0].rules)()
	was := defaultBeaconKey
	defaultBeaconKey = rec[0].beacon
	defer func() { defaultBeaconKey = was }()
	st := New()
	var out []stateEntry
	for i, e := range rec {
		id, c, err := proto.ID(e.m)
		if err != nil || id != e.id {
			return nil, nil, fmt.Errorf("entry %d: id %s, applied as %s (%v)", i, id, e.id, err)
		}
		// The entry as a replica reads it from the log: its canonical bytes, whose numbers are doubles.
		var m proto.Message
		if err := json.Unmarshal(c, &m); err != nil {
			return nil, nil, fmt.Errorf("entry %d: %v", i, err)
		}
		se := stateEntry{Entry: string(c), ID: id, Verdict: "applied"}
		if e.index != int64(i) {
			se.Index = &e.index
		}
		if a, ok := m.Action(); ok {
			se.Kind = a.Kind
		}
		if _, err := st.ApplyTx(e.index, id, m); err != nil {
			se.Verdict, se.Class, se.Error = "refused", refusalClass(st, m, err), err.Error()
		}
		se.Root = st.Root()
		out = append(out, se)
	}
	return out, st, nil
}

// stateLogVector is one log of a state-logs file: a hand-written vector's swarm, under one profile.
type stateLogVector struct {
	Name          string       `json:"name"`
	Profile       string       `json:"profile"`
	Applies       int          `json:"applies,omitempty"`        // when it isn't the file's
	DefaultBeacon string       `json:"default_beacon,omitempty"` // when it isn't the file's
	Swarm         string       `json:"swarm"`
	Entries       []stateEntry `json:"entries"`
	FinalState    string       `json:"final_state"`
}

type stateLogs struct {
	Format        string           `json:"format"`
	Kind          string           `json:"kind"`
	Description   string           `json:"description"`
	Applies       int              `json:"applies"`
	DefaultBeacon string           `json:"default_beacon"`
	Vectors       []stateLogVector `json:"vectors"`
}

// skippedVector is a vector a recording can't be written for, and why.
type skippedVector struct{ name, why string }

// recordGroup runs a group's vectors under the default profile, recording the log of every world each drives.
func recordGroup(t *testing.T, g vectorGroup) ([]stateLogVector, []skippedVector) {
	defer capRules(g.rules)()
	vs := g.vectors()
	sort.Slice(vs, func(i, j int) bool { return vs[i].name < vs[j].name })
	p := profiles()[0]
	var out []stateLogVector
	var skipped []skippedVector
	for _, v := range vs {
		if notWritten[v.name] {
			continue
		}
		run := &exportRun{seed: g.name + "\n" + v.name + "\n" + p.name}
		exporting = run
		ok := t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
		exporting = nil
		if !ok {
			skipped = append(skipped, skippedVector{v.name, "the vector fails"})
			continue
		}
		n := 0
		for _, w := range run.worlds {
			entries, st, err := recordAt(w.rec)
			if err == nil && st.Root() != w.st.Root() {
				err = fmt.Errorf("its replay from the entries' bytes ends on %s, the vector's state on %s", st.Root(),
					w.st.Root())
			}
			if err != nil {
				skipped = append(skipped, skippedVector{v.name, err.Error()})
				continue
			}
			final, err := proto.Canonical(st)
			if err != nil {
				t.Fatal(err)
			}
			n++
			name := v.name
			if n > 1 {
				name = fmt.Sprintf("%s #%d", v.name, n)
			}
			lv := stateLogVector{Name: name, Profile: p.name, Swarm: st.SwarmID, Entries: entries,
				FinalState: string(final)}
			if r := w.rec[0].rules; r != g.rules {
				lv.Applies = r
			}
			if b := w.rec[0].beacon; b != testSigner.PublicKeyHex() {
				lv.DefaultBeacon = b
			}
			out = append(out, lv)
		}
	}
	return out, skipped
}

// describe4 is describe's account of a rules-4 or later generated swarm, with its rules-4 policy and what it reached.
func describe4(g *gen) string {
	var b strings.Builder
	b.WriteString(describe(g))
	gv := g.cfg.gov
	if len(gv.Windows) > 0 {
		fmt.Fprintf(&b, ", windows of its own for %d change types", len(gv.Windows))
	}
	if gv.Tenure != 0 {
		fmt.Fprintf(&b, ", tenure %d", gv.Tenure)
	}
	fmt.Fprintf(&b, ", dormancy %d", gv.Dormancy)
	if gv.UpgradeLapse != 0 {
		fmt.Fprintf(&b, ", upgrades lapse after %d", gv.UpgradeLapse)
	}
	if v := gv.Vouching; v != nil {
		fmt.Fprintf(&b, ", vouching (%d vouches, established after %d", v.Vouches, v.Established)
		if v.VouchedOnly {
			b.WriteString(", vouched voters only")
		}
		b.WriteString(")")
	}
	found := reached4(g)
	switch {
	case g.cfg.rules >= 7:
		found = reached7(g)
	case g.fed != nil:
		found = reached6(g)
	}
	if len(found) > 0 {
		fmt.Fprintf(&b, "; reaches %s", strings.Join(sortedKeys(found), ", "))
	}
	return b.String()
}

func stateFile45(seed uint64, rules int) (string, []byte) {
	defer capRules(rules)()
	g := randomLogRules(seed, logLength45, rules)
	entries, st := record(g.log)
	final, err := proto.Canonical(st)
	if err != nil {
		panic(err)
	}
	f := stateLog{Format: conformance.Format, Kind: "state-log", Description: describe4(g), Applies: rules,
		DefaultBeacon: testSigner.PublicKeyHex(),
		Source:        fmt.Sprintf("internal/state randomLogRules(%d, %d, %d)", seed, logLength45, rules), Swarm: st.SwarmID,
		Entries: entries, FinalState: string(final)}
	name := fmt.Sprintf("state%d/seed-%03d.json", rules, seed)
	if rules == 7 { // rules 7's random logs are its people piece's, beside its vectors
		name = fmt.Sprintf("state7/people/seed-%03d.json", seed)
	}
	return name, conformance.Encode(f)
}

func vectorFiles45(t *testing.T) (map[string][]byte, []skippedVector) {
	files := map[string][]byte{}
	for _, seed := range vectorSeeds4 {
		name, data := stateFile45(seed, 4)
		files[name] = data
	}
	for _, seed := range vectorSeeds5 {
		name, data := stateFile45(seed, 5)
		files[name] = data
	}
	for _, seed := range vectorSeeds6 {
		name, data := stateFile45(seed, 6)
		files[name] = data
	}
	for _, seed := range vectorSeeds7 {
		name, data := stateFile45(seed, 7)
		files[name] = data
	}
	var skipped []skippedVector
	for _, g := range vectorGroups() {
		logs, s := recordGroup(t, g)
		skipped = append(skipped, s...)
		if len(logs) == 0 {
			continue
		}
		f := stateLogs{Format: conformance.Format, Kind: "state-logs", Applies: g.rules,
			DefaultBeacon: testSigner.PublicKeyHex(), Vectors: logs,
			Description: fmt.Sprintf("Rules %d's hand-written vectors on %s (internal/state %s): the log of each "+
				"swarm a vector drives, under the default profile.", g.rules, g.about, groupFunc(g.name))}
		files[g.file()] = conformance.Encode(f)
	}
	return files, skipped
}

// groupFunc is the Go function a group's vectors come from: "voter-grant" is voterGrantVectors.
func groupFunc(name string) string {
	var b strings.Builder
	up := false
	for _, r := range name {
		if r == '-' {
			up = true
			continue
		}
		if up {
			r = unicode.ToUpper(r)
		}
		up = false
		b.WriteRune(r)
	}
	return b.String() + "Vectors"
}

func TestStateVectors45Current(t *testing.T) {
	if raceEnabled {
		t.Skip("records hundreds of vectors; the race detector only slows it")
	}
	files, skipped := vectorFiles45(t)
	for _, s := range skipped {
		t.Logf("not written: %s: %s", s.name, s.why)
	}
	if err := conformance.Sync(vectorRoot, files, *update, "state4", "state5", "state6", "state7/people",
		"state7/constitutional", "state7/governance", "state7/retract", "state7/reset", "state7/jurors",
		"state7/panels", "state7/refile", "state7/hold", "state7/audit", "state7/floor", "state7/fedfloor",
		"state7/knobs", "state7/presets"); err != nil {
		t.Fatal(err)
	}
}

// replayVectors45 is replayVectors for an entry that may carry its index.
func replayVectors45(t *testing.T, name string, entries []stateEntry) *State {
	t.Helper()
	st := New()
	for i, e := range entries {
		var m proto.Message
		if err := json.Unmarshal([]byte(e.Entry), &m); err != nil {
			t.Fatalf("%s entry %d: %v", name, i, err)
		}
		id, c, err := proto.ID(m)
		if err != nil || id != e.ID || string(c) != e.Entry {
			t.Fatalf("%s entry %d: the bytes aren't canonical or the id isn't theirs: %s, %v", name, i, id, err)
		}
		index := int64(i)
		if e.Index != nil {
			index = *e.Index
		}
		verdict, class, msg := "applied", "", ""
		if _, err := st.ApplyTx(index, id, m); err != nil {
			verdict, class, msg = "refused", refusalClass(st, m, err), err.Error()
		}
		if verdict != e.Verdict || class != e.Class || msg != e.Error {
			t.Fatalf("%s entry %d (%s): got %s %s %q, the vector says %s %s %q", name, i, e.Kind, verdict, class, msg,
				e.Verdict, e.Class, e.Error)
		}
		if root := st.Root(); root != e.Root {
			t.Fatalf("%s entry %d (%s): root %s, the vector says %s", name, i, e.Kind, root, e.Root)
		}
	}
	return st
}

func TestStateVectors45(t *testing.T) {
	var paths []string
	for _, dir := range []string{"state4", "state5", "state6", "state7/people", "state7/constitutional",
		"state7/governance", "state7/retract", "state7/reset", "state7/jurors", "state7/panels", "state7/refile",
		"state7/hold", "state7/audit", "state7/floor", "state7/fedfloor", "state7/knobs", "state7/presets"} {
		p, err := filepath.Glob(filepath.Join(vectorRoot, dir, "*.json"))
		if err != nil || len(p) == 0 {
			t.Fatalf("no state vectors under %s/%s (%v)", vectorRoot, dir, err)
		}
		paths = append(paths, p...)
	}
	sort.Strings(paths)
	// The random logs are most of the bytes: CI's conformance step replays them without -race, as does the Python
	// checker. So are a group's random vectors, named "<group>/random ...".
	quick := testing.Short() || raceEnabled
	if quick {
		paths = slices.DeleteFunc(paths, func(p string) bool { return strings.HasPrefix(filepath.Base(p), "seed-") })
	}
	// The rules and the default beacon are the package's, so only vectors that share both run side by side.
	type setting struct {
		applies int
		beacon  string
	}
	type named struct {
		stateLogVector
		name string
	}
	groups := map[setting][]named{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			Format        string           `json:"format"`
			Kind          string           `json:"kind"`
			Applies       int              `json:"applies"`
			DefaultBeacon string           `json:"default_beacon"`
			Swarm         string           `json:"swarm"`
			Entries       []stateEntry     `json:"entries"`
			FinalState    string           `json:"final_state"`
			Vectors       []stateLogVector `json:"vectors"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		if f.Format != conformance.Format || (f.Kind != "state-log" && f.Kind != "state-logs") || f.Applies < 4 {
			t.Fatalf("%s: format %q kind %q applies %d", path, f.Format, f.Kind, f.Applies)
		}
		if f.Kind == "state-log" {
			f.Vectors = []stateLogVector{{Name: "", Swarm: f.Swarm, Entries: f.Entries, FinalState: f.FinalState}}
		}
		dir := filepath.Base(filepath.Dir(path))
		quarter := dir == "hold" || dir == "audit"
		for i, l := range f.Vectors {
			if quick && strings.Contains(l.Name, "/random ") {
				continue
			}
			if raceEnabled && quarter && i%4 != 2 { // TestHold7Vectors and TestAudit7Vectors run i%4 == 0 there
				continue
			}
			with := setting{f.Applies, f.DefaultBeacon}
			if l.Applies != 0 {
				with.applies = l.Applies
			}
			if l.DefaultBeacon != "" {
				with.beacon = l.DefaultBeacon
			}
			groups[with] = append(groups[with], named{l, strings.TrimSpace(filepath.Base(path) + " " + l.Name)})
		}
	}
	var mu sync.Mutex
	logs, entries, refused := 0, 0, map[string]int{}
	for with, vectors := range groups {
		restore, was := capRules(with.applies), defaultBeaconKey
		defaultBeaconKey = with.beacon
		t.Run(fmt.Sprintf("applies %d", with.applies), func(t *testing.T) {
			for _, l := range vectors {
				t.Run(l.name, func(t *testing.T) {
					t.Parallel()
					st := replayVectors45(t, l.name, l.Entries)
					if final, _ := proto.Canonical(st); string(final) != l.FinalState || st.SwarmID != l.Swarm {
						t.Fatalf("%s: the final state differs", l.name)
					}
					mu.Lock()
					defer mu.Unlock()
					logs++
					for _, e := range l.Entries {
						entries++
						if e.Verdict != "applied" {
							refused[e.Class]++
						}
					}
				})
			}
		})
		defaultBeaconKey = was
		restore()
	}
	t.Logf("%d files, %d logs, %d entries, refused by class %v", len(paths), logs, entries, refused)
}
