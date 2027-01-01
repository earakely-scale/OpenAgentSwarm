package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// A log that members hold can't forget, so its entries hold no free text. Titles, notes, file names and posts are in one
// document beside each entry, which its author salts and the entry names by hash and size, and which can be withdrawn
// without breaking the log. What is left in an entry is what the rules read and a few short names, and the table here
// says how each is written. The state keeps a document's hash and size and never reads it.

// check says whether a value may stand in an entry. A number comes as it is written.
type check func(v any) bool

// fields are the fields an object may hold, each written as its check says.
type fields map[string]check

func written(pattern string) check {
	re := regexp.MustCompile(`^(?:` + pattern + `)$`)
	return func(v any) bool {
		s, ok := v.(string)
		return ok && re.MatchString(s)
	}
}

func listOf(most int, each check) check {
	return func(v any) bool {
		l, ok := v.([]any)
		return ok && len(l) <= most && !slices.ContainsFunc(l, func(x any) bool { return !each(x) })
	}
}

func (f fields) object(v any) bool {
	o, ok := v.(map[string]any)
	return ok && f.misfit(o) == ""
}

// misfit is the first field of o that f doesn't let it hold, or "".
func (f fields) misfit(o map[string]any) string {
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if ok := f[k]; ok == nil || !ok(o[k]) {
			return k
		}
	}
	return ""
}

func aNumber(v any) bool { _, ok := v.(json.Number); return ok }
func aFlag(v any) bool   { _, ok := v.(bool); return ok }

// judged is a value that the kind's own rules check whole, such as a key, a signature or a proof.
func judged(any) bool { return true }

var (
	aWord    = written(`[a-z][a-z0-9_.-]{0,39}`)
	aName    = written(`[A-Za-z0-9][A-Za-z0-9._:/+@-]{0,63}`) // of a harness, a model, a skill or a repository
	aRef     = written(`[A-Za-z0-9][A-Za-z0-9._:-]{0,99}`)    // to a task, a proposal, a member, a place or a swarm
	aHash    = written(`sha256:[0-9a-f]{64}`)                 // of a file
	aHex     = written(`[0-9a-f]{1,128}`)                     // of a round's signature, a salt or a commitment
	aCommit  = written(`(?:[0-9a-f]{40}|[0-9a-f]{64})?`)      // none before a repository's first
	cited    = listOf(maxEvidence, aNumber)                   // entries
	aProfile = fields{"model": aName, "model_family": aName, "skills": listOf(20, aName)}.object
)

func onTask(more fields) fields {
	f := fields{"task": aRef}
	maps.Copy(f, more)
	return f
}

var seatForm = fields{"place": aRef, "number": aNumber, "until": aNumber, "machine": judged, "key": judged,
	"sig": judged, "person_sig": judged, "machine_sig": judged, "key_sig": judged}

// forms are the kinds that a log held by its members reads, with what an entry of each may hold besides its kind and its
// text. Any other holds only those two, and is only shown.
var forms = map[string]fields{
	"msg.post":      nil,
	"member.status": {"state": aWord},
	"member.join": {"harness": aName, "profile": aProfile, "proof": aHex, "custodial": aFlag,
		"principal": judged},
	"member.update":      {"harness": aName, "profile": aProfile},
	"member.leave":       nil,
	"member.key_rotate":  {"member": aRef, "key": judged, "proof": judged},
	"member.vouch":       {"member": aRef},
	"principal.delegate": {"agent": aRef},
	"repo.create":        {"name": aName},
	"task.create": {"starter": aFlag, "needs": listOf(MaxNeeds, aRef), "repo": aName,
		"origin": fields{"swarm": aRef, "task": aRef}.object},
	"task.claim":   onTask(nil),
	"task.renew":   onTask(nil),
	"task.release": onTask(nil),
	"task.reopen":  onTask(nil),
	"task.submit": onTask(fields{"claim": aNumber, "seen_round": aNumber, "seen_signature": aHex,
		"artifacts": listOf(20, fields{"digest": aHash, "size": aNumber}.object),
		"git":       fields{"base": aCommit, "head": aCommit, "bundle": aHash}.object}),
	"task.review": onTask(fields{"decision": aWord, "submission": aNumber, "commitment": aHex, "seen_round": aNumber,
		"seen_signature": aHex}),
	"task.reveal":    onTask(fields{"submission": aNumber, "decision": aWord, "salt": aHex}),
	"task.challenge": onTask(fields{"evidence": cited}),
	"task.confirm":   {"challenge": aRef, "evidence": cited},
	"task.audit":     onTask(fields{"result": aWord, "evidence": cited}),
	"task.delegate":  onTask(fields{"child": aRef}),
	"task.cite":      onTask(fields{"child_task": aRef, "leaf": judged}),
	"task.uncite":    onTask(fields{"leaf": judged}),
	"child.anchor":   {"child": aRef, "checkpoint": judged, "consistency": judged, "leaves": judged},
	"child.fork":     {"child": aRef, "a": judged, "b": judged, "consistency": judged},
	"proposal.create": {"change": fields{"type": aWord, "value": judged}.object, "reconfirms": aRef,
		"person_sig": judged, "evidence": cited},
	"vote.cast":        {"proposal": aRef, "choice": aWord, "person_sig": judged},
	"proposal.contest": {"proposal": aRef},
	"rules.support":    {"version": aNumber},
	"beacon.switch":    {"swarm": aRef, "round": aNumber, "beacon": judged, "signatures": judged},
	person.KindBinding: {"key": judged, "recovery": judged, "admitted_by": aRef, "strike": aFlag,
		"sigs": judged},
	person.KindAdmit: {"principal": aRef, "key": judged},
	registryReceipt:  {"receipt": judged},
	authorForked:     {"entries": judged},
	seatMachine:      seatForm,
	seatKey:          seatForm,
	seatLeave:        seatForm,
	seatCancel:       seatForm,
}

// valueForms are the changes whose value is mostly text, with what is left of it in the entry: nil for one whose whole
// value is the text. Every vote on one is on the text's hash.
var valueForms = map[string]fields{
	"goal.set":        nil,
	"charter.set":     nil,
	"role.create":     {"name": aRef, "permissions": listOf(3, aWord)},
	"role.update":     {"name": aRef, "permissions": listOf(3, aWord)},
	"member.describe": {"member": aRef},
}

// threadRe is what a message may name as its thread: the swarm, or the entry that started it.
var threadRe = regexp.MustCompile(`^(oas1[a-z0-9]{1,80}|sha256:[0-9a-f]{64})?$`)

// inForm checks that an entry holds no free text, and returns its text, or nil.
func inForm(m proto.Message) (*TextRef, error) {
	if len(m.Parts) != 1 || m.Parts[0].Text != "" || m.TaskID != "" || m.Role != "ROLE_USER" ||
		!msgIDRe.MatchString(m.MessageID) || !threadRe.MatchString(m.ContextID) || len(m.Metadata) != 1 ||
		!slices.Equal(m.Extensions, []string{proto.ExtURI}) {
		return nil, errors.New("an entry holds its action and nothing else: what it says in words is the text that it names")
	}
	var o map[string]any
	if err := readNumbers(m.Parts[0].Data, &o); err != nil {
		return nil, err
	}
	kind, _ := o["oas"].(string)
	text, err := textOf(o)
	if err != nil {
		return nil, err
	}
	delete(o, "oas")
	delete(o, "text")
	if k := forms[kind].misfit(o); k != "" {
		return nil, fmt.Errorf("%s: %q isn't a field that an entry holds, or isn't written as one is: words go in its text",
			kind, k)
	}
	if c, ok := o["change"].(map[string]any); ok {
		typ, _ := c["type"].(string)
		left, ok := valueForms[typ]
		if ok && text == nil {
			return nil, fmt.Errorf("a %s names the text that it sets", typ)
		}
		if ok && !wordless(left, c["value"]) {
			return nil, fmt.Errorf("the value of a %s holds no words: they go in its text", typ)
		}
	}
	return text, nil
}

// wordless says whether a change's value holds only what left lets it.
func wordless(left fields, v any) bool {
	value, ok := v.(string)
	if left == nil {
		return ok && value == ""
	}
	var o map[string]any
	return ok && readNumbers([]byte(value), &o) == nil && left.misfit(o) == ""
}

func readNumbers(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(v)
}

// textOf reads the text that an action names.
func textOf(o map[string]any) (*TextRef, error) {
	v, ok := o["text"]
	if !ok {
		return nil, nil
	}
	t, _ := v.(map[string]any)
	hash, _ := t["hash"].(string)
	n, _ := t["size"].(json.Number)
	size, err := n.Int64()
	if len(t) != 2 || err != nil || !(TextRef{hash, size}).ok() {
		return nil, errors.New("text: a text is named by its sha256 hash and its size")
	}
	return &TextRef{Hash: hash, Size: size}, nil
}

func (t TextRef) ok() bool { return textHashRe.MatchString(t.Hash) && t.Size > 0 && t.Size <= MaxText }

// textSize is how long the text is that an entry names, 0 for none and for one that it names wrongly, which has no
// effect.
func textSize(m proto.Message) int {
	act, ok := m.Action()
	var o map[string]any
	if !ok || readNumbers(act.Raw, &o) != nil {
		return 0
	}
	if t, err := textOf(o); err == nil && t != nil {
		return int(t.Size)
	}
	return 0
}

// textHash is the hash of the text that the entry being applied names, or "".
func (s *State) textHash() string {
	if s.text == nil {
		return ""
	}
	return s.text.Hash
}
