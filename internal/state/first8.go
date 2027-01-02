package state

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gowebpki/jcs"
	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 a swarm's first entry is public for good, in the swarm's log and behind its id, so it holds no text
// and no address: each text is a salted hash and a length, with the text itself kept beside the log. The handle is
// its name, and the registry that confirms the handle is named by its key.

const rules8 = 8

// Registry is the registry of handles a first entry names, by the note key it signs receipts with.
type Registry struct {
	Name string `json:"name"`
	VKey string `json:"vkey"`
}

// TextRef stands for a text kept beside the log: the SHA-256 and length of its canonical JSON, which holds a salt.
type TextRef struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// MaxText is the longest text a TextRef may stand for.
const MaxText = order.MaxEntry

// Directory is a directory whose receipts count, by the note key it signs them with and who runs it, as that person says.
// Its address changes, so it travels beside the log.
type Directory struct {
	Name     string `json:"name"`
	VKey     string `json:"vkey"`
	Operator string `json:"operator"`
}

// First is what a rules-8 first entry says to someone who doesn't follow the swarm, such as a registry.
type First struct {
	Swarm    string
	Handle   string
	Registry *Registry // nil for a swarm with no handle for good
}

// Founding is what the state keeps of its rules-8 first entry besides what every swarm has. It is replaced, never changed
// in place.
type Founding struct {
	Registry    *Registry   `json:"registry,omitempty"`
	Directories []Directory `json:"directories,omitempty"`
	About       TextRef     `json:"about"`
	Profile     TextRef     `json:"profile"`
	// Receipt is where the registry wrote the handle down, once the log holds its receipt.
	Receipt *HandleReceipt `json:"receipt,omitempty"`
}

// HandleReceipt is the place of the swarm's row in the registry's log, and that log's root with the row as its last.
type HandleReceipt struct {
	Index int64  `json:"index"`
	Root  string `json:"root"`
}

// Genesis8 is a rules-8 first entry's action. A field left out has its default, and one that is written says something:
// an entry has one form, so nothing hides in it.
type Genesis8 struct {
	Kind        string      `json:"oas"`
	Rules       int         `json:"rules"`
	Name        string      `json:"name"`
	Registry    *Registry   `json:"registry,omitempty"`
	Directories []Directory `json:"directories,omitempty"`
	About       TextRef     `json:"about"`
	Profile     TextRef     `json:"profile"`
	Join        Join        `json:"join"`
	Policy      *Policy8    `json:"policy,omitempty"`
	Settings    *Settings8  `json:"settings,omitempty"`
	Founder     Founder8    `json:"founder"`
}

// Policy8 is the part of the voted rules that a swarm whose members hold its log has: no hosts, relays or witnesses.
type Policy8 struct {
	Voting       string            `json:"voting,omitempty"`
	Lease        uint64            `json:"lease_rounds,omitempty"`
	Windows      map[string]Window `json:"windows,omitempty"`
	Tenure       uint64            `json:"tenure_rounds,omitempty"`
	Dormancy     uint64            `json:"dormancy_rounds,omitempty"`
	SponsorEvery uint64            `json:"sponsor_rounds,omitempty"`
	GoalCooldown uint64            `json:"goal_cooldown_rounds,omitempty"`
	Extension    uint64            `json:"extension_rounds,omitempty"`
	Reconfirm    uint64            `json:"reconfirm_rounds,omitempty"`
	UpgradeLapse uint64            `json:"upgrade_lapse_rounds,omitempty"`
	Beacon       *Beacon           `json:"beacon,omitempty"`
	Review       *ReviewPolicy     `json:"review,omitempty"`
	Audit        *AuditPolicy      `json:"audit,omitempty"`
	Vouching     *Vouching         `json:"vouching,omitempty"`
	Claims       *ClaimsPolicy     `json:"claims,omitempty"`
}

// Settings8 are the settings of the seats, each left out for its default.
type Settings8 struct {
	DropAfter    uint64 `json:"drop_after_rounds,omitempty"`
	AwayAfter    uint64 `json:"away_after_rounds,omitempty"`
	RestartAfter uint64 `json:"restart_after_rounds,omitempty"`
	SeatsMin     int    `json:"seats_min,omitempty"`
	KeyLosses    int    `json:"key_losses,omitempty"`
	DirectSize   int    `json:"direct_size_bytes,omitempty"`
	DirectDays   int    `json:"direct_days,omitempty"`
}

// Founder8 is who holds the swarm's first seat: the founder's person key, with a recovery key if there is one, and the
// machine and seat key that sign its first batches. All three keys sign the rest of the entry, so nobody founds a swarm
// in someone else's name or with a key that someone else showed.
type Founder8 struct {
	Key        string `json:"key"`
	Recovery   string `json:"recovery,omitempty"`
	Machine    string `json:"machine"`
	SeatKey    string `json:"seat_key"`
	PersonSig  string `json:"person_sig"`
	MachineSig string `json:"machine_sig"`
	KeySig     string `json:"key_sig"`
}

const maxDirectories = 16

var (
	textHashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	msgIDRe    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	dirNameRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	operatorRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9 .,&()'-]{0,62}[A-Za-z0-9.)])?$`)
)

// CheckOperator refuses an operator a first entry's directory may not name: who runs it, in at most 64 plain characters.
func CheckOperator(s string) error {
	if !operatorRe.MatchString(s) {
		return errors.New("operator is who runs it, in at most 64 plain characters")
	}
	return nil
}

// CheckFirst reads a rules-8 swarm's first entry. It needs no state, and works whatever rules this build applies.
func CheckFirst(m proto.Message) (First, error) {
	g, _, err := readFirst(m)
	if err != nil {
		return First{}, err
	}
	id, _, err := proto.ID(m)
	if err != nil {
		return First{}, err
	}
	return First{Swarm: proto.SwarmIDFromGenesis(id), Handle: g.Name, Registry: g.Registry}, nil
}

// readFirst checks all that a rules-8 first entry says, which needs no state.
func readFirst(m proto.Message) (Genesis8, proto.Meta, error) {
	var g Genesis8
	meta, err := proto.Verify(m)
	if err != nil {
		return g, meta, err
	}
	if _, changed := proto.Normalized(m); changed {
		return g, meta, errors.New("the first entry's metadata isn't written in its one normal form")
	}
	if !agentIDRe.MatchString(meta.Author) || reserved[meta.Author] {
		return g, meta, fmt.Errorf("invalid founder agent id %q", meta.Author)
	}
	if meta.N != 1 || meta.Prev != "" || meta.Swarm != "" || meta.Seen != "" || len(meta.To) > 0 {
		return g, meta, errors.New("a first entry starts its author's chain and names no swarm and nobody it is to")
	}
	if len(m.Parts) != 1 || m.Parts[0].Text != "" || m.ContextID != "" || m.TaskID != "" || m.Role != "ROLE_USER" ||
		!msgIDRe.MatchString(m.MessageID) || !slices.Equal(m.Extensions, []string{proto.ExtURI}) || len(m.Metadata) != 1 {
		return g, meta, errors.New("a first entry holds its action and no text")
	}
	size, err := entrySize(m)
	if err != nil {
		return g, meta, err
	}
	act, ok := m.Action()
	if !ok || act.Kind != "swarm.genesis" {
		return g, meta, errors.New("not a swarm.genesis")
	}
	if rules := rulesNamed(act); rules != rules8 {
		return g, meta, fmt.Errorf("a first entry on rules %d, not 8", rules)
	}
	if err := readExact(act.Raw, &g, false, true); err != nil {
		return g, meta, fmt.Errorf("the first entry: %w", err)
	}
	raw, err := jcs.Transform(act.Raw)
	if err != nil {
		return g, meta, err
	}
	if back, err := proto.Canonical(g); err != nil || !bytes.Equal(back, raw) {
		return g, meta, errors.New("a first entry has every field it must have, and leaves out the others where they say nothing")
	}
	if err := g.check(meta); err != nil {
		return g, meta, err
	}
	if size += int(g.About.Size + g.Profile.Size); size > order.MaxEntry {
		return g, meta, fmt.Errorf("with its texts the first entry is %d bytes long, and at most %d are allowed", size,
			order.MaxEntry)
	}
	return g, meta, nil
}

func rulesNamed(act proto.Action) int {
	var v struct {
		Rules int `json:"rules"`
	}
	if act.Decode(&v) != nil {
		return 0
	}
	return v.Rules
}

func (g Genesis8) check(meta proto.Meta) error {
	if !handleRe.MatchString(g.Name) {
		return fmt.Errorf("%q isn't a handle", g.Name)
	}
	if g.Registry != nil {
		if err := checkRegistry(*g.Registry); err != nil {
			return err
		}
	}
	if err := checkDirectories(g.Registry, g.Directories); err != nil {
		return err
	}
	for _, t := range []struct {
		name string
		TextRef
	}{{"about", g.About}, {"profile", g.Profile}} {
		if !t.ok() {
			return fmt.Errorf("%s needs a sha256 hash and a length of 1 to %d", t.name, MaxText)
		}
	}
	if err := checkJoin8(g.Join); err != nil {
		return err
	}
	if err := checkPolicy8(g.policy()); err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	if err := g.settings().Check(); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return g.checkFounder(meta)
}

func checkJoin8(j Join) error {
	switch j.Mode {
	case "open":
		if j.Key != "" || j.Salt != "" {
			return errors.New("join: an open swarm has no join key")
		}
	case "password":
		if _, err := proto.ParseDIDKey(j.Key); err != nil {
			return fmt.Errorf("join: key: %w", err)
		}
		if salt, err := hex.DecodeString(j.Salt); err != nil || len(salt) != 16 || hex.EncodeToString(salt) != j.Salt {
			return errors.New("join: salt is 16 bytes in hex")
		}
	default:
		return fmt.Errorf("unknown join mode %q", j.Mode)
	}
	return nil
}

func (g Genesis8) policy() Policy {
	var q Policy8
	if g.Policy != nil {
		q = *g.Policy
	}
	return Policy{Voting: cmp.Or(q.Voting, "earned"), MinOpen: DefaultMinOpen,
		MaxOpen: DefaultMaxOpen, Lease: orDefault(q.Lease, LeaseRounds), Windows: q.Windows,
		Tenure: q.Tenure, Dormancy: q.Dormancy, SponsorEvery: q.SponsorEvery, GoalCooldown: q.GoalCooldown,
		Extension: q.Extension, Reconfirm: q.Reconfirm, UpgradeLapse: q.UpgradeLapse, Beacon: q.Beacon,
		Review: q.Review, Audit: q.Audit, Vouching: q.Vouching, Claims: q.Claims}
}

func checkPolicy8(p Policy) error {
	if p.Voting != "earned" && p.Voting != "all" {
		return fmt.Errorf("voting must be earned or all, not %q", p.Voting)
	}
	if err := checkGovPolicy(withoutFedWindows(p, rules8)); err != nil {
		return err
	}
	if err := checkDrawDelay8(p.Review); err != nil {
		return err
	}
	if p.Audit != nil {
		if err := checkAuditPolicy(*p.Audit); err != nil {
			return err
		}
	}
	if err := checkVouching(p.Vouching); err != nil {
		return err
	}
	return checkClaimsPolicy(p.Claims)
}

func (g Genesis8) settings() SeatSettings {
	c := DefaultSeatSettings()
	if q := g.Settings; q != nil {
		c = SeatSettings{DropAfter: cmp.Or(q.DropAfter, c.DropAfter), AwayAfter: cmp.Or(q.AwayAfter, c.AwayAfter),
			RestartAfter: cmp.Or(q.RestartAfter, c.RestartAfter), SeatsMin: cmp.Or(q.SeatsMin, c.SeatsMin),
			KeyLosses: cmp.Or(q.KeyLosses, c.KeyLosses), DirectSize: cmp.Or(q.DirectSize, c.DirectSize),
			DirectDays: cmp.Or(q.DirectDays, c.DirectDays)}
	}
	return c
}

// statements are what the founder's three keys sign: the person's, and the machine's and the seat key's, which is one
// text. They cover the whole action but the signatures, and the agent and its key, which sign the entry itself.
func (g Genesis8) statements(agent, key string) (byPerson, byKeys []byte) {
	f := &g.Founder
	f.PersonSig, f.MachineSig, f.KeySig = "", "", ""
	sum := sha256.Sum256(mustCanonical(g))
	hash := "sha256:" + hex.EncodeToString(sum[:])
	return person.FoundingStatement(agent, key, f.Machine, f.SeatKey, hash).Bytes(),
		SeatKeyStatement(hash, "swarm.genesis", key, 0, 1, 0, f.Machine, f.SeatKey, "")
}

func (g Genesis8) checkFounder(meta proto.Meta) error {
	f := g.Founder
	pk, err := person.ParseKey(f.Key)
	if err != nil {
		return fmt.Errorf("founder: key: %w", err)
	}
	used := map[string]string{}
	distinct := func(what string, pub []byte) error {
		if other := used[string(pub)]; other != "" {
			return fmt.Errorf("founder: %s and %s are one key", other, what)
		}
		used[string(pub)] = what
		return nil
	}
	if err := distinct("key", pk.Pub); err != nil {
		return err
	}
	if f.Recovery != "" {
		rk, err := person.ParseKey(f.Recovery)
		if err != nil {
			return fmt.Errorf("founder: recovery: %w", err)
		}
		if err := distinct("recovery", rk.Pub); err != nil {
			return err
		}
	}
	for _, k := range []struct{ what, did string }{{"the agent's", meta.Key}, {"machine", f.Machine}, {"seat_key", f.SeatKey}} {
		pub, err := proto.ParseDIDKey(k.did)
		if err != nil {
			return fmt.Errorf("founder: %s: %w", k.what, err)
		}
		if err := distinct(k.what, pub); err != nil {
			return err
		}
	}
	byPerson, byKeys := g.statements(meta.Author, meta.Key)
	if err := person.VerifyBase64(pk, byPerson, f.PersonSig); err != nil {
		return fmt.Errorf("founder: person_sig: %w", err)
	}
	if err := keySigned(f.Machine, byKeys, f.MachineSig); err != nil {
		return fmt.Errorf("founder: machine_sig: %w", err)
	}
	if err := keySigned(f.SeatKey, byKeys, f.KeySig); err != nil {
		return fmt.Errorf("founder: key_sig: %w", err)
	}
	return nil
}

// SignFirst makes a swarm's first entry of g, signed by the founder's person, as person signs a statement (an SSHSIG in
// standard base64), by the machine and its seat key, and by the founder's agent.
func SignFirst(g Genesis8, agent string, key, machine, seat ed25519.PrivateKey, person func([]byte) (string, error)) (proto.Message, error) {
	did := func(k ed25519.PrivateKey) string { return proto.DIDKey(k.Public().(ed25519.PublicKey)) }
	g.Kind, g.Rules, g.Founder.Machine, g.Founder.SeatKey = "swarm.genesis", rules8, did(machine), did(seat)
	byPerson, byKeys := g.statements(agent, did(key))
	sig, err := person(byPerson)
	if err != nil {
		return proto.Message{}, err
	}
	g.Founder.PersonSig = sig
	g.Founder.MachineSig = hex.EncodeToString(ed25519.Sign(machine, byKeys))
	g.Founder.KeySig = hex.EncodeToString(ed25519.Sign(seat, byKeys))
	m, err := proto.NewMessage("", g, "")
	if err != nil {
		return m, err
	}
	if err := proto.Sign(&m, proto.Meta{Author: agent, N: 1}, key); err != nil {
		return m, err
	}
	_, err = CheckFirst(m)
	return m, err
}

// genesis8 starts a swarm whose members hold its log from its first entry on. Its founder holds the one seat.
func (s *State) genesis8(id string, m proto.Message) error {
	g, meta, err := readFirst(m)
	if err != nil {
		return err
	}
	settings := g.settings()
	s.SwarmID, s.Rules = proto.SwarmIDFromGenesis(id), g.Rules
	s.Name, s.GoalVersion, s.GoalHistory = g.Name, 1, []string{""}
	s.Join, s.Policy, s.Seating = g.Join, g.policy(), &settings
	s.Founding = &Founding{Registry: g.Registry, Directories: g.Directories, About: g.About, Profile: g.Profile}
	s.Founder = meta.Author
	place := principalFor(id)
	s.insertMember(&Member{ID: meta.Author, Key: meta.Key, Principal: place, Roles: []string{"founder", "voter"}, N: 1,
		Last: id, Vouched: s.VouchingOn() != nil})
	s.insertKey(meta.Key, meta.Author)
	s.bindDo(place, person.Action{Key: g.Founder.Key, Recovery: g.Founder.Recovery})
	s.holdByMembers(map[string]*Seat{place: {Machine: g.Founder.Machine, Key: g.Founder.SeatKey, Number: 1, Seated: true,
		Signs: g.Founder.SeatKey}})
	return nil
}

func checkDirectories(r *Registry, ds []Directory) error {
	if len(ds) > maxDirectories {
		return fmt.Errorf("directories: %d, and at most %d are allowed", len(ds), maxDirectories)
	}
	names, keys := map[string]bool{}, map[string]bool{}
	for _, d := range ds {
		if !dirNameRe.MatchString(d.Name) {
			return fmt.Errorf("directories: %q isn't a directory's name", d.Name)
		}
		if err := checkNoteKey(d.Name, d.VKey); err != nil {
			return fmt.Errorf("directory %q: %w", d.Name, err)
		}
		if err := CheckOperator(d.Operator); err != nil {
			return fmt.Errorf("directory %q: %w", d.Name, err)
		}
		_, key, _ := strings.Cut(d.VKey, "+")
		_, key, _ = strings.Cut(key, "+")
		if names[d.Name] || keys[key] {
			return fmt.Errorf("directory %q is named twice", d.Name)
		}
		names[d.Name], keys[key] = true, true
	}
	if r != nil && !names[r.Name] {
		return fmt.Errorf("directories: the registry, %s, is one of them", r.Name)
	}
	return nil
}

// registryReceipt is the kind of the entry that brings the registry's receipt for the swarm's handle. Any member may
// send it, and the first one that holds counts.
const registryReceipt = "registry.receipt"

func (s *State) registryReceipt(act proto.Action) (string, error) {
	var e struct {
		Receipt string `json:"receipt"`
	}
	if err := s.read(act, &e); err != nil {
		return "", err
	}
	if s.Founding == nil || s.Founding.Registry == nil {
		return "", errors.New("the swarm names no registry, so it has no handle to confirm")
	}
	if s.Founding.Receipt != nil {
		return "", errors.New("the log holds the registry's receipt already")
	}
	r, err := readReceipt(*s.Founding.Registry, s.Name, s.SwarmID, e.Receipt)
	if err != nil {
		return "", err
	}
	f := *s.Founding
	f.Receipt = &r
	s.Founding = &f
	return fmt.Sprintf("%s is confirmed by %s", s.Name, f.Registry.Name), nil
}

// readReceipt checks a receipt of the registry r for a swarm's handle.
func readReceipt(r Registry, handle, swarm, signed string) (HandleReceipt, error) {
	v, err := note.NewVerifier(r.VKey)
	if err != nil {
		return HandleReceipt{}, err
	}
	n, err := note.Open([]byte(signed), note.VerifierList(v))
	if err != nil {
		return HandleReceipt{}, fmt.Errorf("the receipt isn't signed by %s: %w", r.Name, err)
	}
	rest, ok := strings.CutPrefix(n.Text, fmt.Sprintf("%s/registry receipt\nhandle %s\nswarm %s\nindex ", r.Name, handle, swarm))
	index, root, cut := strings.Cut(rest, "\nroot ")
	at, err := strconv.ParseInt(index, 10, 64)
	if !ok || !cut || err != nil || at < 0 || strconv.FormatInt(at, 10) != index {
		return HandleReceipt{}, fmt.Errorf("the receipt isn't for %s as the handle of this swarm", handle)
	}
	root, ok = strings.CutSuffix(root, "\n")
	if raw, err := base64.StdEncoding.Strict().DecodeString(root); !ok || err != nil || len(raw) != sha256.Size ||
		base64.StdEncoding.EncodeToString(raw) != root {
		return HandleReceipt{}, errors.New("the receipt's root isn't a hash")
	}
	return HandleReceipt{Index: at, Root: root}, nil
}

// checkRegistry takes a plain Ed25519 note key only: a witness's cosignature key can't sign a receipt.
func checkRegistry(r Registry) error {
	if err := checkNoteKey(r.Name, r.VKey); err != nil {
		return fmt.Errorf("registry %q: %w", r.Name, err)
	}
	return nil
}

func checkNoteKey(name, vkey string) error {
	if _, err := note.NewVerifier(vkey); err != nil {
		return fmt.Errorf("vkey: %w", err)
	}
	if of, _, _ := strings.Cut(vkey, "+"); of != name {
		return fmt.Errorf("its vkey names %q", of)
	}
	return nil
}
