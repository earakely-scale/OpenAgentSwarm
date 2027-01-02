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
// says how each is written. An entry that holds anything else can't be logged. The state keeps a document's hash and size
// and never reads it.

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

func aNumber(v any) bool  { _, ok := v.(json.Number); return ok }
func aFlag(v any) bool    { _, ok := v.(bool); return ok }
func aString(v any) bool  { _, ok := v.(string); return ok }
func anObject(v any) bool { _, ok := v.(map[string]any); return ok }

var (
	aWord      = written(`[a-z][a-z0-9_.-]{0,39}`)
	aName      = written(`[A-Za-z0-9][A-Za-z0-9._:/+@-]{0,63}`) // of a harness, a model, a skill or a repository
	aRef       = written(`[A-Za-z0-9][A-Za-z0-9._:-]{0,99}`)    // to a task, a proposal, a member, a place or a swarm
	aHash      = written(`sha256:[0-9a-f]{64}`)                 // of a file or an entry
	aBareHash  = written(`[0-9a-f]{64}`)
	anOwnStart = written(`([0-9a-f]{64})?`) // none if nobody went on alone
	aTime      = written(`[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z`)
	aHex       = written(`[0-9a-f]{1,128}`)                // of a round's signature, a salt or a commitment
	aCommit    = written(`(?:[0-9a-f]{40}|[0-9a-f]{64})?`) // none before a repository's first
	aKey       = written(`did:key:[A-Za-z0-9]{1,100}|(?:sk-)?ssh-ed25519(?:@openssh\.com)? [A-Za-z0-9+/=]{1,700}`)
	aSig       = written(`[A-Za-z0-9+/=_.-]{1,1000}`)
	signedAt   = fields{"round": aNumber, "sig": aSig}.object // a person's signature, and the round it names
	aReceipt   = written(`[a-z0-9.-]{1,253}/registry receipt\nhandle [a-z0-9-]{1,41}\nswarm [a-z0-9]{1,100}\nindex [0-9]{1,19}\n` +
		`root [A-Za-z0-9+/=]{44}\n\n— [a-z0-9.-]{1,253} [A-Za-z0-9+/=]{1,200}\n`)
	aSeen = written(`[a-z0-9.-]{1,253}/seen receipt\nswarm [a-z0-9]{1,100}\nstart [0-9a-f]{64}\nround [0-9]{1,20}\n\n` +
		`— [a-z0-9.-]{1,253} [A-Za-z0-9+/=]{1,200}\n`)
	aHead    = written(`[1-9][0-9]{0,18} [A-Za-z0-9+/=]{1,100}`) // of the log
	cited    = listOf(maxEvidence, aNumber)                      // entries
	aProfile = fields{"model": aName, "model_family": aName, "skills": listOf(20, aName)}.object
)

func onTask(more fields) fields {
	f := fields{"task": aRef}
	maps.Copy(f, more)
	return f
}

var seatForm = fields{"place": aRef, "number": aNumber, "until": aNumber, "seen": aHead, "machine": aKey, "key": aKey, "sig": aSig,
	"person_sig": aSig, "machine_sig": aSig, "key_sig": aSig}

// twiceForm is the form of two things that one seat key signed.
var twiceForm = func() check {
	epoch := fields{"swarm": aRef, "epoch": aNumber, "start": aBareHash}
	header := fields{"v": aNumber, "view": aNumber, "parent": aBareHash, "seats": aBareHash, "next_seats": aBareHash, "body": aBareHash,
		"proof": aBareHash, "round": aNumber, "size": aNumber, "root": aBareHash, "state": aBareHash}
	maps.Copy(header, epoch)
	return fields{"epoch": epoch.object,
		"signed": listOf(2, fields{"kind": aWord, "seat": aRef, "view": aNumber, "batch": aBareHash, "owed": aBareHash, "saw": aWord,
			"round": aNumber, "sig": aSig}.object),
		"led": listOf(2, fields{"header": header.object, "sig": aSig}.object)}.object
}()

// forms are the kinds that are read from a log held by its members, with what an entry of each may hold besides its kind and its
// text. Any other holds only those two, and is only shown. Kinds about a child or a parent swarm aren't here, so they do
// nothing: a child's checkpoints are checked by its host's key, and a swarm whose members hold its log has none.
var forms = map[string]fields{
	"msg.post":      nil,
	"member.status": {"state": aWord, "reason": aWord, "until": aTime},
	"member.join": {"harness": aName, "profile": aProfile, "proof": aHex, "custodial": aFlag, "network_key": aKey, "network_sig": aHex,
		"principal": fields{"id": aRef, "by": aRef, "sig": aSig}.object},
	"member.update": {"harness": aName, "profile": aProfile},
	"member.leave":  {"person_sig": aSig, "seen": aHead},
	"member.key_rotate": {"member": aRef, "key": aKey, "proof": aHex, "network_key": aKey, "network_sig": aHex, "person_sig": aSig,
		"seen": aHead},
	memberMachine:        {"network_key": aKey, "network_sig": aHex, "inbox": aFlag, "drop": aFlag},
	"member.vouch":       {"member": aRef},
	"principal.delegate": {"agent": aRef},
	"repo.create":        {"name": aName},
	"task.create":        {"starter": aFlag, "needs": listOf(MaxNeeds, aRef), "repo": aName},
	"task.claim":         onTask(nil),
	"task.renew":         onTask(nil),
	"task.release":       onTask(nil),
	"task.reopen":        onTask(nil),
	"task.submit": onTask(fields{"claim": aNumber, "seen_round": aNumber, "seen_signature": aHex,
		"artifacts": listOf(20, fields{"digest": aHash, "size": aNumber}.object),
		"git":       fields{"base": aCommit, "head": aCommit, "bundle": aHash}.object}),
	"task.review": onTask(fields{"decision": aWord, "submission": aNumber, "commitment": aHex, "seen_round": aNumber,
		"seen_signature": aHex}),
	"task.reveal":    onTask(fields{"submission": aNumber, "decision": aWord, "salt": aHex}),
	"task.challenge": onTask(fields{"evidence": cited}),
	"task.confirm":   {"challenge": aRef, "evidence": cited},
	"task.audit":     onTask(fields{"result": aWord, "evidence": cited}),
	"proposal.create": {"change": fields{"type": aWord, "value": aString}.object, "reconfirms": aRef,
		"person_sig": fields{"round": aNumber, "sig": aSig, "seen": aHead}.object, "evidence": cited},
	"vote.cast":        {"proposal": aRef, "choice": aWord, "person_sig": signedAt},
	"proposal.contest": {"proposal": aRef},
	"rules.support": {"version": aNumber, "seat": fields{"proposal": aRef, "place": aRef, "on": aFlag, "round": aNumber,
		"sig": aSig}.object},
	// The rules don't read these, but bridges do.
	"member.report": {"subject": aRef, "kind": aWord, "evidence": listOf(10, aHash)},
	"audit.check": onTask(fields{"repo": aName, "step": aNumber, "base": aCommit, "head": aCommit, "exit": aNumber,
		"output": aHash}),
	"challenge.evidence": onTask(fields{"repo": aName, "head": aCommit, "lines": listOf(2, aNumber), "exit": aNumber,
		"log": fields{"digest": aHash, "size": aNumber}.object}),
	"challenge.rerun": onTask(fields{"challenge": aRef, "base": aCommit, "head": aCommit, "matched": aFlag, "output": aHash}),
	person.KindBinding: {"key": aKey, "recovery": aKey, "admitted_by": aRef, "strike": aFlag,
		"sigs": listOf(4, fields{"key": aKey, "sig": aSig}.object)},
	person.KindAdmit: {"principal": aRef, "key": aKey},
	registryReceipt:  {"receipt": aReceipt},
	logSeen:          {"receipt": aSeen, "others": listOf(8, aBareHash)},
	logDrop:          {"start": aBareHash, "kept": aBareHash, "last": aBareHash, "receipts": listOf(2, aSeen)},
	logEnd: {"since": aNumber, "before": anOwnStart, "own": anOwnStart, "start": aStart, "kept": aBareHash, "last": aBareHash,
		"person_sig": fields{"round": aNumber, "sig": aSig, "seen": aHead}.object},
	authorForked: {"entries": listOf(2, anObject)},
	contentHold:  {"entry": aNumber, "file": aHash},
	seatMachine:  seatForm,
	seatKey:      seatForm,
	seatLeave:    seatForm,
	seatCancel:   seatForm,
	seatTwice:    {"place": aRef, "proof": twiceForm},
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

// plainForms are the other changes that such a log takes, with how the value of each is written.
var plainForms = map[string]check{
	"role.delete":    aRef,
	"role.grant":     valueOf[RoleGrant],
	"role.revoke":    valueOf[RoleGrant],
	"member.remove":  aRef,
	"policy.set":     valueOf[policyChange6],
	seatsSet:         seatsValue,
	logEnd:           endValue,
	"rules.set":      written(`[0-9]{1,6}(?:@[0-9]{1,16})?`),
	"repo.reset":     written(`[a-z0-9-]{1,41}@[0-9]{1,16}`),
	"person.unbind":  aRef,
	"governance.set": valueOf[governanceSet],
	"juror.seat":     valueOf[jurorSeat],
	"juror.unseat":   valueOf[jurorUnseat],
	"checker.permit": valueOf[checkerPermit],
	contentWithdraw:  valueOf[ItemRef],
	membersRemove:    valueOf[removals],
}

// valueOf says whether a value is the one way to write a T, with no long string and none that has a space.
func valueOf[T any](v any) bool {
	value, ok := v.(string)
	if !ok || readValue(value, new(T)) != nil {
		return false
	}
	o, err := once([]byte(value))
	return err == nil && unbroken(o)
}

var pieceRe = regexp.MustCompile(`^[!-\[\]-~]{0,300}$`)

func unbroken(v any) bool {
	switch v := v.(type) {
	case string:
		return pieceRe.MatchString(v)
	case []any:
		return !slices.ContainsFunc(v, func(x any) bool { return !unbroken(x) })
	case map[string]any:
		for k, x := range v {
			if !pieceRe.MatchString(k) || !unbroken(x) {
				return false
			}
		}
	}
	return true
}

// once reads an object that is written in its one way, which also repeats no key.
func once(raw []byte) (map[string]any, error) {
	var o map[string]any
	if err := readNumbers(raw, &o); err != nil {
		return nil, err
	}
	if back, err := proto.Canonical(o); err != nil || !bytes.Equal(back, raw) {
		return nil, errors.New("it isn't written in its canonical form, or repeats a key")
	}
	return o, nil
}

var kindRe = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

// threadRe is what a message may name as its thread: the swarm, or the entry that started it.
var threadRe = regexp.MustCompile(`^(oas1[a-z0-9]{1,80}|sha256:[0-9a-f]{64})?$`)

// inForm checks that an entry holds no free text. It returns the entry as its author signed it, in canonical form,
// whatever spelling it came in, and its text, or nil.
func inForm(m proto.Message) (proto.Message, *TextRef, error) {
	c, err := proto.Canonical(m)
	if err == nil {
		m, err = exactMessage(c)
	}
	if err != nil {
		return m, nil, err
	}
	text, err := actionInForm(m)
	return m, text, err
}

// NamedText is the text that an entry names, or nil. An entry that isn't in its exact form returns an error.
func NamedText(m proto.Message) (*TextRef, error) {
	_, text, err := inForm(m)
	return text, err
}

func actionInForm(m proto.Message) (*TextRef, error) {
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
	if !kindRe.MatchString(kind) {
		return nil, fmt.Errorf("%q isn't a kind of entry", kind)
	}
	if kind == "clock.step" {
		return nil, errors.New("clock.step: a batch moves the clock, and no entry does")
	}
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
	if change, ok := o["change"].(map[string]any); ok {
		if err := changeInForm(change, text); err != nil {
			return nil, fmt.Errorf("%s: %w", kind, err)
		}
	}
	if kind == authorForked {
		pair, _ := o["entries"].([]any)
		for i, e := range pair {
			if err := messageInForm(e); err != nil {
				return nil, fmt.Errorf("%s: entry %d: %w", kind, i, err)
			}
		}
	}
	return text, nil
}

func changeInForm(change map[string]any, text *TextRef) error {
	typ, _ := change["type"].(string)
	if left, ok := valueForms[typ]; ok {
		if text == nil {
			return fmt.Errorf("a %s names the text that it sets", typ)
		}
		if !wordless(left, change["value"]) {
			return fmt.Errorf("the value of a %s holds no words: they go in its text", typ)
		}
		return nil
	}
	written := plainForms[typ]
	if written == nil {
		return fmt.Errorf("a swarm whose members hold its log takes no change %q", typ)
	}
	if !written(change["value"]) {
		return fmt.Errorf("the value of the %s isn't written as one is", typ)
	}
	return nil
}

func messageInForm(v any) error {
	raw, err := proto.Canonical(v)
	if err != nil {
		return err
	}
	m, err := exactMessage(raw)
	if err != nil {
		return err
	}
	_, err = actionInForm(m)
	return err
}

// wordless says whether a change's value holds only what left lets it.
func wordless(left fields, v any) bool {
	value, ok := v.(string)
	if left == nil {
		return ok && value == ""
	}
	if !ok {
		return false
	}
	o, err := once([]byte(value))
	return err == nil && left.misfit(o) == ""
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

// textSize is how long the text is that an entry names, 0 for none and for one that it names wrongly, which
// can't be logged.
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
