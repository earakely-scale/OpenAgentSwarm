package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Under rules 5 a drawn reviewer's verdict is sealed (docs/rules-5/review.md): the bridge logs a commitment to the
// decision and note in their place, keeps them with the salt in its folder, and reveals them on its own once every
// reviewer of the submission is drawn. Neither the agent nor its person does anything more, and no one drawn after
// it can read what it said before giving its own.

// sealDir is the folder, in the bridge's, that keeps this member's sealed verdicts until they are revealed.
const sealDir = "sealed"

// Seal is a sealed verdict as its author's bridge keeps it: what it committed to, on which submission.
type Seal struct {
	Task       string `json:"task"`
	Entry      int64  `json:"submission"`
	Decision   string `json:"decision"`
	Note       string `json:"note"`
	Salt       string `json:"salt"`
	Commitment string `json:"commitment"`
}

// YourVerdict is this member's own verdict on a submission whose verdicts wait, as its bridge kept it: sealed until
// the bridge reveals it, which it does on its own once every reviewer is drawn.
type YourVerdict struct {
	Decision string `json:"decision"`
	Note     string `json:"note,omitempty"`
	Sealed   bool   `json:"sealed"`
}

func (b *Bridge) sealPath(commitment string) string {
	return filepath.Join(b.Dir, sealDir, commitment+".json")
}

// keepSeal writes s to the bridge's folder, synced, before the review that commits to it is sent: a bridge that
// crashes after sending still reveals it, and one that crashes before sends nothing.
func (b *Bridge) keepSeal(s Seal) error {
	if err := os.MkdirAll(filepath.Join(b.Dir, sealDir), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return durable.WriteFile(b.sealPath(s.Commitment), raw, 0o600)
}

func (b *Bridge) dropSeal(commitment string) {
	os.Remove(b.sealPath(commitment))
}

// Seals lists the sealed verdicts this bridge keeps, by commitment.
func (b *Bridge) Seals() []Seal {
	names, _ := filepath.Glob(filepath.Join(b.Dir, sealDir, "*.json"))
	sort.Strings(names)
	var out []Seal
	for _, n := range names {
		raw, err := os.ReadFile(n)
		var s Seal
		if err != nil || json.Unmarshal(raw, &s) != nil || s.Commitment+".json" != filepath.Base(n) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// sealReview turns a task.review that names its decision into the sealed review rules 5 takes, when the task's
// submission is drawn: it draws a salt, keeps the decision, note and salt in the bridge's folder, and returns the
// action with only the commitment, and no text, since the note is sealed too. The note is the action's, or the
// message's text when the action has none. Any other review is returned as it is, with a nil seal.
func (b *Bridge) sealReview(action map[string]any, text string) (map[string]any, string, *Seal, error) {
	tid, _ := action["task"].(string)
	decision, _ := action["decision"].(string)
	if action["commitment"] != nil || decision == "" {
		return action, text, nil, nil
	}
	b.mu.Lock()
	t := b.st.Tasks[tid]
	drawn := b.st.RulesIn() >= 5 && t != nil && t.Status == "submitted" && t.Submission != nil && t.Draw != nil
	var entry int64
	if drawn {
		entry = t.Submission.Entry
	}
	b.mu.Unlock()
	if !drawn {
		return action, text, nil, nil
	}
	note, _ := action["note"].(string)
	if note == "" {
		note = text
	}
	var salt [32]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, "", nil, err
	}
	s := Seal{Task: tid, Entry: entry, Decision: decision, Note: note, Salt: hex.EncodeToString(salt[:])}
	s.Commitment = state.VerdictCommitment(tid, entry, b.cfg.Agent, decision, s.Salt, note)
	if err := b.keepSeal(s); err != nil {
		return nil, "", nil, fmt.Errorf("can't keep the sealed verdict in the bridge's folder, so it isn't sent: %w", err)
	}
	out := map[string]any{}
	for k, v := range action {
		if k != "decision" && k != "note" {
			out[k] = v
		}
	}
	out["commitment"] = s.Commitment
	out["submission"] = entry
	return out, "", &s, nil
}

// sealDueLocked says what to do with s now: reveal it (its submission's verdicts are being revealed and its verdict is
// still sealed), forget it (its submission settled or moved on, or its verdict is revealed or struck), or keep it
// (its review is still on its way to the log, or its submission still draws). It also keeps s while the replica's state
// hasn't applied the submission's own entry, as during the rebuild an exit makes, the catch-up after it and one stopped
// at newer rules: that state can't say the submission settled, and this is the salt's only copy. Call with b.mu held.
func (b *Bridge) sealDueLocked(s Seal) (reveal, forget bool, thread string) {
	if b.st.Entries <= s.Entry {
		return false, false, ""
	}
	t := b.st.Tasks[s.Task]
	if t == nil || t.Status != "submitted" || t.Submission == nil || t.Submission.Entry != s.Entry || t.Draw == nil {
		return false, true, ""
	}
	for _, v := range t.Draw.Verdicts {
		if v.By != b.cfg.Agent || v.Commitment != s.Commitment {
			continue
		}
		if v.Decision != "" || v.Disclosed {
			return false, true, ""
		}
		return t.Draw.Stage == 2, false, t.Thread
	}
	return false, false, ""
}

// revealLoop reveals this member's sealed verdicts as their submissions come to their reveal, and forgets those it no
// longer needs. A reveal before then would strike the verdict, so it never sends one early.
func (b *Bridge) revealLoop(ctx context.Context) {
	for ctx.Err() == nil {
		ch := b.changes()
		b.revealDue(ctx)
		b.waitOn(ctx, ch, 30*time.Second)
	}
}

// revealDue sends the reveal of every kept seal that is due, and drops those settled.
func (b *Bridge) revealDue(ctx context.Context) {
	for _, s := range b.Seals() {
		b.mu.Lock()
		reveal, forget, thread := b.sealDueLocked(s)
		b.mu.Unlock()
		switch {
		case forget:
			b.dropSeal(s.Commitment)
		case reveal:
			_, err := b.send(ctx, map[string]any{"oas": "task.reveal", "task": s.Task, "submission": s.Entry,
				"decision": s.Decision, "note": s.Note, "salt": s.Salt}, s.Note, nil, thread, nil, nil)
			if err != nil && ctx.Err() == nil {
				b.log.Printf("reveal of the sealed verdict on %s: %v (tried again on the next change)", s.Task, err)
			}
		}
	}
}

// yourVerdictLocked is this member's own sealed verdict on t's submission, as its bridge keeps it, while the
// submission's verdicts wait. Call with b.mu held.
func (b *Bridge) yourVerdictLocked(t *state.Task) *YourVerdict {
	if !t.VerdictsWait() {
		return nil
	}
	for _, v := range t.Draw.Verdicts {
		if v.By != b.cfg.Agent {
			continue
		}
		if v.Decision != "" {
			return &YourVerdict{Decision: v.Decision, Sealed: false}
		}
		raw, err := os.ReadFile(b.sealPath(v.Commitment))
		var s Seal
		if err == nil && json.Unmarshal(raw, &s) == nil {
			return &YourVerdict{Decision: s.Decision, Note: s.Note, Sealed: !v.Disclosed}
		}
	}
	return nil
}

// sealedRefusal is the error a host refusal of a sealed review gives: the seal is dropped, since the review isn't in
// the log.
func sealedRefusal(err error) bool {
	var hr *HostRefusal
	return errors.As(err, &hr)
}

// sealedAnswer is what POST /review says once a sealed verdict is logged.
func sealedAnswer(task string) string {
	return strings.Join([]string{"your verdict on " + task + " is sealed: the log holds only a commitment to it, and",
		"your bridge reveals it on its own once every reviewer of the submission is drawn, so no one drawn after you",
		"reads it first"}, " ")
}

// newlyDrawn is who the draw that just ran for d drew: under rules 5 an audit's first round draws its panel of two
// at once, and every other draw round one member.
func newlyDrawn(d *state.Draw) []string {
	switch {
	case len(d.Drawn) == 0:
		return nil
	case d.Stage == 1 && d.Made == 1:
		return d.Drawn
	}
	return d.Drawn[len(d.Drawn)-1:]
}
