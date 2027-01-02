package state

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

// addLater logs an entry of a kind, or a proposal of a type, that only rules 8 know, or one that they read in another way: in
// form or not, by a member, by someone who left or has another key by now, or by a stranger.
func (g *gen) addLater() {
	hash := fmt.Sprintf("%064x", 1+g.r.IntN(3))
	full := map[string]any{"place": "p", "machine": "m", "key": "k", "number": 1, "until": 1 << 30, "seen": "1:" + hash, "sig": "s",
		"proof":   map[string]any{"epoch": map[string]any{"swarm": "x", "epoch": 1, "start": hash}},
		"receipt": "r", "others": []string{"o"}, "start": hash, "since": 2, "before": hash, "own": hash, "kept": hash, "last": hash,
		"entries": []string{hash}, "network_key": "k", "network_sig": "s", "inbox": true, "task": "t", "file": "sha256:" + hash,
		"person_sig": map[string]any{"round": 1, "sig": "AA", "seen": "1 x"}}
	act := map[string]any{"oas": pick(g, []string{seatTwice, logSeen, logDrop, logEnd, seatKey, seatMachine, seatLeave, seatCancel, authorForked,
		contentHold, memberMachine, registryReceipt, "clock.step", "x.other", "member.leave", "member.join", "rules.support"}),
		"version": 8, "seat": map[string]any{"place": "p"}}
	for _, k := range sortedKeys(full) {
		if g.chance(0.6) {
			act[k] = full[k]
		}
		if g.chance(0.05) {
			act[k] = []any{1, map[string]any{}}
		}
	}
	a := g.randomActor()
	if g.chance(0.05) {
		a = &gActor{id: fmt.Sprint("stranger-", g.r.IntN(5)), key: g.key()}
	}
	n, key := a.n+1, a.key
	if g.chance(0.1) {
		n++
	}
	if g.chance(0.1) {
		key = g.key()
	}
	if g.chance(0.35) {
		act = map[string]any{"oas": "proposal.create", "rationale": "r", "change": map[string]any{
			"type": pick(g, []string{logEnd, seatsSet, "log.move", "consensus.start", "content.withdraw", "members.remove", "nope"}),
			"value": pick(g, []string{`{"since":2,"before":"","own":"` + hash + `","start":"","kept":"` + hash + `","last":""}`,
				`{"seats_target":7}`, a.id, "", "x"})}, "reconfirms": pick(g, []string{"", "", "p-1"})}
	} else if g.chance(0.15) {
		act = map[string]any{"oas": "proposal.create", "rationale": "r", "change": map[string]any{"type": "policy.set",
			"value": fmt.Sprintf(`{"review":{"delay_rounds":%d}}`, pick(g, []int{5, 1200, 1201, 20000, 1 << 40}))}}
	}
	id, m := g.messageAt(a, key, g.st.SwarmID, act, pick(g, []string{"", "text"}), n, a.last)
	_ = g.push(a, id, m)
}

// olderLogs are what logs of each version of the rules gave before the members' agreement was there: each entry's effect, error
// and root, and the state at the end. The test prints others when they change. After a change to the generator alone, take those
// that the code before the change gives with it. Otherwise swarms that run would read their logs in another way.
var olderLogs = map[int]string{
	0: "433327cc581d300d669c74e478eac037",
	1: "a2a0debf3a0b2a1342f0b9cbbf913692",
	2: "c839fae0ab7e666dc915e2be4ad5e535",
	3: "5eefe7f957eb6693dfb0c68b3bb53979",
	4: "2b57359a97c402b54be898cded3cbbea",
	5: "f8f9db16150e1d039820284a2ee989b1",
	6: "23f22002d7be92d1b44f8c51b297f18d",
	7: "93ca63d2116c02444177836ecfb234f0",
}

func TestOlderRulesAreAsBefore(t *testing.T) {
	for rules := 0; rules <= 7; rules++ {
		h := sha256.New()
		logs := 0
		for seed := uint64(1); logs < 5; seed++ {
			var g *gen
			if rules < 4 {
				if g = randomLog(seed, 100); g.cfg.rules != rules {
					continue
				}
			} else {
				g = randomLogRules(seed, 120, rules)
			}
			logs++
			for range 160 {
				if g.chance(0.5) {
					g.addLater()
				} else {
					g.randomStep()
				}
			}
			steps, problem := replayInPlace(g.log, viaTx, seed)
			if problem != "" {
				t.Fatalf("rules %d, log %d: %s", rules, seed, problem)
			}
			for i, s := range steps {
				eff, err := json.Marshal(s.eff)
				mustOK(t, err)
				fmt.Fprintf(h, "%s %q %s %s\n", g.log[i].id, s.err, s.root, eff)
			}
			raw, err := json.Marshal(g.st)
			mustOK(t, err)
			h.Write(raw)
		}
		if got := fmt.Sprintf("%x", h.Sum(nil)[:16]); got != olderLogs[rules] {
			t.Errorf("rules %d: %q", rules, got)
		}
	}
}
