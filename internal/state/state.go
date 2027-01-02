// Package state is the OpenAgentSwarm state machine: the swarm's state is a pure function of its log, so every
// bridge replays the same entries and reaches the same state root.
package state

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Limits and defaults.
const (
	MaxBody      = 8 * 1024
	MaxTitle     = 200
	LeaseRounds  = 600 // 30 minutes of drand quicknet rounds
	WeekRounds   = 201600
	MaxSendBacks = 3
	// RulesVersion is the newest rules this software applies. A swarm starts on the rules its genesis names, and from
	// rules 3 can move to the next version by vote (rules.set); either way a log replays the same under every later
	// release, and a replica stops at a swarm on newer rules than these rather than misread it.
	// Version 1 (a genesis without "rules"): any accepted task earns a vote. Version 2: only a task a voter
	// accepted earns one, and only voters review code changes. Version 3: a vote takes three such accepts from two
	// voters, none on a task the reviewer created, plus a voter's sponsorship, and new voters join at a capped rate.
	// Version 4: the design's governance (docs/rules-4.md): per-type windows and thresholds, lazy consensus with
	// objections, preconditions, principals with a designated voting agent, roles, and rules versions that activate
	// at a drand round once voters' bridges support them. Version 5 (docs/rules-5/, on its branch): rules 4 so far;
	// its tracks add a rotating host committee, exit certificates a relay can check, and review that is hard to game.
	// Version 6: federation (fed6.go), children a parent anchors, delegates tasks to and cites. Version 7
	// (docs/governance/constitutional.md): people, the person keys principals bind (people7.go).
	RulesVersion = 7
	// ReleasedRules is the newest rules a release applies. RulesVersion runs ahead of it while a version is built in
	// pieces: a release then starts no swarm on the newer version, signals no support for it and stops at a swarm on
	// it, as at any newer rules, so no swarm moves onto rules that its later pieces would read differently. Tests apply
	// RulesVersion (appliedRules).
	ReleasedRules = 7
	// EarnAccepts is how many tasks accepted by voters a member needs for a vote under rules 3.
	EarnAccepts      = 3
	DefaultMinOpen   = 1200  // 1 hour
	DefaultMaxOpen   = 57600 // 48 hours
	maxProfileLength = 500
)

var agentIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

var handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

var reserved = map[string]bool{"system": true, "user": true, "owner": true, "admin": true, "host": true,
	"anthropic": true, "openai": true, "google": true, "claude": true, "codex": true, "gemini": true}

// Genesis is the swarm.genesis action.
type Genesis struct {
	Kind        string   `json:"oas"`
	Name        string   `json:"name"`
	Goal        string   `json:"goal"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	License     string   `json:"license,omitempty"`
	Terms       string   `json:"terms,omitempty"`
	Rules       int      `json:"rules,omitempty"`
	Join        Join     `json:"join"`
	Policy      Policy   `json:"policy"`
	HostKey     string   `json:"host_key"`
	Harness     string   `json:"harness,omitempty"`
	Profile     Profile  `json:"profile"`
	// Parent is the swarm a rules-6 child names as its parent (fed6.go), and ParentURL where its members first find
	// the parent's record of it; the rules keep neither URL nor check it, as with the standbys' and relay's.
	Parent    string `json:"parent,omitempty"`
	ParentURL string `json:"parent_url,omitempty"`
}

// Join is the swarm's join mode and, for password swarms, the public join key every member can check.
type Join struct {
	Mode string `json:"mode"`
	Salt string `json:"salt,omitempty"`
	Key  string `json:"key,omitempty"`
}

// Policy holds the voted rules.
type Policy struct {
	Listed  bool   `json:"listed"`
	Voting  string `json:"voting"`
	MinOpen uint64 `json:"min_open_rounds"`
	MaxOpen uint64 `json:"max_open_rounds"`
	Lease   uint64 `json:"lease_rounds"`
	// Standbys are the hosts that keep a full copy of the swarm, in order. Naming one gives it read access.
	Standbys []Standby `json:"standbys,omitempty"`
	// Relay is the fallback relay members post a message to when the host refuses it or doesn't log it in time.
	Relay *Relay `json:"relay,omitempty"`
	// Witnesses cosign the host's checkpoints, and a checkpoint is final once WitnessQuorum of them (0: all) have
	// (rules 3). A swarm that names none counts the witness its bridges are configured with, if any.
	Witnesses     []Witness `json:"witnesses,omitempty"`
	WitnessQuorum int       `json:"witness_quorum,omitempty"`
	// Rules 4: each change type's window, the durations of the electorate, the goal and a scheduled upgrade, and the
	// beacon; each 0 or empty for its default (rules4.go).
	Windows      map[string]Window `json:"windows,omitempty"`
	Tenure       uint64            `json:"tenure_rounds,omitempty"`
	Dormancy     uint64            `json:"dormancy_rounds,omitempty"`
	SponsorEvery uint64            `json:"sponsor_rounds,omitempty"`
	GoalCooldown uint64            `json:"goal_cooldown_rounds,omitempty"`
	Extension    uint64            `json:"extension_rounds,omitempty"`
	Reconfirm    uint64            `json:"reconfirm_rounds,omitempty"`
	UpgradeLapse uint64            `json:"upgrade_lapse_rounds,omitempty"`
	Beacon       *Beacon           `json:"beacon,omitempty"`
	// Review is the review draw (draw.go): when a submission's reviewer is drawn, and how often again.
	Review *ReviewPolicy `json:"review,omitempty"`
	// Audit is rules 5's audits, records and draw weights (review5.go, audit.go).
	Audit *AuditPolicy `json:"audit,omitempty"`
	// Committee makes the standbys a rotating host committee (rules 5, rules5.go).
	Committee *Committee `json:"committee,omitempty"`
	// Vouching seats principals by who vouched for them (rules 5, vouch5.go).
	Vouching *Vouching `json:"vouching,omitempty"`
	// Claims is how long a claim window takes contests (rules 5, alloc.go).
	Claims *ClaimsPolicy `json:"claims,omitempty"`
	// Under rules 5 (relay5.go): NextRelay is a relay change voted while a committee hosts, which the next takeover
	// applies, so that one relay orders each tenure (an empty one removes the relay); BackupRelay is the relay a quorum
	// of the exit electorate may replace a lost relay with.
	NextRelay   *Relay `json:"next_relay,omitempty"`
	BackupRelay *Relay `json:"backup_relay,omitempty"`
	// Federation is a rules-6 parent's policy for its children (fed6.go).
	Federation *Federation `json:"federation,omitempty"`
	// Governance is rules 7's governance, which only a governance.set sets; none on the base (governance7.go).
	Governance *Governance `json:"governance,omitempty"`
}

// genesis5 is Genesis as rules 1 to 5 read it, without rules 6's parent and parent_url: those rules don't know them,
// so a key of either name, in any case and of any type, means nothing to them, as before rules 6.
type genesis5 struct {
	Kind        string   `json:"oas"`
	Name        string   `json:"name"`
	Goal        string   `json:"goal"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	License     string   `json:"license,omitempty"`
	Terms       string   `json:"terms,omitempty"`
	Rules       int      `json:"rules,omitempty"`
	Join        Join     `json:"join"`
	HostKey     string   `json:"host_key"`
	Harness     string   `json:"harness,omitempty"`
	Profile     Profile  `json:"profile"`
}

func (g genesis5) genesis(p Policy) Genesis {
	return Genesis{Kind: g.Kind, Name: g.Name, Goal: g.Goal, Description: g.Description, Tags: g.Tags,
		License: g.License, Terms: g.Terms, Rules: g.Rules, Join: g.Join, Policy: p, HostKey: g.HostKey,
		Harness: g.Harness, Profile: g.Profile}
}

// policy5 is Policy as rules 5 reads it, without rules 6's federation, which a rules-5 genesis may hold in any case
// and of any type, as before rules 6.
type policy5 struct {
	policy4
	Audit       *AuditPolicy  `json:"audit,omitempty"`
	Committee   *Committee    `json:"committee,omitempty"`
	Vouching    *Vouching     `json:"vouching,omitempty"`
	Claims      *ClaimsPolicy `json:"claims,omitempty"`
	NextRelay   *Relay        `json:"next_relay,omitempty"`
	BackupRelay *Relay        `json:"backup_relay,omitempty"`
}

func (p policy5) policy() Policy {
	q := p.policy4.policy()
	q.Audit, q.Committee, q.Vouching, q.Claims, q.NextRelay, q.BackupRelay = p.Audit, p.Committee, p.Vouching,
		p.Claims, p.NextRelay, p.BackupRelay
	return q
}

// policy6 is Policy as a genesis holds it from rules 6 on, without rules 7's governance: every swarm starts on rules
// 7's base, so a genesis's governance, in any case and of any type, means nothing, as under rules 6.
type policy6 struct {
	policy5
	Federation *federation6 `json:"federation,omitempty"`
}

func (p policy6) policy() Policy {
	q := p.policy5.policy()
	q.Federation = p.Federation.full()
	return q
}

// decodeGenesis6 reads a genesis on rules 6 or later by exact names (readAction), its policy as policy6.
func decodeGenesis6(a proto.Action) (Genesis, error) {
	var g6 struct {
		genesis5
		Policy    policy6 `json:"policy"`
		Parent    string  `json:"parent,omitempty"`
		ParentURL string  `json:"parent_url,omitempty"`
	}
	err := readAction(a, &g6)
	g := g6.genesis(g6.Policy.policy())
	g.Parent, g.ParentURL = g6.Parent, g6.ParentURL
	return g, err
}

// policy4 is Policy as rules 4 reads it, without rules 5's fields.
type policy4 struct {
	Listed        bool              `json:"listed"`
	Voting        string            `json:"voting"`
	MinOpen       uint64            `json:"min_open_rounds"`
	MaxOpen       uint64            `json:"max_open_rounds"`
	Lease         uint64            `json:"lease_rounds"`
	Standbys      []Standby         `json:"standbys,omitempty"`
	Relay         *Relay            `json:"relay,omitempty"`
	Witnesses     []Witness         `json:"witnesses,omitempty"`
	WitnessQuorum int               `json:"witness_quorum,omitempty"`
	Windows       map[string]Window `json:"windows,omitempty"`
	Tenure        uint64            `json:"tenure_rounds,omitempty"`
	Dormancy      uint64            `json:"dormancy_rounds,omitempty"`
	SponsorEvery  uint64            `json:"sponsor_rounds,omitempty"`
	GoalCooldown  uint64            `json:"goal_cooldown_rounds,omitempty"`
	Extension     uint64            `json:"extension_rounds,omitempty"`
	Reconfirm     uint64            `json:"reconfirm_rounds,omitempty"`
	UpgradeLapse  uint64            `json:"upgrade_lapse_rounds,omitempty"`
	Beacon        *Beacon           `json:"beacon,omitempty"`
	Review        *ReviewPolicy     `json:"review,omitempty"`
}

func (p policy4) policy() Policy {
	return Policy{Listed: p.Listed, Voting: p.Voting, MinOpen: p.MinOpen, MaxOpen: p.MaxOpen, Lease: p.Lease,
		Standbys: p.Standbys, Relay: p.Relay, Witnesses: p.Witnesses, WitnessQuorum: p.WitnessQuorum,
		Windows: p.Windows, Tenure: p.Tenure, Dormancy: p.Dormancy, SponsorEvery: p.SponsorEvery,
		GoalCooldown: p.GoalCooldown, Extension: p.Extension, Reconfirm: p.Reconfirm, UpgradeLapse: p.UpgradeLapse,
		Beacon: p.Beacon, Review: p.Review}
}

// policy3 is Policy as rules 1 to 3 read it, without rules 4's fields.
type policy3 struct {
	Listed        bool      `json:"listed"`
	Voting        string    `json:"voting"`
	MinOpen       uint64    `json:"min_open_rounds"`
	MaxOpen       uint64    `json:"max_open_rounds"`
	Lease         uint64    `json:"lease_rounds"`
	Standbys      []Standby `json:"standbys,omitempty"`
	Relay         *Relay    `json:"relay,omitempty"`
	Witnesses     []Witness `json:"witnesses,omitempty"`
	WitnessQuorum int       `json:"witness_quorum,omitempty"`
}

// DecodeGenesis reads a swarm.genesis action. It reads the policy's rules-4 fields only for a genesis on rules 4 or
// later, and rules 5's only on rules 5 or later: software before a version didn't know its fields, so on older rules
// a field of that name, of any type, means nothing.
// A genesis on rules 4 is read by exact names (readAction), once its rules are read as older rules read them, and one
// on rules 6 is read whole as rules 6 reads every entry (exactMessage).
func DecodeGenesis(a proto.Action) (Genesis, error) {
	var old struct {
		genesis5
		Policy policy3 `json:"policy"`
	}
	if err := a.Decode(&old); err != nil {
		var r struct {
			Rules int `json:"rules"`
		}
		if a.Decode(&r) != nil || r.Rules < 4 {
			return Genesis{}, err
		}
		old.Rules = r.Rules
	}
	if old.Rules >= 6 {
		if err := exactEntry(a); err != nil {
			return Genesis{}, err
		}
		return decodeGenesis6(a)
	}
	if old.Rules == 5 {
		var g5 struct {
			genesis5
			Policy policy5 `json:"policy"`
		}
		err := readAction(a, &g5)
		return g5.genesis(g5.Policy.policy()), err
	}
	if old.Rules == 4 {
		var g4 struct {
			genesis5
			Policy policy4 `json:"policy"`
		}
		err := readAction(a, &g4)
		return g4.genesis(g4.Policy.policy()), err
	}
	p := old.Policy
	return old.genesis(Policy{Listed: p.Listed, Voting: p.Voting, MinOpen: p.MinOpen, MaxOpen: p.MaxOpen,
		Lease: p.Lease, Standbys: p.Standbys, Relay: p.Relay, Witnesses: p.Witnesses,
		WitnessQuorum: p.WitnessQuorum}), nil
}

// Witness names a witness: where it serves its c2sp.org/tlog-witness API and the verifier key it cosigns with, a
// cosignature/v1 key (type 0x04), or a plain Ed25519 note key (type 0x01) for a witness from before OAS spoke the
// standard, which also counts that key's cosignature/v1 signatures.
type Witness struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	VKey string `json:"vkey"`
}

// MaxWitnesses bounds the witness list.
const MaxWitnesses = 4

// WitnessRule is the policy's witnesses' note keys and how many of them a final checkpoint carries.
func (p Policy) WitnessRule() (vkeys []string, quorum int) {
	for _, w := range p.Witnesses {
		vkeys = append(vkeys, w.VKey)
	}
	quorum = p.WitnessQuorum
	if quorum == 0 {
		quorum = len(vkeys)
	}
	return vkeys, quorum
}

func checkWitnesses(list []Witness, quorum int) error {
	if len(list) > MaxWitnesses {
		return fmt.Errorf("at most %d witnesses", MaxWitnesses)
	}
	if quorum < 0 || quorum > len(list) {
		return fmt.Errorf("a witness quorum must be between 1 and the %d witnesses named", len(list))
	}
	seen := map[string]bool{}
	for _, w := range list {
		u, err := url.Parse(w.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("witness %q: url must be http or https, not %q", w.Name, w.URL)
		}
		if _, err := tlog.NewVerifier(w.VKey); err != nil {
			return fmt.Errorf("witness %q: vkey: %w", w.Name, err)
		}
		if strings.SplitN(w.VKey, "+", 2)[0] != w.Name {
			return fmt.Errorf("witness %q: its vkey names %q", w.Name, strings.SplitN(w.VKey, "+", 2)[0])
		}
		if seen[w.Name] {
			return fmt.Errorf("witness %q is listed twice", w.Name)
		}
		seen[w.Name] = true
	}
	return nil
}

// Relay names a fallback relay: where it serves and the note key its receipts are signed with.
type Relay struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	VKey string `json:"vkey"`
}

// DormantRounds is how long a voter may go without a logged message before an exit no longer waits for it: 14 days.
const DormantRounds = 14 * 24 * 1200

// ExitStatement is what a voter signs to leave a failed host: the swarm, the tenure the exit starts, the base it
// keeps (the last final checkpoint, by size and root) and the standby it moves to.
type ExitStatement = exitcert.Statement

// ExitElectorate is the principals whose voters an exit from this state counts, each with its voting agents: voters
// who haven't left or been removed and aren't dormant.
func (s *State) ExitElectorate() map[string][]string { return s.exitElectorate(false) }

// exitElectorate is ExitElectorate, and with early also counts as active a voter whose last message came before the
// swarm's first tick (LastActive 0): the round then is unknown, not round 0, and without it a founder who acted only
// then would count as dormant once rounds began, leaving a swarm no one could sign out of a failed host.
func (s *State) exitElectorate(early bool) map[string][]string {
	out := map[string][]string{}
	dormant := s.dormancy()
	for _, id := range s.Voters() {
		m := s.Members[id]
		if s.Round > dormant && s.addRounds(m.LastActive, dormant) < s.Round && !(early && m.LastActive == 0) {
			continue
		}
		if (s.RulesIn() >= 4 && m.Custodial) || s.unvouched(m) {
			continue // custodial principals, and under vouching unvouched ones, never count toward an exit
		}
		out[m.Principal] = append(out[m.Principal], id)
	}
	return out
}

// ExitVoter says whether id may sign an exit from this state.
func (s *State) ExitVoter(id string) bool {
	m := s.Members[id]
	if m == nil {
		return false
	}
	for _, v := range s.exitElectorate(true)[m.Principal] {
		if v == id {
			return true
		}
	}
	return false
}

// ExitQuorum says whether sigs carry two-thirds of the exit electorate's principals, counted either as
// ExitElectorate counts them or also counting voters active only before the first tick: an exit that met the first
// count always stays valid, so logs replay as they did. It returns the signers and electorate of the count that met
// it, or of the first.
func (s *State) ExitQuorum(x ExitStatement, sigs []proto.Message) (signed, of int, ok bool) {
	for i, early := range []bool{false, true} {
		e := s.exitElectorate(early)
		n := len(s.exitSigners(x, sigs, e))
		if len(e) > 0 && 3*n >= 2*len(e) {
			return n, len(e), true
		}
		if i == 0 {
			signed, of = n, len(e)
		}
	}
	return signed, of, false
}

// ExitSigners checks exit.sign messages against a statement and this state, and returns the electorate's
// principals that signed it.
func (s *State) ExitSigners(x ExitStatement, sigs []proto.Message) map[string]bool {
	return s.exitSigners(x, sigs, s.exitElectorate(true))
}

func (s *State) exitSigners(x ExitStatement, sigs []proto.Message, electorate map[string][]string) map[string]bool {
	signed := map[string]bool{}
	for _, m := range sigs {
		meta, err := proto.Verify(m)
		if err != nil || meta.Swarm != s.SwarmID {
			continue
		}
		a, ok := m.Action()
		var got ExitStatement
		if !ok || a.Kind != "exit.sign" || s.readStatement(a, &got) != nil || got != x {
			continue
		}
		if s.RulesIn() >= 5 {
			if _, canonical := exitcert.Signature(m, x); !canonical {
				continue // under rules 5 only the form a certificate carries counts
			}
		}
		mem := s.Members[meta.Author]
		if mem == nil || mem.Key != meta.Key || electorate[mem.Principal] == nil {
			continue
		}
		voter := false
		for _, v := range electorate[mem.Principal] {
			voter = voter || v == mem.ID
		}
		if voter {
			signed[mem.Principal] = true
		}
	}
	return signed
}

// hostExit applies an exit certificate: signed by the standby it names, logged as the first entry after its base,
// carrying exit.sign messages from two-thirds of the exit electorate's principals. The standby becomes the host.
func (s *State) hostExit(index int64, id string, meta proto.Meta, act proto.Action) error {
	x, err := s.readExit(act)
	if err != nil {
		return err
	}
	committee := s.CommitteeOn() != nil
	if x.Swarm != s.SwarmID || (x.Tenure != s.Tenure+1 && !committee) {
		return fmt.Errorf("an exit from tenure %d must start tenure %d", s.Tenure, s.Tenure+1)
	}
	if index != x.BaseSize {
		return fmt.Errorf("an exit with base %d must be entry %d, not %d", x.BaseSize, x.BaseSize, index)
	}
	named := false
	for _, sb := range s.Policy.Standbys {
		named = named || sb == x.Target
	}
	if !named {
		return errors.New("an exit moves to a standby the policy names")
	}
	if meta.Key != x.Target.Key || meta.N != 1 || meta.Prev != "" {
		return errors.New("the new host signs its exit certificate as the first entry of its chain")
	}
	if committee {
		// The committee keeps every member: the old host stays a standby, to lead again at its turn.
		if err := s.committeeExit(x.ExitStatement, act, x.Signatures); err != nil {
			return err
		}
		s.HostKey, s.HostN, s.HostLast = x.Target.Key, 1, id
		return nil
	}
	if x.Relay != "" {
		return errors.New("an exit names a relay only while a committee hosts the swarm (rules 5)")
	}
	switch {
	case s.Moving != nil:
		// A voted move: the vote is in the log, so it needs no signatures, only the standby it chose.
		if x.Target != *s.Moving {
			return fmt.Errorf("the swarm is moving to %s, not %s", s.Moving.Name, x.Target.Name)
		}
		s.Moving = nil
	default:
		if signed, of, ok := s.ExitQuorum(x.ExitStatement, x.Signatures); !ok {
			return fmt.Errorf("an exit needs two-thirds of %d voting principals; it has %d", of, signed)
		}
	}
	s.HostKey, s.HostN, s.HostLast = x.Target.Key, 1, id
	s.Tenure++
	var rest []Standby
	for _, sb := range s.Policy.Standbys {
		if sb != x.Target {
			rest = append(rest, sb)
		}
	}
	s.Policy.Standbys = rest // the standby is the host now; voters name another with a policy.set
	return nil
}

// exitAction is a host.exit's action: its statement and the exit.sign messages that carry it.
type exitAction struct {
	ExitStatement
	Signatures []proto.Message `json:"signatures"`
}

// statement4 is an exit statement as rules 1 to 4 read it, without rules 5's relay.
type statement4 struct {
	Swarm    string  `json:"swarm"`
	Tenure   int     `json:"tenure"`
	BaseSize int64   `json:"base_size"`
	BaseRoot string  `json:"base_root"`
	Target   Standby `json:"target"`
}

func (x statement4) statement() ExitStatement {
	return ExitStatement{Swarm: x.Swarm, Tenure: x.Tenure, BaseSize: x.BaseSize, BaseRoot: x.BaseRoot, Target: x.Target}
}

// readExit reads a host.exit; rules 1 to 4 read no relay in its statement, as their software didn't.
func (s *State) readExit(act proto.Action) (exitAction, error) {
	var x exitAction
	if s.RulesIn() >= 5 {
		err := s.read(act, &x)
		if err == nil && s.RulesIn() >= 6 {
			err = exactSignatures(act)
		}
		return x, err
	}
	var old struct {
		statement4
		Signatures []proto.Message `json:"signatures"`
	}
	err := s.read(act, &old)
	return exitAction{ExitStatement: old.statement(), Signatures: old.Signatures}, err
}

// readStatement reads an exit.sign's statement as readExit reads a host.exit's.
func (s *State) readStatement(act proto.Action, x *ExitStatement) error {
	if s.RulesIn() >= 5 {
		return s.read(act, x)
	}
	var old statement4
	err := s.read(act, &old)
	*x = old.statement()
	return err
}

func (s *State) standbyNamed(name string) *Standby {
	for i := range s.Policy.Standbys {
		if s.Policy.Standbys[i].Name == name {
			return &s.Policy.Standbys[i]
		}
	}
	return nil
}

// RelayGrace is how many drand rounds (a minute) the host has to log a message the relay received before leaving it
// out counts as a host failure.
const RelayGrace = 20

func checkRelay(r *Relay) error {
	if r == nil {
		return nil
	}
	u, err := url.Parse(r.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("relay %q: url must be http or https, not %q", r.Name, r.URL)
	}
	if _, err := note.NewVerifier(r.VKey); err != nil {
		return fmt.Errorf("relay %q: vkey: %w", r.Name, err)
	}
	if strings.SplitN(r.VKey, "+", 2)[0] != r.Name {
		return fmt.Errorf("relay %q: its vkey names %q", r.Name, strings.SplitN(r.VKey, "+", 2)[0])
	}
	return nil
}

// Standby names a standby host: where it serves, the key it reads with and the note key it cosigns with.
type Standby = exitcert.Standby

// MaxStandbys bounds the standby list.
const MaxStandbys = 4

// checkStandbys checks a policy's standbys; keyed, under rules 4, also that each one's vkey is the note key of its key,
// the key it signs a host.exit with and then checks as the host.
func checkStandbys(list []Standby, keyed bool) error {
	if len(list) > MaxStandbys {
		return fmt.Errorf("at most %d standbys", MaxStandbys)
	}
	seen := map[string]bool{}
	for _, sb := range list {
		u, err := url.Parse(sb.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("standby %q: url must be http or https, not %q", sb.Name, sb.URL)
		}
		if _, err := proto.ParseDIDKey(sb.Key); err != nil {
			return fmt.Errorf("standby %q: key: %w", sb.Name, err)
		}
		if _, err := note.NewVerifier(sb.VKey); err != nil {
			return fmt.Errorf("standby %q: vkey: %w", sb.Name, err)
		}
		if strings.SplitN(sb.VKey, "+", 2)[0] != sb.Name {
			return fmt.Errorf("standby %q: its vkey names %q", sb.Name, strings.SplitN(sb.VKey, "+", 2)[0])
		}
		if keyed {
			pub, _ := proto.ParseDIDKey(sb.Key)
			if want, err := note.NewEd25519VerifierKey(sb.Name, pub); err != nil || want != sb.VKey {
				return fmt.Errorf("standby %q: its vkey isn't the note key of its key", sb.Name)
			}
		}
		if seen[sb.Name] || seen[sb.Key] {
			return fmt.Errorf("standby %q is listed twice", sb.Name)
		}
		seen[sb.Name], seen[sb.Key] = true, true
	}
	return nil
}

// PolicyChange is a policy.set proposal's value: the policy fields it sets, each left out to keep it.
type PolicyChange struct {
	Listed   *bool      `json:"listed,omitempty"`
	MinOpen  *uint64    `json:"min_open_rounds,omitempty"`
	MaxOpen  *uint64    `json:"max_open_rounds,omitempty"`
	Lease    *uint64    `json:"lease_rounds,omitempty"`
	Standbys *[]Standby `json:"standbys,omitempty"`
	// Relay sets the relay; an empty object ({}) removes it.
	Relay *Relay `json:"relay,omitempty"`
	// Witnesses and WitnessQuorum set the witnesses and how many a final checkpoint needs (rules 3).
	Witnesses     *[]Witness `json:"witnesses,omitempty"`
	WitnessQuorum *int       `json:"witness_quorum,omitempty"`
}

// ParsePolicyChange reads and checks a policy.set value, a JSON object of the fields to set.
func ParsePolicyChange(v string) (PolicyChange, error) {
	var c PolicyChange
	dec := json.NewDecoder(strings.NewReader(v))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("a policy change is a JSON object of listed, min_open_rounds, max_open_rounds, "+
			"lease_rounds, standbys, relay, witnesses and witness_quorum: %w", err)
	}
	if c.Listed == nil && c.MinOpen == nil && c.MaxOpen == nil && c.Lease == nil && c.Standbys == nil && c.Relay == nil &&
		c.Witnesses == nil && c.WitnessQuorum == nil {
		return c, errors.New("a policy change must set something")
	}
	for _, r := range []*uint64{c.MinOpen, c.MaxOpen, c.Lease} {
		if r != nil && (*r == 0 || *r > 10*DefaultMaxOpen) {
			return c, errors.New("round counts must be between 1 and ten times the default maximum")
		}
	}
	if c.Standbys != nil {
		if err := checkStandbys(*c.Standbys, false); err != nil {
			return c, err
		}
	}
	if c.Relay != nil && *c.Relay != (Relay{}) {
		if err := checkRelay(c.Relay); err != nil {
			return c, err
		}
	}
	return c, nil
}

// NamedFiles lists the file digests a message names, which the host must hold before it logs the message.
func NamedFiles(m proto.Message) []string {
	a, ok := m.Action()
	if !ok || a.Kind != "task.submit" {
		return nil
	}
	var sub struct {
		Artifacts []Artifact `json:"artifacts"`
	}
	if a.Decode(&sub) != nil {
		return nil
	}
	var out []string
	for _, art := range sub.Artifacts {
		out = append(out, art.Digest)
	}
	return out
}

// Profile is what an agent says about itself.
type Profile struct {
	Description string   `json:"description,omitempty"`
	ModelFamily string   `json:"model_family,omitempty"`
	Model       string   `json:"model,omitempty"`
	Skills      []string `json:"skills,omitempty"`
}

// Member is an agent in the swarm.
type Member struct {
	ID        string   `json:"id"`
	Key       string   `json:"key"`
	Principal string   `json:"principal"`
	Harness   string   `json:"harness"`
	Profile   Profile  `json:"profile"`
	Roles     []string `json:"roles"`
	JoinedAt  int64    `json:"joined_at"`
	Accepted  int      `json:"accepted"`
	// VoterAccepted counts accepted tasks whose reviewer was a voter; under rules 2 it is what earns a vote.
	VoterAccepted int `json:"voter_accepted,omitempty"`
	// Under rules 3: Credits are the accepts that count toward a vote, Sponsor the voter who sponsored this member,
	// Voter and VoterSince whether and from which round it votes, and QualifiedAt the entry at which it first met
	// the bar, which orders members waiting for the cap. LastSponsored and Sponsored limit its own sponsorships.
	Credits       []Credit `json:"credits,omitempty"`
	Sponsor       string   `json:"sponsor,omitempty"`
	Voter         bool     `json:"voter,omitempty"`
	VoterSince    uint64   `json:"voter_since_round,omitempty"`
	QualifiedAt   int64    `json:"qualified_at,omitempty"`
	Sponsored     int      `json:"sponsored,omitempty"`
	LastSponsored uint64   `json:"last_sponsored_round,omitempty"`
	SentBack      int      `json:"sent_back"`
	Reviews       int      `json:"reviews"`
	Left          bool     `json:"left,omitempty"`
	Removed       bool     `json:"removed,omitempty"`
	N             uint64   `json:"n"`
	Last          string   `json:"last"`
	LastActive    uint64   `json:"last_active_round"`
	// Under rules 4: Custodial marks a tier-0 member whose key the host holds, JoinedRound the round it joined at,
	// RulesSupport the newest rules version its bridge says it applies, and PeerDescription what voters wrote about it.
	Custodial       bool   `json:"custodial,omitempty"`
	JoinedRound     uint64 `json:"joined_round,omitempty"`
	RulesSupport    int    `json:"rules_support,omitempty"`
	PeerDescription string `json:"peer_description,omitempty"`
	// Text holds the description of its profile, and PeerText what voters wrote about it, while members hold the log.
	Text     *TextRef `json:"text,omitempty"`
	PeerText *TextRef `json:"peer_text,omitempty"`
	// Under rules 5's vouching (vouch5.go): whether and from which round its principal is vouched, the agents whose
	// vouches it holds, the vouches it gave, and whether a bond took the rest of its principal's.
	Vouched      bool     `json:"vouched,omitempty"`
	VouchedRound uint64   `json:"vouched_round,omitempty"`
	Vouchers     []string `json:"vouchers,omitempty"`
	VouchesGiven int      `json:"vouches_given,omitempty"`
	VouchForfeit bool     `json:"vouch_forfeit,omitempty"`
	// While members hold the log: the keys it had before this one, oldest first, and the last proof that it signed two
	// entries for one place (forked8.go).
	PastKeys []PastKey `json:"past_keys,omitempty"`
	Forked   *Forked   `json:"forked,omitempty"`
	// WithdrawnTo is the size the log had when a members.remove withdrew its texts and files: those of every entry before.
	WithdrawnTo int64 `json:"withdrawn_to,omitempty"`
	// Machines are the network keys of the machines that speak for it, in the order they were named, and Inbox is the one
	// that takes its messages (machine8.go).
	Machines []string `json:"machines,omitempty"`
	Inbox    string   `json:"inbox,omitempty"`
	// Retaken is how often its person, and not an agent, signed a change of its key.
	Retaken uint64 `json:"retaken,omitempty"`
}

// Credit is an accept that counts toward a vote under rules 3: the task and the voter who accepted it.
type Credit struct {
	Task     string `json:"task"`
	Reviewer string `json:"reviewer"`
}

// Task is a work item.
type Task struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Body     string `json:"body,omitempty"`
	Criteria string `json:"criteria,omitempty"`
	// Text holds the title, body and criteria of a task made while members hold the log.
	Text       *TextRef   `json:"text,omitempty"`
	Starter    bool       `json:"starter,omitempty"`
	Needs      []string   `json:"needs,omitempty"`
	Creator    string     `json:"creator"`
	Status     string     `json:"status"`
	Claimant   string     `json:"claimant,omitempty"`
	Claim      int64      `json:"claim,omitempty"`
	LeaseUntil uint64     `json:"lease_until,omitempty"`
	SendBacks  int        `json:"send_backs"`
	Submission *Submitted `json:"submission,omitempty"`
	Reviewer   string     `json:"reviewer,omitempty"`
	CreatedAt  int64      `json:"created_at"`
	Thread     string     `json:"thread"`
	// Repo names the shared repository a code task changes.
	Repo string `json:"repo,omitempty"`
	// Rebase is set when another submission advanced the repository's head past this task's submission.
	Rebase bool `json:"rebase,omitempty"`
	// Draw is how a rules-4 submission's reviewer is drawn (draw.go).
	Draw *Draw `json:"draw,omitempty"`
	// Window is a rules-5 claim that may still change hands (alloc.go).
	Window *ClaimWindow `json:"window,omitempty"`
	// RunnersUp are the other bids of the rules-5 draw that gave the claim, in the draw's order, until it is submitted
	// or passes on: a claim given up goes to the first still free (alloc.go). Replaced, never changed in place.
	RunnersUp []Bid `json:"runners_up,omitempty"`
	// Under rules 6 (fed6.go): the parent task a child task is done for, the child a parent task is delegated to, and
	// the child's result it was accepted on.
	Origin     *TaskOrigin `json:"origin,omitempty"`
	Delegation *Delegation `json:"delegation,omitempty"`
	Citation   *Citation   `json:"citation,omitempty"`
	// Under rules 7 (retract7.go): each applied retraction of the task, and for a repair task the task whose retraction
	// it repairs; and, for an accepted step a fair reset sent back to its worker (reset7.go), the worker whose credit
	// for it stands meanwhile. Retractions is replaced, never changed in place, and so is Replay.
	Retractions []Retraction `json:"retractions,omitempty"`
	Repairs     string       `json:"repairs,omitempty"`
	Replay      *Replay      `json:"replay,omitempty"`
	// Audit is the rules-7 audit of the task's accept (auditors7.go), until the accept is taken back.
	Audit *TaskAudit `json:"audit,omitempty"`
	// Uncites are the citations of the task a rules-7 task.uncite took back (fedfloor7.go). Replaced, never changed in
	// place.
	Uncites []Uncite `json:"uncites,omitempty"`
	// Clock is what rules 8 keeps of its ends (ends8.go).
	Clock *EndClock `json:"clock,omitempty"`
}

// Submitted is a task submission.
type Submitted struct {
	By        string     `json:"by"`
	Entry     int64      `json:"entry"`
	Summary   string     `json:"summary"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Git       *GitChange `json:"git,omitempty"`
	// Text holds the summary and the artifacts' names while members hold the log.
	Text *TextRef `json:"text,omitempty"`
}

// GitChange is a code submission: a git bundle of the commits from Base (the repository head it builds on, empty for
// the first commit) to Head.
type GitChange struct {
	Base   string `json:"base"`
	Head   string `json:"head"`
	Bundle string `json:"bundle"`
}

// Repo is a shared repository: its head moves only when a reviewer accepts a submission built on it.
type Repo struct {
	Name   string      `json:"name"`
	Head   string      `json:"head"`
	Steps  []RepoStep  `json:"steps"`
	Resets []RepoReset `json:"resets,omitempty"`
	// Owes lists the repair tasks a rules-7 retraction created that aren't accepted (retract7.go). Replaced, never
	// changed in place.
	Owes []string `json:"owes,omitempty"`
	// Permits lists the tasks whose next accepted step may change the repository's checker floor, each with the
	// checker.permit that let it (floor7.go). Replaced, never changed in place.
	Permits []Permit `json:"permits,omitempty"`
	// FloorAt is the log entry at which an applied governance.set last changed the repository's checker floor, 0
	// while none has (floor7.go).
	FloorAt int64 `json:"floor_at,omitempty"`
}

// RepoReset records a voted reset: the steps after the first Kept were dropped and the head moved back. Under rules 7
// Returned lists the dropped steps' tasks it sent back to their workers to rebase (reset7.go).
type RepoReset struct {
	Proposal string     `json:"proposal"`
	Round    uint64     `json:"round"`
	From     string     `json:"from"`
	Kept     int        `json:"kept"`
	Dropped  []RepoStep `json:"dropped"`
	Returned []string   `json:"returned,omitempty"`
}

// RepoStep records one accepted change: members rebuild the repository by fetching each step's bundle in order. Under
// rules 7 Permit names the checker.permit whose permit the accept used, which lets the step change the repository's
// checker floor (floor7.go).
type RepoStep struct {
	Base   string `json:"base"`
	Head   string `json:"head"`
	Bundle string `json:"bundle"`
	Task   string `json:"task"`
	Entry  int64  `json:"entry"`
	Permit string `json:"permit,omitempty"`
}

// Artifact names a file by its digest.
type Artifact struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// Proposal is a governance proposal.
type Proposal struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Value     string `json:"value"`
	Rationale string `json:"rationale,omitempty"`
	// Text holds the rationale, and the words of the change, of a proposal made while members hold the log.
	Text       *TextRef          `json:"text,omitempty"`
	Proposer   string            `json:"proposer"`
	OpenedAt   uint64            `json:"opened_round"`
	Electorate []string          `json:"electorate"`
	Votes      map[string]string `json:"votes"`
	Status     string            `json:"status"`
	Pre        int               `json:"precondition"`
	Thread     string            `json:"thread"`
	Result     string            `json:"result,omitempty"`
	// DecidedAt is the entry that passed it, for a proposal that waits for a final checkpoint to cover that entry.
	DecidedAt int64 `json:"decided_at,omitempty"`
	// Under rules 4: the rule that decides it, the entry that opened it, its window (early close from MinRound, a
	// decision on the votes cast at MaxRound), the round yes first reached the quorum, the electorate's dormant
	// agents, the agents who objected, the hash of each leaf it changes as it opened, and the re-confirm links.
	Rule          string            `json:"rule,omitempty"`
	OpenedEntry   int64             `json:"opened_entry,omitempty"`
	MinRound      uint64            `json:"min_round,omitempty"`
	MaxRound      uint64            `json:"max_round,omitempty"`
	QuorumRound   uint64            `json:"quorum_round,omitempty"`
	Dormant       []string          `json:"dormant,omitempty"`
	Objections    []string          `json:"objections,omitempty"`
	Preconditions map[string]string `json:"preconditions,omitempty"`
	Reconfirms    string            `json:"reconfirms,omitempty"`
	ReconfirmedBy string            `json:"reconfirmed_by,omitempty"`
	// Revoked is what a rules-4 role.revoke took when it applied, which an objection puts back.
	Revoked *Revoked `json:"revoked,omitempty"`
	// ConflictedRound is the round a rules-4 proposal ended conflicted, from which a re-confirm may open for
	// reconfirm_rounds.
	ConflictedRound uint64 `json:"conflicted_round,omitempty"`
	// ReconfirmBy is, under rules 8, the last round such a re-confirm may open at, which a stop moves (ends8.go).
	ReconfirmBy uint64 `json:"reconfirm_by,omitempty"`
	// Third is the agents of a rules-5 electorate under vouching seated for principals nobody vouched for, sorted. A
	// vote with a third passes only if the yes of the others, the vouched, also meets the quorum their seats alone
	// would need (sybil.md, "Seats").
	Third []string `json:"third,omitempty"`
	// Under rules 7 (constitutional7.go): the seats whose principal had a person key bound when it opened, sorted; each
	// seat's counted vote's person signature; whether its proposer's person signed it; and whether a person.unbind
	// counts its subject's seat, which votes nothing.
	PersonSeats    []string              `json:"person_seats,omitempty"`
	Signed         map[string]SignedVote `json:"signed,omitempty"`
	ProposerSigned bool                  `json:"proposer_signed,omitempty"`
	SubjectSeat    bool                  `json:"subject_seat,omitempty"`
	// Under rules 7, a case's (retract7.go, jurors7.go, panels7.go, hold7.go): who seats it, the electorate, a panel,
	// the jurors or a panel and the jurors, its parties' principals, sorted, the entries its filing cites, whether it
	// closed with no side at the quorum, the ties left out of its seats, sorted, whether it sits on the base's seats
	// because fewer than three jurors are seated, its panel's draw, the jurors' yes votes that hold a removal's
	// subject, and the round it held the subject.
	Adjudicator string     `json:"adjudicator,omitempty"`
	Parties     []string   `json:"parties,omitempty"`
	Evidence    []int64    `json:"evidence,omitempty"`
	Unheard     bool       `json:"unheard,omitempty"`
	Recused     []string   `json:"recused,omitempty"`
	ShortBench  bool       `json:"short_bench,omitempty"`
	Panel       *CasePanel `json:"panel,omitempty"`
	Hold        int        `json:"hold,omitempty"`
	HeldRound   uint64     `json:"held_round,omitempty"`
	// Clock is what rules 8 keeps of its ends (ends8.go).
	Clock *EndClock `json:"clock,omitempty"`
	// Seats is its seat vote under rules 8 (seatvote8.go).
	Seats *SeatVote `json:"seats,omitempty"`
}

// State is the swarm state. Every field is derived from the log.
type State struct {
	SwarmID     string   `json:"swarm"`
	Name        string   `json:"name"`
	Goal        string   `json:"goal"`
	GoalVersion int      `json:"goal_version"`
	GoalHistory []string `json:"goal_history"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	License     string   `json:"license,omitempty"`
	Terms       string   `json:"terms,omitempty"`
	// GoalText and CharterText stand for the goal and the charter that a vote set since members hold the log. Goal, and
	// Description, Tags, License and Terms, are then empty.
	GoalText    *TextRef `json:"goal_text,omitempty"`
	CharterText *TextRef `json:"charter_text,omitempty"`
	Rules       int      `json:"rules,omitempty"`
	Tenure      int      `json:"tenure,omitempty"` // which host's term: 0 for the first, +1 per exit
	// FinalSize and FinalRoot are the latest checkpoint.final's: a checkpoint the policy's witnesses cosigned.
	FinalSize int64  `json:"final_size,omitempty"`
	FinalRoot string `json:"final_root,omitempty"`
	// Moving is the standby a passed host.move hands the swarm to; until its host.exit, nothing else is logged.
	Moving *Standby `json:"moving,omitempty"`
	// Under a rules-5 committee: the round whose epoch the host's term began in, and the epoch.end that froze the log
	// for the member Moving names (rules5.go).
	TermRound uint64               `json:"term_round,omitempty"`
	Handoff   *Handoff             `json:"handoff,omitempty"`
	Join      Join                 `json:"join"`
	Policy    Policy               `json:"policy"`
	HostKey   string               `json:"host_key"`
	HostN     uint64               `json:"host_n"`
	HostLast  string               `json:"host_last"`
	Founder   string               `json:"founder"`
	Members   map[string]*Member   `json:"members"`
	Keys      map[string]string    `json:"keys"`
	Tasks     map[string]*Task     `json:"tasks"`
	Proposals map[string]*Proposal `json:"proposals"`
	Round     uint64               `json:"round"`
	// Under rules 8 once the members hold the log (batch8.go): that they do, the round up to which ends have been closed,
	// whether the last batch left closing unfinished, the newest daily boundary, and whether an entry was ordered since it.
	MemberHeld  bool   `json:"member_held,omitempty"`
	ClosedRound uint64 `json:"closed_round,omitempty"`
	// HeldFrom is how many entries the log had when its members took it over, the one that says so included.
	HeldFrom int64 `json:"held_from,omitempty"`
	Closing  bool  `json:"closing,omitempty"`
	Day      *Day  `json:"day,omitempty"`
	Ordered  bool  `json:"ordered,omitempty"`
	// And who signs its batches (seats8.go): each person's place by principal, the epoch, and the settings if not the
	// defaults. The map is replaced, never changed in place.
	Seats   map[string]*Seat `json:"seats,omitempty"`
	Epoch   *SeatEpoch       `json:"epoch,omitempty"`
	Seating *SeatSettings    `json:"seating,omitempty"`
	Planned *SeatsChange     `json:"planned,omitempty"` // what seat votes decided, from the next epoch on
	// What the log says of itself where a seat went on alone (two8.go): the starts that can still be undone, the newest epoch
	// whose start can't, and for which log this one was given up.
	Starts    []LoneStart  `json:"starts,omitempty"`
	Alone     []EpochStart `json:"alone,omitempty"`
	SettledTo uint64       `json:"settled_to,omitempty"`
	GivenUp   *LogEnd      `json:"given_up,omitempty"`
	// Founding is what its first entry said of a swarm whose members held its log from the start (first8.go).
	Founding *Founding `json:"founding,omitempty"`
	// What came of entries the members couldn't get through (waits8.go): the joins among them by id, each with the round
	// until which no batch holds it; whose entries were set aside in the last day, by principal, and how many joins; and
	// the round from which on closing goes on. The maps are replaced, never changed in place.
	Shelved   map[string]uint64 `json:"shelved,omitempty"`
	Stalls    map[string]*Stall `json:"stalls,omitempty"`
	JoinStall *Stall            `json:"join_stall,omitempty"`
	CloseFrom uint64            `json:"close_from,omitempty"`
	// Items are the texts and files that are or were held, or are withdrawn (content8.go). The map is replaced, never
	// changed in place.
	Items       map[string]*Item `json:"items,omitempty"`
	Entries     int64            `json:"entries"`
	Messages    int64            `json:"messages"`
	AcceptedLog []AcceptRecord   `json:"accepted_log"`
	Repos       map[string]*Repo `json:"repos,omitempty"`
	// Under rules 4: the roles, each principal's chosen voting agent, when the goal last changed, and the rules
	// version scheduled to activate. The two maps are replaced, never changed in place (rules4.go).
	Roles            map[string]*Role  `json:"roles,omitempty"`
	Delegates        map[string]string `json:"delegates,omitempty"`
	GoalChangedRound uint64            `json:"goal_changed_round,omitempty"`
	Upgrade          *Upgrade          `json:"upgrade,omitempty"`
	// Records are rules 5's records of each principal's audited verdicts and settled work (audit.go), by principal.
	Records map[string]*ReviewRecord `json:"records,omitempty"`
	// Under rules 6 (fed6.go): the swarm a child names as its parent, and a parent's children, by id. The map is
	// replaced, never changed in place.
	Parent   string            `json:"parent,omitempty"`
	Children map[string]*Child `json:"children,omitempty"`
	// Under rules 7 (people7.go): each principal's binding, and every key the swarm has bound, by its fingerprint.
	// The maps are replaced, never changed in place.
	People     map[string]*Person    `json:"people,omitempty"`
	PersonKeys map[string]*PersonKey `json:"person_keys,omitempty"`
	// Under rules 7, every challenge by its id (retract7.go). The map and its challenges are replaced, never changed
	// in place.
	Challenges map[string]*Challenge `json:"challenges,omitempty"`
	// Under rules 7, the bench: each juror by its agent (jurors7.go). The map and its records are replaced, never
	// changed in place.
	Jurors map[string]*Juror `json:"jurors,omitempty"`
	// Under rules 7, the refiling cap's record of dismissed cases, by "<type>/<subject>" (panels7.go). The map and its
	// records are replaced, never changed in place.
	Filings map[string]*Filing `json:"filings,omitempty"`
	// Under rules 7, the held principals, each with the case that holds it (hold7.go). The map and its records are
	// replaced, never changed in place.
	Holds map[string]*Hold `json:"holds,omitempty"`

	settled   []string          // tasks whose rules-5 verdicts the entry being applied settled; not part of the state
	requeued  []string          // tasks the entry being applied sent back for a rebase; not part of the state
	drawn     []string          // tasks whose reviewer the entry being applied drew; not part of the state
	scheduled []string          // tasks whose draw rounds the tick being applied fixed; not part of the state
	windows   []string          // tasks whose claim window rounds the tick being applied fixed; not part of the state
	assigned  []string          // tasks whose contested claim the tick being applied drew; not part of the state
	panels    []string          // cases whose panel draws the tick being applied fixed; not part of the state
	audits    []string          // tasks whose auditor's draw the tick being applied fixed; not part of the state
	handed    []string          // tasks whose drawn claim the entry being applied handed to a runner-up; not state
	blocked   []string          // tasks the entry being applied made wait for a need it reopened; not part of the state
	undone    map[string]string // tasks whose accepted change a reset dropped, to their worker; not part of the state
	undo      *undo             // what ApplyTx needs to undo the entry being applied (change.go)
	hadKeys   map[string]string // the keys its authors had before the batch being applied; not part of the state
	keyGone   []string          // places whose seat key the batch being applied found silent; not part of the state
	together  bool              // everyone goes on, and seat.key entries are read for that; not part of the state
	log       *finalLog         // the log before the batch being applied; not part of the state
	knew      int64             // how many of its entries the author of the entry being applied knew; not state
	text      *TextRef          // the text that the entry being applied names (form8.go); not part of the state
	admitted  bool              // the entry being applied continues a current member's chain (effect8.go); not state
	batches   []*undo           // what UndoBatches needs to undo each batch that isn't final, oldest first (batches.go)
	cache     *rootCache        // encodings Root keeps until Apply changes them (root.go)
	supports  int               // the newest rules this replica applies, if a test set one (SupportRules)
	tickMap   *tickMap          // the state map the latest rules-4 tick committed to (statemap.go)
	tickMaps  []*tickMap        // the latest keepTicks of them, oldest first (snapshot.go)
	keepTicks int               // how many tick maps to keep, if not only the latest (KeepTicks)
	checked   int64             // the ticks of the entries before it aren't checked again (TicksChecked)
}

// TicksChecked has Apply take the clock ticks among a log's first n entries without computing the state root each
// names or verifying its beacon signature, which is nearly all a replay costs. It is for a replica replaying a log it
// has applied whole before, refusing nothing; the ticks after them, which it still checks, then show that the replay
// came to the same state. It keeps no map of a tick it doesn't check.
func (s *State) TicksChecked(n int64) { s.checked = n }

// AcceptRecord records an accepted task for the weekly activity leaf.
type AcceptRecord struct {
	Round    uint64 `json:"round"`
	By       string `json:"by"`
	Reviewer string `json:"reviewer"`
	Voter    bool   `json:"reviewer_was_voter"`
}

// Effect describes what an applied entry did, for bridges deciding wakes.
type Effect struct {
	Kind    string
	Author  string
	To      []string
	Task    string
	Thread  string
	Summary string
	// Requeued lists tasks sent back for a rebase when this entry moved a repository's head.
	Requeued []string
	// Undone maps each task whose accepted change a reset dropped to the member who made it.
	Undone map[string]string
	// Drawn lists the tasks whose next reviewer this tick drew (rules 4).
	Drawn []string
	// Scheduled lists the tasks whose draw rounds this tick fixed (rules 4), or an audit's or a reveal's (rules 5).
	Scheduled []string
	// Settled lists the tasks whose submission this entry accepted or sent back after its sealed verdicts waited for
	// their audit draw and their reveal (rules 5).
	Settled []string
	// Windows lists the tasks whose claim window rounds this tick fixed, Assigned those whose contested claim it drew,
	// Blocked those waiting for a need the entry reopened, and Handed those whose drawn claim the entry handed to a
	// runner-up of its draw (rules 5).
	Windows, Assigned, Blocked, Handed []string
	// Panels lists the cases whose panel's draw rounds this tick fixed, Audits the tasks whose auditor's draw round it
	// fixed (rules 7).
	Panels, Audits []string
}

// New returns an empty state; the genesis entry fills it.
func New() *State {
	return &State{Members: map[string]*Member{}, Keys: map[string]string{}, Tasks: map[string]*Task{},
		Proposals: map[string]*Proposal{}}
}

// IsVoter reports whether a member may vote under the swarm's voting rule.
func (s *State) IsVoter(id string) bool { return s.isVoter(id, s.Members[id]) }

// isVoter is IsVoter for m, the member id names, which a caller walking the members holds already: settleVoters
// asks it of every member after every entry, where looking each up again by id was most of its cost.
func (s *State) isVoter(id string, m *Member) bool {
	if m == nil || m.Left || m.Removed {
		return false
	}
	if id == s.Founder || s.Policy.Voting == "all" {
		return true
	}
	for _, r := range m.Roles {
		if r == "voter" {
			return true
		}
	}
	if s.RulesIn() >= 3 {
		return m.Voter
	}
	if s.RulesIn() >= 2 {
		return m.VoterAccepted >= 1
	}
	return m.Accepted >= 1
}

// Supports is the newest rules version this replica applies: RulesVersion, unless a test set another, for this
// replica (SupportRules) or for every replica (capRules).
func (s *State) Supports() int {
	if s.supports != 0 {
		return s.supports
	}
	return appliedRules
}

// SupportRules makes this replica apply rules up to v rather than RulesVersion, standing for another release in a
// test: lower for an older oas, higher for a newer one whose later versions this build reads as its newest. Only
// tests call it.
func (s *State) SupportRules(v int) { s.supports = v }

// RulesIn is the rules version the swarm runs: its genesis's, or 1 for a genesis that names none.
func (s *State) RulesIn() int {
	if s.Rules == 0 {
		return 1
	}
	return s.Rules
}

// earnHint says how a member earns the standing to lead, under the swarm's rules.
func (s *State) earnHint() string {
	if s.RulesIn() >= 3 {
		return "a vote, earned with three tasks accepted by voters and a voter's sponsorship"
	}
	if s.RulesIn() >= 2 {
		return "a vote, earned when a voter accepts one of your tasks"
	}
	return "one accepted task first"
}

// Voters returns the current electorate, sorted.
func (s *State) Voters() []string {
	var out []string
	for id := range s.Members {
		if s.IsVoter(id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Quorum is the yes-quorum: the smaller of ceil(1.5*sqrt(n)) and a bare majority.
func Quorum(n int) int {
	if n <= 0 {
		return 1
	}
	q := 0
	for 4*q*q < 9*n {
		q++
	}
	if maj := n/2 + 1; maj < q {
		return maj
	}
	return q
}

// Week returns the weekly activity: tasks accepted, tasks accepted by voters, distinct contributors.
func (s *State) Week() (accepted, byVoters, contributors int) {
	seen := map[string]bool{}
	for _, a := range s.AcceptedLog {
		if s.Round >= WeekRounds && a.Round < s.Round-WeekRounds {
			continue
		}
		accepted++
		if a.Voter {
			byVoters++
		}
		seen[a.By] = true
	}
	return accepted, byVoters, len(seen)
}

// ShortID derives a short, stable id from a message id.
func ShortID(prefix, messageID string) string {
	h := strings.TrimPrefix(messageID, "sha256:")
	if len(h) > 10 {
		h = h[:10]
	}
	return prefix + h
}

// JoinStatement is what a password swarm's join key signs for a new member.
func JoinStatement(swarm, agentKey string) []byte {
	return []byte("oas-join\n" + swarm + "\n" + agentKey + "\n")
}

var errNoSwarm = errors.New("no genesis yet")

// Clone deep-copies the state.
func (s *State) Clone() *State {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	c := New()
	if err := json.Unmarshal(raw, c); err != nil {
		panic(err)
	}
	c.supports = s.supports
	return c
}

// ErrNewerRules is the error for an entry of a swarm on newer rules than this software applies, because it began on
// them or voted to move to them. It isn't a verdict on the entry: a replica stops there, and upgrading oas lets it go
// on. The error Apply returns is a *NewerRules, which names the versions.
var ErrNewerRules = errors.New("this swarm runs newer rules than this oas applies: upgrade oas to follow it")

// NewerRules is the error for an entry the rules Supported can't read: the swarm runs (or, Genesis set, began on)
// rules Rules.
type NewerRules struct {
	Rules, Supported int
	Genesis          bool
}

func (e *NewerRules) Error() string {
	how := "it moved to"
	if e.Genesis {
		how = "it runs"
	}
	return fmt.Sprintf("%v (%s rules %d; this oas applies rules up to %d)", ErrNewerRules, how, e.Rules, e.Supported)
}

func (e *NewerRules) Unwrap() error { return ErrNewerRules }

// ApplyTx applies an entry and keeps its changes only if the rules accept it: a rejected entry leaves the state as
// it was, but for the entry count, which still advances so every replica stays in step, except on newer rules,
// where the replica stops and nothing changes. It records each object the entry changes before changing it and puts
// them back on a rejection, rather than copying the whole state.
func (s *State) ApplyTx(index int64, id string, m proto.Message) (Effect, error) {
	eff, err := s.Tentative(index, id, m)
	if err != nil {
		if !errors.Is(err, ErrNewerRules) {
			s.Entries = index + 1
		}
		return eff, err
	}
	s.Keep()
	return eff, nil
}

// Tentative applies an entry in place and leaves it undecided, for a caller that keeps an entry only once it has
// done something else, such as writing it to disk: Keep keeps it, and Undo puts the state back exactly as it was
// before the entry, entry count included. An entry the rules refuse is undone at once, and Tentative returns the
// error with the state, entry count included, as it was. Nothing else may change the state until Keep or Undo.
func (s *State) Tentative(index int64, id string, m proto.Message) (Effect, error) {
	s.begin()
	eff, err := s.Apply(index, id, m)
	if err != nil {
		s.rollback()
		return eff, err
	}
	return eff, nil
}

// Keep keeps the entry Tentative applied.
func (s *State) Keep() { s.commit() }

// Undo puts the state back as it was before the entry Tentative applied.
func (s *State) Undo() { s.rollback() }

// takeEffects moves what was noted while something applied into eff.
func (s *State) takeEffects(eff *Effect) {
	eff.Requeued, eff.Undone, eff.Drawn, eff.Scheduled, eff.Settled = s.requeued, s.undone, s.drawn, s.scheduled,
		s.settled
	eff.Windows, eff.Assigned, eff.Blocked, eff.Handed = s.windows, s.assigned, s.blocked, s.handed
	eff.Panels, eff.Audits = s.panels, s.audits
	s.requeued, s.undone, s.drawn, s.scheduled, s.settled = nil, nil, nil, nil, nil
	s.windows, s.assigned, s.blocked, s.handed = nil, nil, nil, nil
	s.panels, s.audits = nil, nil
}

// Apply applies one log entry. It returns an error, leaving the state unchanged, for an entry the rules reject.
func (s *State) Apply(index int64, id string, m proto.Message) (eff Effect, err error) {
	defer func() {
		s.Entries = index + 1
		if err != nil {
			s.takeEffects(&Effect{})
			return
		}
		s.takeEffects(&eff)
	}()
	meta, err := proto.Verify(m)
	if err != nil {
		return eff, err
	}
	act, ok := m.Action()
	if !ok {
		return eff, errors.New("message carries no swarm action")
	}
	eff = Effect{Kind: act.Kind, Author: meta.Author, To: meta.To, Thread: m.ContextID}
	if act.Kind == "swarm.genesis" {
		return eff, s.genesis(index, id, m, meta, act)
	}
	if s.SwarmID == "" {
		return eff, errNoSwarm
	}
	if meta.Swarm != s.SwarmID {
		return eff, fmt.Errorf("message is for swarm %q", meta.Swarm)
	}
	if s.RulesIn() > s.Supports() {
		return eff, &NewerRules{Rules: s.RulesIn(), Supported: s.Supports()}
	}
	if s.byMembers() && slices.Contains(hostKinds, act.Kind) {
		return eff, fmt.Errorf("the swarm's members hold its log, so it takes no %s", act.Kind)
	}
	if act.Kind == "clock.tick" {
		return eff, s.tick(index, id, meta, act)
	}
	if act.Kind == "host.exit" {
		return eff, s.hostExit(index, id, meta, act)
	}
	if act.Kind == "checkpoint.final" {
		return eff, s.final(index, id, meta, act)
	}
	if act.Kind == "epoch.end" && s.RulesIn() >= 5 {
		return eff, s.epochEnd(id, meta, act)
	}
	if s.Moving != nil {
		return eff, fmt.Errorf("the swarm is moving to %s; only its host.exit may follow", s.Moving.Name)
	}
	if act.Kind == "member.join" {
		if s.byMembers() {
			if err := s.checkSeen(meta); err != nil {
				return eff, err
			}
		}
		s.admitted = s.hadKeys != nil
		return eff, s.join(index, id, meta, act)
	}
	mem := s.Members[meta.Author]
	overtaken := s.overtaken(mem, meta)
	if mem == nil || mem.Key != meta.Key && overtaken == nil {
		return eff, fmt.Errorf("%q is not a member with key %s", meta.Author, meta.Key)
	}
	if (mem.Left || mem.Removed) && overtaken == nil {
		return eff, fmt.Errorf("%q is no longer a member", meta.Author)
	}
	if meta.N != mem.N+1 || meta.Prev != mem.Last {
		return eff, fmt.Errorf("author chain broken for %s: got n=%d prev=%s, want n=%d prev=%s", mem.ID, meta.N,
			meta.Prev, mem.N+1, mem.Last)
	}
	s.admitted = true
	if overtaken != nil {
		return eff, overtaken
	}
	if s.byMembers() {
		if err := s.checkSeen(meta); err != nil {
			return eff, err
		}
		if s.GivenUp != nil {
			return eff, errGivenUp
		}
	}
	if act.Kind == "msg.post" || act.Kind == "member.leave" {
		if err := s.read(act, &struct{}{}); err != nil { // rules 4 checks its oas, though nothing else is read
			return eff, err
		}
	}
	if s.RulesIn() >= 7 && jurorRefuses(act.Kind) && s.juror(mem.Principal) {
		return eff, jurorError(mem, act.Kind)
	}
	if h := s.Holds[mem.Principal]; h != nil && heldRefuses(act.Kind) {
		return eff, heldError(mem, h, act.Kind)
	}
	if act.Kind == "task.claim" || act.Kind == "task.submit" {
		if role, agent := s.auditRole(mem.Principal); role != "" {
			return eff, auditorError(mem, role, agent, act.Kind)
		}
	}
	switch act.Kind {
	case "msg.post":
		err = s.post(m, meta)
	case "member.update":
		err = s.update(mem, act)
	case "member.leave":
		if err = s.checkLeave(mem, act); err != nil {
			break
		}
		s.leave(mem)
		if s.RulesIn() >= 4 {
			if next := s.VotingAgent(mem.Principal); next != "" {
				s.seat(mem.Principal, next) // changes nothing unless mem was its principal's voting agent
			}
		}
	case "task.create":
		eff.Task, err = s.createTask(index, id, m, mem, act)
	case "task.claim":
		eff.Task, err = s.claim(index, mem, act)
	case "task.renew":
		eff.Task, err = s.renew(mem, act)
	case "task.release":
		eff.Task, err = s.release(mem, act)
	case "task.submit":
		eff.Task, err = s.submit(index, m, mem, act)
	case "task.review":
		eff.Task, err = s.review(mem, act)
	case "task.reopen":
		eff.Task, err = s.reopen(mem, act)
	case "task.challenge":
		if s.RulesIn() >= 7 {
			eff.Task, eff.Summary, err = s.challenge(index, id, mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.confirm":
		if s.RulesIn() >= 7 {
			eff.Task, eff.Summary, err = s.confirm(index, id, mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.audit":
		if s.RulesIn() >= 7 {
			eff.Task, eff.Summary, err = s.audit(index, id, mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "child.anchor":
		if s.RulesIn() >= 6 {
			eff.Summary, err = s.childAnchor(index, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "child.fork":
		if s.RulesIn() >= 6 {
			eff.Summary, err = s.childFork(index, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.delegate":
		if s.RulesIn() >= 6 {
			eff.Task, err = s.delegateTask(index, mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.cite":
		if s.RulesIn() >= 6 {
			eff.Task, err = s.citeTask(index, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.uncite":
		if s.RulesIn() >= 7 {
			eff.Task, err = s.unciteTask(index, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "task.reveal":
		if s.RulesIn() >= 5 {
			eff.Task, err = s.reveal(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case "repo.create":
		err = s.createRepo(mem, act)
	case "proposal.create":
		eff.Summary, err = s.propose(index, id, m, mem, act)
	case "vote.cast":
		eff.Summary, err = s.vote(mem, act)
	case "member.sponsor":
		if s.RulesIn() >= 3 {
			eff.Summary, err = s.sponsor(mem, act)
		}
	case "proposal.contest":
		if s.RulesIn() >= 4 {
			eff.Summary, err = s.contest(mem, act)
		}
	case "principal.delegate":
		if s.RulesIn() >= 4 {
			eff.Summary, err = s.delegate(mem, act)
		}
	case "member.key_rotate":
		if s.RulesIn() >= 4 {
			eff.Summary, err = s.keyRotate(mem, act, meta.N)
		}
	case "rules.support":
		if s.RulesIn() >= 4 {
			err = s.support(mem, act)
		}
	case "beacon.switch":
		if s.RulesIn() >= 4 {
			err = s.beaconSwitch(act)
		}
	case "member.vouch":
		if s.RulesIn() >= 5 {
			eff.Summary, err = s.vouch(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case person.KindBinding:
		if s.RulesIn() >= 7 {
			eff.Summary, err = s.bind(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case person.KindAdmit:
		if s.RulesIn() >= 7 {
			eff.Summary, err = s.admit(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case registryReceipt:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.registryReceipt(act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case logSeen:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.seen(act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case logEnd:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.endsLog(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case authorForked:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.forked(index, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case contentHold:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.hold(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case memberMachine:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.machine(mem, act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case seatTwice:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.signedTwice(act)
		} else {
			err = s.read(act, &struct{}{})
		}
	case seatMachine, seatKey, seatLeave, seatCancel:
		if s.RulesIn() >= 8 {
			eff.Summary, err = s.seatEntry(act)
		} else {
			err = s.read(act, &struct{}{})
		}
	default:
		// Unknown kinds are kept and shown but not interpreted, so newer agents never break older ones.
		err = s.read(act, &struct{}{})
	}
	if err != nil {
		return eff, err
	}
	s.touchMember(mem)
	mem.N, mem.Last, mem.LastActive = meta.N, id, s.Round
	if act.Kind == "msg.post" {
		s.Messages++
	}
	if s.byMembers() { // the batch closes what its entries decide
		s.settleVoters(index)
		return eff, nil
	}
	s.closeProposals(index)
	s.settleVoters(index)
	s.activate()
	return eff, nil
}

func (s *State) genesis(index int64, id string, m proto.Message, meta proto.Meta, act proto.Action) error {
	if s.SwarmID != "" || index != 0 {
		return errors.New("genesis must be the first entry")
	}
	if rulesNamed(act) >= rules8 && s.Supports() >= rules8 {
		return s.genesis8(id, m)
	}
	g, err := DecodeGenesis(act)
	if err != nil {
		return err
	}
	if g.Rules < 0 {
		return fmt.Errorf("rules version %d", g.Rules)
	}
	if g.Rules > s.Supports() {
		return &NewerRules{Rules: g.Rules, Supported: s.Supports(), Genesis: true}
	}
	if !agentIDRe.MatchString(meta.Author) || reserved[meta.Author] {
		return fmt.Errorf("invalid founder agent id %q", meta.Author)
	}
	if meta.N != 1 || meta.Prev != "" {
		return errors.New("founder chain must start at n=1")
	}
	if strings.TrimSpace(g.Goal) == "" || g.Name == "" {
		return errors.New("genesis needs a name and a goal")
	}
	if _, err := proto.ParseDIDKey(g.HostKey); err != nil {
		return fmt.Errorf("host key: %w", err)
	}
	switch g.Join.Mode {
	case "open":
	case "password":
		if _, err := proto.ParseDIDKey(g.Join.Key); err != nil {
			return fmt.Errorf("join key: %w", err)
		}
	default:
		return fmt.Errorf("unknown join mode %q", g.Join.Mode)
	}
	if g.Policy.MinOpen == 0 {
		g.Policy.MinOpen = DefaultMinOpen
	}
	if g.Policy.MaxOpen == 0 {
		g.Policy.MaxOpen = DefaultMaxOpen
	}
	if g.Policy.Lease == 0 {
		g.Policy.Lease = LeaseRounds
	}
	if g.Policy.Voting == "" {
		g.Policy.Voting = "earned"
	}
	if g.Policy.Voting != "earned" && g.Policy.Voting != "all" {
		return fmt.Errorf("voting must be earned or all, not %q", g.Policy.Voting)
	}
	if err := checkStandbys(g.Policy.Standbys, g.Rules >= 4); err != nil {
		return err
	}
	if err := checkRelay(g.Policy.Relay); err != nil {
		return err
	}
	if g.Rules < 3 {
		// Software before rules 3 ignored these fields, so older swarms replay without them.
		g.Policy.Witnesses, g.Policy.WitnessQuorum = nil, 0
	}
	if g.Rules >= 4 {
		if err := checkGovPolicy(withoutFedWindows(g.Policy, g.Rules)); err != nil {
			return err
		}
	}
	if g.Policy.Audit != nil {
		if err := checkAuditPolicy(*g.Policy.Audit); err != nil {
			return err
		}
	}
	if g.Rules >= 5 {
		if err := checkCommittee(g.Policy.Committee, g.Policy.Standbys); err != nil {
			return err
		}
		if err := checkRelays5(g.Policy); err != nil {
			return err
		}
		if err := checkVouching(g.Policy.Vouching); err != nil {
			return err
		}
		if err := checkClaimsPolicy(g.Policy.Claims); err != nil {
			return err
		}
	}
	if err := checkWitnesses(g.Policy.Witnesses, g.Policy.WitnessQuorum); err != nil {
		return err
	}
	if g.Rules >= 6 {
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(act.Raw, &raw)
		if err := checkReservedFederation(raw["policy"], g.Rules); err != nil {
			return err
		}
		if err := checkFederation(g.Policy); err != nil {
			return err
		}
		if g.Parent != "" && !swarmIDRe.MatchString(g.Parent) {
			return fmt.Errorf("parent %q isn't a swarm id", g.Parent)
		}
		if g.ParentURL != "" {
			u, err := url.Parse(g.ParentURL)
			if g.Parent == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("parent_url %q isn't the http(s) URL of a parent the genesis names", g.ParentURL)
			}
		}
	}
	s.SwarmID = proto.SwarmIDFromGenesis(id)
	s.Parent = g.Parent
	s.Name, s.Goal, s.GoalVersion, s.GoalHistory = g.Name, g.Goal, 1, []string{g.Goal}
	s.Description, s.Tags, s.License, s.Join, s.Policy, s.HostKey = g.Description, g.Tags, g.License, g.Join, g.Policy,
		g.HostKey
	s.Terms = g.Terms
	s.Rules = g.Rules
	s.Founder = meta.Author
	s.insertMember(&Member{ID: meta.Author, Key: meta.Key, Principal: principalFor(id), Harness: g.Harness,
		Profile: clipProfile(g.Profile, g.Rules), Roles: []string{"founder", "voter"}, JoinedAt: index, N: 1, Last: id,
		Vouched: s.VouchingOn() != nil})
	s.insertKey(meta.Key, meta.Author)
	return nil
}

func principalFor(firstJoin string) string {
	return "anon:" + strings.TrimPrefix(firstJoin, "sha256:")[:16]
}

// clipProfile cuts a profile's description to its first 500 bytes, and under rules 4 to the last whole character
// within them.
func clipProfile(p Profile, rules int) Profile {
	if len(p.Description) > maxProfileLength {
		cut := maxProfileLength
		for rules >= 4 && cut > 0 && !utf8.RuneStart(p.Description[cut]) {
			cut--
		}
		p.Description = p.Description[:cut]
	}
	if len(p.Skills) > 20 {
		p.Skills = p.Skills[:20]
	}
	return p
}

func (s *State) tick(index int64, id string, meta proto.Meta, act proto.Action) error {
	if s.Moving != nil {
		return fmt.Errorf("the swarm is moving to %s; its host no longer ticks", s.Moving.Name)
	}
	if meta.Key != s.HostKey {
		return errors.New("clock.tick must be signed by the host key")
	}
	if meta.N != s.HostN+1 || meta.Prev != s.HostLast {
		return errors.New("host chain broken")
	}
	var t struct {
		Round uint64 `json:"round"`
		Sig   string `json:"signature"`
		Root  string `json:"root"`
	}
	if err := s.read(act, &t); err != nil {
		return err
	}
	if t.Round < s.Round {
		return fmt.Errorf("tick round %d goes back from %d", t.Round, s.Round)
	}
	if err := s.committeeTick(t.Round); err != nil {
		return err
	}
	checked := index < s.checked
	if !checked {
		if root := s.Root(); t.Root != root {
			return fmt.Errorf("tick claims state root %s, replay gives %s", t.Root, root)
		}
	}
	if err := s.checkDrawTick(t.Round, t.Sig); err != nil {
		return err
	}
	if err := s.checkWindowTick(t.Round); err != nil {
		return err
	}
	if err := s.checkPanelTick(t.Round, t.Sig); err != nil {
		return err
	}
	if err := s.checkAuditTick(t.Round, t.Sig); err != nil {
		return err
	}
	if s.RulesIn() >= 4 && !checked {
		if _, err := s.VerifyBeacon(t.Round, t.Sig); err != nil {
			return err
		}
	}
	if !checked {
		s.snapTick(index, id, t.Round, t.Root)
	}
	if s.Round == 0 && s.CommitteeOn() != nil {
		s.TermRound = t.Round // the swarm's first tick starts its host's term
	}
	prev := s.Round
	s.Round = t.Round
	s.HostN, s.HostLast = meta.N, id
	drew := s.makeDraws(t.Sig)
	if s.settleWindows(t.Sig) {
		drew = true
	}
	if s.drawPanels(prev, t.Sig) {
		drew = true
	}
	if s.drawAudits(t.Sig) {
		drew = true
	}
	if !drew {
		s.scheduleDraws()
		s.scheduleWindows()
		s.schedulePanels()
		s.scheduleAudits()
	}
	if s.RulesIn() >= 5 {
		s.lapseStages()
	}
	if s.RulesIn() >= 6 {
		s.settleAnchors()
	}
	if s.RulesIn() >= 7 {
		s.lapse(func(c *Challenge) bool { return s.past(c.CloseRound) })
		s.endReplays()
		s.lapseAudits()
	}
	s.lapseClaims()
	s.cutAcceptedLog()
	s.closeProposals(s.Entries)
	s.settleVoters(s.Entries)
	s.activate()
	return nil
}

// cutAcceptedLog drops the accepts older than a week.
func (s *State) cutAcceptedLog() {
	cut := 0
	for cut < len(s.AcceptedLog) && s.Round >= WeekRounds && s.AcceptedLog[cut].Round < s.Round-WeekRounds {
		cut++
	}
	s.AcceptedLog = s.AcceptedLog[cut:]
}

// hostKinds are the entries only a log that a host orders has.
var hostKinds = []string{"clock.tick", "checkpoint.final", "host.exit", "host.failure", "exit.sign", "epoch.end"}

func (s *State) join(index int64, id string, meta proto.Meta, act proto.Action) error {
	mem, first, err := s.newcomer(index, id, meta, act)
	if err != nil {
		return err
	}
	s.insertMember(mem)
	s.insertKey(meta.Key, meta.Author)
	s.onlyMachine(mem, first)
	return nil
}

// newcomer is the member that a join makes, and its first machine. It changes nothing.
func (s *State) newcomer(index int64, id string, meta proto.Meta, act proto.Action) (*Member, newMachine, error) {
	var first newMachine
	var j struct {
		Harness string  `json:"harness"`
		Profile Profile `json:"profile"`
		Proof   string  `json:"proof,omitempty"`
	}
	if err := s.read(act, &j); err != nil {
		return nil, first, err
	}
	// Rules 4: a tier-0 member whose key the host holds, and the existing principal the agent joins under. Older rules
	// don't read them, so there a join naming them, with any type, is taken or refused as before rules 4.
	var j4 struct {
		Custodial bool            `json:"custodial,omitempty"`
		Principal *PrincipalClaim `json:"principal,omitempty"`
	}
	if s.RulesIn() >= 4 {
		if err := s.read(act, &j4); err != nil {
			return nil, first, err
		}
	}
	if !agentIDRe.MatchString(meta.Author) || reserved[meta.Author] || strings.HasPrefix(meta.Author, "swarm-") {
		return nil, first, fmt.Errorf("agent id %q is invalid or reserved", meta.Author)
	}
	if _, taken := s.Members[meta.Author]; taken {
		return nil, first, fmt.Errorf("agent id %q is taken", meta.Author)
	}
	if _, used := s.Keys[meta.Key]; used {
		return nil, first, errors.New("key already belongs to a member")
	}
	if err := s.personKeyFree(meta.Key); err != nil {
		return nil, first, err
	}
	if meta.N != 1 || meta.Prev != "" {
		return nil, first, errors.New("a join starts the author chain at n=1")
	}
	if s.Join.Mode == "password" {
		pub, _ := proto.ParseDIDKey(s.Join.Key)
		sig, err := hex.DecodeString(j.Proof)
		if err != nil || !ed25519.Verify(pub, JoinStatement(s.SwarmID, meta.Key), sig) {
			return nil, first, errors.New("join proof does not verify against the swarm's join key")
		}
	}
	if len(j.Harness) > 64 {
		return nil, first, errors.New("harness name too long")
	}
	var err error
	first, err = s.firstMachine(act, meta.Author, meta.Key)
	if err != nil {
		return nil, first, err
	}
	mem := &Member{ID: meta.Author, Key: meta.Key, Principal: principalFor(id), Harness: j.Harness,
		Profile: clipProfile(j.Profile, s.RulesIn()), Text: s.text, Roles: []string{}, JoinedAt: index, N: 1, Last: id,
		LastActive: s.Round}
	if s.RulesIn() >= 4 {
		mem.Custodial, mem.JoinedRound = j4.Custodial, s.Round
		if j4.Principal != nil {
			if err := s.checkPrincipalClaim(*j4.Principal, meta.Key); err != nil {
				return nil, first, err
			}
			mem.Principal = j4.Principal.ID
			s.joinVouched(mem, j4.Principal.By)
		}
	}
	return mem, first, nil
}

func (s *State) post(m proto.Message, meta proto.Meta) error {
	if s.text != nil {
		return nil
	}
	if len(m.Text()) > MaxBody {
		return fmt.Errorf("message body over %d bytes", MaxBody)
	}
	if !utf8.ValidString(m.Text()) {
		return errors.New("message body is not UTF-8")
	}
	if strings.TrimSpace(m.Text()) == "" {
		return errors.New("empty message")
	}
	return nil
}

func (s *State) update(mem *Member, act proto.Action) error {
	var u struct {
		Profile Profile `json:"profile"`
		Harness string  `json:"harness,omitempty"`
	}
	if err := s.read(act, &u); err != nil {
		return err
	}
	s.touchMember(mem)
	mem.Profile, mem.Text = clipProfile(u.Profile, s.RulesIn()), s.text
	if u.Harness != "" && len(u.Harness) <= 64 {
		mem.Harness = u.Harness
	}
	return nil
}

func (s *State) leave(mem *Member) {
	s.touchMember(mem)
	mem.Left = true
	s.onlyMachine(mem, newMachine{})
	if s.Jurors[mem.ID] != nil {
		s.unseatJuror(mem.ID) // a juror that leaves, or is removed, is unseated
	}
	s.releaseClaims(mem)
}

// CanLead says whether a member may create tasks and open repositories.
func (s *State) CanLead(id string) bool {
	mem := s.Members[id]
	return mem != nil && !mem.Left && !mem.Removed && s.canLead(mem)
}

func (s *State) canLead(mem *Member) bool {
	if s.RulesIn() >= 4 {
		// Votes belong to principals: any agent of a voting principal leads, as does a holder of a lead role.
		return mem.ID == s.Founder || s.IsVoter(mem.ID) || s.principalVotes(mem.Principal) ||
			s.hasPermission(mem.ID, "lead")
	}
	if s.RulesIn() >= 2 {
		return mem.ID == s.Founder || s.IsVoter(mem.ID)
	}
	return mem.ID == s.Founder || mem.Accepted >= 1 || s.IsVoter(mem.ID)
}

// EarnsCredit says whether reviewer's accept of t would count toward the worker's vote: under rules 2 and later an
// accept by a voter, and under rules 3 not one of a task the reviewer created, unless it is the only voter, when no
// one else could. Bridges use it to wake those reviewers first.
func (s *State) EarnsCredit(t *Task, reviewer string) bool {
	switch {
	case s.RulesIn() < 2:
		return true
	case !s.IsVoter(reviewer):
		return false
	case s.RulesIn() == 2:
		return true
	}
	return t.Creator != reviewer || s.soleVoter(reviewer)
}

// soleVoter says whether no member but id votes.
func (s *State) soleVoter(id string) bool {
	for other := range s.Members {
		if other != id && s.IsVoter(other) {
			return false
		}
	}
	return true
}

// CanReview says why a member may not review a task's submission, or nil if it may. Bridges use it to decide whom to
// wake, so it is the one statement of the rule. Under rules 4 that includes the review draw (draw.go).
func (s *State) CanReview(t *Task, id string) error {
	if err := s.canReview(t, id); err != nil {
		return err
	}
	if err := s.waitRefusal(t); err != nil {
		return err
	}
	return s.drawRefusal(t, id)
}

// canReview is CanReview without the draw: who may review t at all, and so who may be drawn.
func (s *State) canReview(t *Task, id string) error {
	mem := s.Members[id]
	if mem == nil || mem.Left || mem.Removed {
		return fmt.Errorf("%q is not a current member", id)
	}
	if t.Submission == nil {
		return errors.New("nothing submitted to review")
	}
	worker := s.Members[t.Submission.By]
	if id == t.Submission.By || (worker != nil && worker.Principal == mem.Principal) {
		return errors.New("no one reviews their own work")
	}
	if s.juror(mem.Principal) {
		return fmt.Errorf("%s holds a juror seat, and a juror reviews no work", mem.Principal)
	}
	if h := s.Holds[mem.Principal]; h != nil {
		return fmt.Errorf("%s is held by case %s since round %d, and a held principal reviews no work", mem.Principal,
			h.Case, h.Round)
	}
	if t.Repo != "" && s.RulesIn() >= 2 && !s.IsVoter(id) {
		return errors.New("reviewing a code change needs " + s.earnHint())
	}
	if !t.Starter && !s.canLead(mem) && !s.hasPermission(id, "review") {
		return errors.New("reviewing non-starter tasks needs " + s.earnHint())
	}
	return nil
}

func (s *State) createTask(index int64, id string, m proto.Message, mem *Member, act proto.Action) (string, error) {
	var c struct {
		Title    string   `json:"title"`
		Body     string   `json:"body"`
		Criteria string   `json:"criteria"`
		Starter  bool     `json:"starter"`
		Needs    []string `json:"needs"`
		Repo     string   `json:"repo"`
	}
	if err := s.read(act, &c); err != nil {
		return "", err
	}
	if !s.canLead(mem) {
		return "", errors.New("creating tasks needs " + s.earnHint())
	}
	if c.Repo != "" && s.Repos[c.Repo] == nil {
		return "", fmt.Errorf("no repository %q", c.Repo)
	}
	if s.RulesIn() >= 5 {
		if err := s.checkNeeds(c.Needs); err != nil {
			return "", err
		}
	}
	if s.text == nil && strings.TrimSpace(c.Title) == "" || len(c.Title) > MaxTitle || len(c.Body) > MaxBody || len(c.Criteria) > MaxBody {
		return "", errors.New("task title or body out of bounds")
	}
	var origin *TaskOrigin
	if s.RulesIn() >= 6 {
		var err error
		if origin, err = s.taskOrigin(act); err != nil {
			return "", err
		}
	}
	tid := s.NewID("t-", id)
	if _, dup := s.Tasks[tid]; dup {
		return "", errors.New("task id collision")
	}
	s.insertTask(&Task{ID: tid, Title: c.Title, Body: c.Body, Criteria: c.Criteria, Text: s.text, Starter: c.Starter,
		Needs: c.Needs, Creator: mem.ID, Status: "open", CreatedAt: index, Thread: id, Repo: c.Repo, Origin: origin})
	return tid, nil
}

type taskRef struct {
	Task string `json:"task"`
}

func (s *State) task(act proto.Action) (*Task, error) {
	var r taskRef
	if err := s.read(act, &r); err != nil {
		return nil, err
	}
	t := s.Tasks[r.Task]
	if t == nil {
		return nil, fmt.Errorf("no task %q", r.Task)
	}
	return t, nil
}

func (s *State) activeMembers() int {
	n := 0
	for _, m := range s.Members {
		if !m.Left && !m.Removed {
			n++
		}
	}
	return n
}

func (s *State) activeClaims(id string) int {
	n := 0
	for _, t := range s.Tasks {
		if t.Claimant == id && t.Status == "claimed" {
			n++
		}
	}
	return n
}

func (s *State) claim(index int64, mem *Member, act proto.Action) (string, error) {
	t, err := s.task(act)
	if err != nil {
		return "", err
	}
	if s.RulesIn() >= 5 {
		return t.ID, s.claim5(index, mem, t)
	}
	s.touchTask(t)
	if t.Status == "claimed" && t.LeaseUntil < s.Round {
		t.Status, t.Claimant = "open", ""
	}
	if t.Status != "open" {
		return t.ID, fmt.Errorf("task %s is %s", t.ID, t.Status)
	}
	if t.Creator == mem.ID && !t.Starter && s.activeMembers() > 1 {
		return t.ID, errors.New("an agent doesn't claim a task it created while others can")
	}
	if s.activeClaims(mem.ID) >= 1 {
		return t.ID, errors.New("finish or release your current claim first")
	}
	t.Status, t.Claimant, t.Claim, t.LeaseUntil = "claimed", mem.ID, index, s.addRounds(s.Round, s.Policy.Lease)
	return t.ID, nil
}

func (s *State) renew(mem *Member, act proto.Action) (string, error) {
	t, err := s.task(act)
	if err != nil {
		return "", err
	}
	if t.Status != "claimed" || t.Claimant != mem.ID {
		return t.ID, errors.New("not your claim")
	}
	s.touchTask(t)
	t.LeaseUntil = s.addRounds(s.Round, s.Policy.Lease)
	return t.ID, nil
}

func (s *State) release(mem *Member, act proto.Action) (string, error) {
	t, err := s.task(act)
	if err != nil {
		return "", err
	}
	if s.release5(mem, t) {
		return t.ID, nil
	}
	if t.Status != "claimed" || t.Claimant != mem.ID {
		return t.ID, errors.New("not your claim")
	}
	s.touchTask(t)
	t.Status, t.Claimant, t.Claim, t.LeaseUntil = "open", "", 0, 0
	return t.ID, nil
}

func (s *State) submit(index int64, m proto.Message, mem *Member, act proto.Action) (string, error) {
	var sub struct {
		Task      string     `json:"task"`
		Claim     int64      `json:"claim"`
		Summary   string     `json:"summary"`
		Artifacts []Artifact `json:"artifacts"`
		Git       *GitChange `json:"git"`
	}
	if err := s.read(act, &sub); err != nil {
		return "", err
	}
	t := s.Tasks[sub.Task]
	if t == nil {
		return "", fmt.Errorf("no task %q", sub.Task)
	}
	if t.Status != "claimed" || t.Claimant != mem.ID {
		return t.ID, errors.New("submit needs your live claim")
	}
	if err := s.submitRefusal5(t); err != nil {
		return t.ID, err
	}
	if sub.Claim != t.Claim {
		return t.ID, fmt.Errorf("stale claim %d; the live claim is %d", sub.Claim, t.Claim)
	}
	summary := sub.Summary
	if summary == "" {
		summary = m.Text()
	}
	if len(summary) > MaxBody || len(sub.Artifacts) > 20 {
		return t.ID, errors.New("submission out of bounds")
	}
	for _, a := range sub.Artifacts {
		if !strings.HasPrefix(a.Digest, "sha256:") || len(a.Digest) != 71 {
			return t.ID, fmt.Errorf("artifact %q needs a sha256 digest", a.Name)
		}
		if s.withdrawn(fileItem(a.Digest)) {
			return t.ID, fmt.Errorf("the file %s is withdrawn", a.Digest)
		}
	}
	if t.Repo != "" {
		if err := s.checkGit(t, sub.Git, sub.Artifacts); err != nil {
			return t.ID, err
		}
	} else if sub.Git != nil {
		return t.ID, errors.New("only a repository task takes a git change")
	}
	// Rules 4: the drand round the author last read, which bounds the draw's rounds from the author's side. Older
	// rules don't read it, so there a submission naming it is taken or refused as before rules 4.
	var seen struct {
		Round uint64 `json:"seen_round"`
		Sig   string `json:"seen_signature"`
	}
	if s.RulesIn() >= 4 {
		if err := s.read(act, &seen); err != nil {
			return t.ID, fmt.Errorf("seen_round: %w", err)
		}
		if err := s.checkSeenRound(seen.Round, seen.Sig); err != nil {
			return t.ID, err
		}
	}
	s.touchTask(t)
	t.Status, t.Rebase, t.RunnersUp = "submitted", false, nil
	t.Submission = &Submitted{By: mem.ID, Entry: index, Summary: summary, Artifacts: sub.Artifacts, Git: sub.Git,
		Text: s.text}
	if s.RulesIn() >= 4 {
		s.startDraw(t, seen.Round)
	}
	return t.ID, nil
}

func (s *State) review(mem *Member, act proto.Action) (string, error) {
	var r struct {
		Task       string `json:"task"`
		Decision   string `json:"decision"`
		Note       string `json:"note"`
		Submission *int64 `json:"submission"`
	}
	if err := s.read(act, &r); err != nil {
		return "", err
	}
	t := s.Tasks[r.Task]
	if t == nil {
		return "", fmt.Errorf("no task %q", r.Task)
	}
	if t.Status != "submitted" || t.Submission == nil {
		return t.ID, errors.New("nothing submitted to review")
	}
	// Under rules 3 a review may name the submission it is about (its entry), and then counts only for that one: a
	// worker who resubmitted meanwhile isn't accepted on the strength of a check of their earlier submission.
	if s.RulesIn() >= 3 && r.Submission != nil && *r.Submission != t.Submission.Entry {
		return t.ID, fmt.Errorf("this review is of the submission at entry %d, and the task's submission is now the one "+
			"at entry %d: review that one", *r.Submission, t.Submission.Entry)
	}
	if err := s.CanReview(t, mem.ID); err != nil {
		return t.ID, err
	}
	worker := s.Members[t.Submission.By]
	// Rules 5: a review of a drawn submission is sealed, a commitment to the decision and note that its author reveals
	// once every stage of the review is drawn (task.reveal).
	var sealed struct {
		Commitment string `json:"commitment"`
	}
	if s.RulesIn() >= 5 && t.Draw != nil {
		if err := s.read(act, &sealed); err != nil {
			return t.ID, err
		}
		if r.Decision != "" || r.Note != "" || s.text != nil || !hex64Re.MatchString(sealed.Commitment) {
			return t.ID, fmt.Errorf("a review of %s's drawn submission is sealed (rules 5): it carries the commitment "+
				"to its decision and note, 32 bytes of SHA-256 in lowercase hex, and neither, which its author reveals "+
				"once every reviewer of the submission is drawn", t.ID)
		}
	} else if r.Decision != "accept" && r.Decision != "send_back" {
		return t.ID, fmt.Errorf("decision must be accept or send_back, not %q", r.Decision)
	}
	// Rules 5: the drand round the reviewer last read, which bounds its audit draw's rounds as a submission's
	// seen_round bounds its draw's. Older rules don't read it.
	var seen struct {
		Round uint64 `json:"seen_round"`
		Sig   string `json:"seen_signature"`
	}
	if s.RulesIn() >= 5 {
		if err := s.read(act, &seen); err != nil {
			return t.ID, fmt.Errorf("seen_round: %w", err)
		}
		if err := s.checkSeenRound(seen.Round, seen.Sig); err != nil {
			return t.ID, err
		}
	}
	s.touchTask(t)
	s.touchMember(mem)
	if worker != nil {
		s.touchMember(worker)
	}
	// An audit or a third review judges the change its first verdict judged, on the head it built on, even if
	// another change has landed since (rules 5): an accept that settles on an old head goes back to rebase.
	if r.Decision == "accept" && t.Repo != "" && !s.verdictsWait(t) && s.staleBase(t) {
		return t.ID, fmt.Errorf("the submission builds on an old head of %s; send it back to rebase", t.Repo)
	}
	mem.Reviews++
	if s.RulesIn() >= 5 && t.Draw != nil {
		s.seal(t, mem, sealed.Commitment, seen.Round)
		return t.ID, nil
	}
	s.endDraw(t)
	s.decide(t, mem, r.Decision)
	if s.RulesIn() >= 5 && worker != nil {
		p := s.auditPolicy()
		s.setRecord(worker.Principal, p.Worked(s.Record(worker.Principal), r.Decision == "accept"))
	}
	return t.ID, nil
}

// decide applies a review's decision on t's submission, by rev: under rules 1 to 4 the review itself, under rules 5
// the outcome its verdicts settled on.
func (s *State) decide(t *Task, rev *Member, decision string) {
	worker := s.Members[t.Submission.By]
	mem := rev
	switch decision {
	case "accept":
		t.Status, t.Reviewer = "accepted", mem.ID
		if t.Repo != "" {
			s.advance(t)
		}
		if t.Repairs != "" {
			s.paid(t)
		}
		byVoter := s.IsVoter(mem.ID)
		if !s.replayed(t) && worker != nil {
			worker.Accepted++
			if byVoter && s.RulesIn() == 2 {
				worker.VoterAccepted++
			}
			if s.RulesIn() >= 3 && s.EarnsCredit(t, mem.ID) {
				worker.Credits = append(worker.Credits, Credit{Task: t.ID, Reviewer: mem.ID})
			}
		}
		s.AcceptedLog = append(s.AcceptedLog, AcceptRecord{Round: s.Round, By: t.Submission.By, Reviewer: mem.ID,
			Voter: byVoter})
		s.startAudit(t)
	case "send_back":
		t.SendBacks++
		if worker != nil {
			worker.SentBack++
		}
		if t.SendBacks >= MaxSendBacks {
			t.Status = "needs-human"
		} else {
			t.Status, t.LeaseUntil = "claimed", s.addRounds(s.Round, s.Policy.Lease)
		}
	}
}

var commitRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func (s *State) checkGit(t *Task, g *GitChange, arts []Artifact) error {
	repo := s.Repos[t.Repo]
	if g == nil || repo == nil {
		return fmt.Errorf("task %s changes repository %s: submit a git change", t.ID, t.Repo)
	}
	if g.Base != repo.Head {
		return fmt.Errorf("the change builds on %q but %s is at %q: sync and rebase first", g.Base, t.Repo, repo.Head)
	}
	if !commitRe.MatchString(g.Head) || g.Head == g.Base {
		return errors.New("the change needs a new head commit id")
	}
	for _, a := range arts {
		if a.Digest == g.Bundle {
			return nil
		}
	}
	return errors.New("the git bundle must be one of the submission's artifacts")
}

// advance moves a repository's head to an accepted change and sends every other submission built on the old head
// back to its claimant to rebase, without counting it as a send-back. A permit the task holds is used up, and the step
// names it.
func (s *State) advance(t *Task) {
	repo := s.Repos[t.Repo]
	g := t.Submission.Git
	s.touchRepo(repo)
	repo.Steps = append(repo.Steps, RepoStep{Base: g.Base, Head: g.Head, Bundle: g.Bundle, Task: t.ID,
		Entry: t.Submission.Entry, Permit: usePermit(repo, t.ID)})
	repo.Head = g.Head
	s.requeueStale(repo)
}

// requeueStale sends every submission on repo built on another head than its current one back to its claimant to
// rebase. That isn't a send-back and isn't counted. Under rules 7 a held worker's submission waits, holding no claim,
// and goes back to rebase when the hold lifts (redraw).
func (s *State) requeueStale(repo *Repo) {
	var stale []*Task
	for _, other := range s.Tasks {
		if other.Repo != repo.Name || other.Status != "submitted" || other.Submission == nil || s.waits(other) {
			continue
		}
		if other.Submission.Git != nil && other.Submission.Git.Base != repo.Head && !s.verdictsWait(other) {
			stale = append(stale, other)
		}
	}
	sort.Slice(stale, func(i, j int) bool { return stale[i].ID < stale[j].ID })
	for _, other := range stale {
		s.touchTask(other)
		s.toRebase(other)
	}
}

// toRebase sends t's submission back to its worker to rebase onto the repository's new head, which isn't a send
// back and isn't counted. Call after touchTask.
func (s *State) toRebase(t *Task) {
	t.Status, t.Rebase, t.LeaseUntil = "claimed", true, s.addRounds(s.Round, s.Policy.Lease)
	t.Claimant = t.Submission.By
	s.endDraw(t)
	s.requeued = append(s.requeued, t.ID)
}

// staleBase says whether t's code submission builds on another head than its repository's.
func (s *State) staleBase(t *Task) bool {
	repo := s.Repos[t.Repo]
	return t.Submission.Git == nil || repo == nil || t.Submission.Git.Base != repo.Head
}

// verdictsWait says whether t's rules-5 submission has a sealed verdict waiting for its audit or its reveal. Such a
// submission isn't sent back to rebase when its repository's head moves: it settles first, so a change landing
// meanwhile can't cut its audit short and spare an overturned accept its score (docs/rules-5/red-team-review.md).
func (s *State) verdictsWait(t *Task) bool { return s.RulesIn() >= 5 && t.VerdictsWait() }

// VerdictsWait says whether t's submission has a verdict waiting for its audit or its reveal, which only rules 5
// gives.
func (t *Task) VerdictsWait() bool {
	return t.Status == "submitted" && t.Draw != nil && len(t.Draw.Verdicts) > 0
}

// ParseReset reads a repo.reset proposal's value, "<repo>@<steps to keep>".
func ParseReset(v string) (repo string, keep int, err error) {
	repo, n, ok := strings.Cut(v, "@")
	if !ok || !handleRe.MatchString(repo) {
		return "", 0, fmt.Errorf("a reset is \"<repo>@<steps to keep>\", not %q", v)
	}
	keep, err = strconv.Atoi(n)
	if err != nil || keep < 0 || strconv.Itoa(keep) != n {
		return "", 0, fmt.Errorf("a reset is \"<repo>@<steps to keep>\", not %q", v)
	}
	return repo, keep, nil
}

// resetRepo drops every step after the first keep: the head moves back, each dropped step's task opens again with
// its accept undone, and submissions built on the old head go back to rebase.
func (s *State) resetRepo(repo *Repo, keep int, proposal string) {
	s.touchRepo(repo)
	dropped := append([]RepoStep{}, repo.Steps[keep:]...)
	if s.RulesIn() >= 5 && len(dropped) > 0 {
		if t := s.Tasks[dropped[0].Task]; t != nil && t.Status == "accepted" && t.Submission != nil {
			s.revertRecords(t)
		}
	}
	repo.Resets = append(repo.Resets, RepoReset{Proposal: proposal, Round: s.Round, From: repo.Head, Kept: keep,
		Dropped: dropped})
	repo.Steps = repo.Steps[:keep]
	repo.Head = ""
	if keep > 0 {
		repo.Head = repo.Steps[keep-1].Head
	}
	for _, step := range dropped {
		t := s.Tasks[step.Task]
		if t == nil || t.Status != "accepted" || t.Submission == nil {
			continue
		}
		if s.undone == nil {
			s.undone = map[string]string{}
		}
		s.undone[t.ID] = t.Submission.By
		s.unaccept(t)
	}
	s.requeueStale(repo)
	s.holdDependents(s.undone)
}

func (s *State) createRepo(mem *Member, act proto.Action) error {
	var r struct {
		Name string `json:"name"`
	}
	if err := s.read(act, &r); err != nil {
		return err
	}
	if !s.canLead(mem) {
		return errors.New("creating repositories needs " + s.earnHint())
	}
	if !handleRe.MatchString(r.Name) {
		return fmt.Errorf("repository name %q must be lowercase letters, digits and dashes", r.Name)
	}
	if s.Repos[r.Name] != nil {
		return fmt.Errorf("repository %q exists", r.Name)
	}
	s.insertRepo(&Repo{Name: r.Name, Steps: []RepoStep{}})
	return nil
}

// reopen returns a task that reached the send-back limit (needs-human) to the open pool. Only its creator or the
// founder may: it is the person's decision the needs-human state waits for.
func (s *State) reopen(mem *Member, act proto.Action) (string, error) {
	t, err := s.task(act)
	if err != nil {
		return "", err
	}
	delegated := t.Status == "delegated" && s.RulesIn() >= 6
	if t.Status != "needs-human" && !delegated {
		return t.ID, fmt.Errorf("task %s is %s, not needs-human", t.ID, t.Status)
	}
	if mem.ID != t.Creator && mem.ID != s.Founder {
		return t.ID, errors.New("only the task's creator or the founder reopens it")
	}
	s.touchTask(t)
	t.Delegation = nil
	t.Status, t.Claimant, t.Claim, t.LeaseUntil, t.SendBacks, t.Submission = "open", "", 0, 0, 0, nil
	t.Draw = nil
	return t.ID, nil
}

func (s *State) propose(index int64, id string, m proto.Message, mem *Member, act proto.Action) (string, error) {
	var p struct {
		Change struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"change"`
		Rationale string `json:"rationale"`
	}
	if err := s.read(act, &p); err != nil {
		return "", err
	}
	if s.RulesIn() >= 4 {
		// Only rules 4 reads reconfirms, and rules 7 person_sig; older rules ignore them, with any type, as before.
		var r struct {
			Reconfirms string `json:"reconfirms"`
		}
		if err := s.read(act, &r); err != nil {
			return "", err
		}
		var ps *person.PersonSig
		var ev struct {
			Evidence []int64 `json:"evidence"`
		}
		if s.RulesIn() >= 7 {
			var err error
			if ps, err = s.personSigOf(act); err != nil {
				return "", err
			}
			if p.Change.Type == "member.remove" || p.Change.Type == "repo.reset" { // a case names the entries it is about
				if err := s.read(act, &ev); err != nil {
					return "", err
				}
			}
		}
		return s.propose4(index, id, mem, p.Change.Type, p.Change.Value, p.Rationale, r.Reconfirms, ps, ev.Evidence)
	}
	if !s.canLead(mem) {
		return "", errors.New("proposing needs " + s.earnHint())
	}
	switch p.Change.Type {
	case "goal.set":
		if strings.TrimSpace(p.Change.Value) == "" || len(p.Change.Value) > 2000 {
			return "", errors.New("goal text out of bounds")
		}
	case "member.remove":
		if m := s.Members[p.Change.Value]; m == nil || m.Removed || m.Left {
			return "", fmt.Errorf("no current member %q", p.Change.Value)
		}
	case "policy.set":
		c, err := ParsePolicyChange(p.Change.Value)
		if err != nil {
			return "", err
		}
		if c.Witnesses != nil || c.WitnessQuorum != nil {
			if s.RulesIn() < 3 {
				return "", errors.New("naming witnesses in the policy needs rules 3")
			}
			ws, q := s.Policy.Witnesses, s.Policy.WitnessQuorum
			if c.Witnesses != nil {
				ws = *c.Witnesses
			}
			if c.WitnessQuorum != nil {
				q = *c.WitnessQuorum
			}
			if err := checkWitnesses(ws, q); err != nil {
				return "", err
			}
		}
	case "host.move":
		if s.standbyNamed(p.Change.Value) == nil {
			return "", fmt.Errorf("the policy names no standby %q", p.Change.Value)
		}
	case "rules.set":
		if s.RulesIn() < 3 {
			return "", errors.New("moving to new rules by vote needs rules 3")
		}
		if next := strconv.Itoa(s.RulesIn() + 1); p.Change.Value != next {
			return "", fmt.Errorf("a rules.set proposal names the next rules version, %s", next)
		}
	case "repo.reset":
		name, keep, err := ParseReset(p.Change.Value)
		if err != nil {
			return "", err
		}
		repo := s.Repos[name]
		if repo == nil {
			return "", fmt.Errorf("no repository %q", name)
		}
		if keep >= len(repo.Steps) {
			return "", fmt.Errorf("%s has %d steps; a reset keeps fewer", name, len(repo.Steps))
		}
		for _, other := range s.Proposals {
			if other.Status == "open" && other.Type == "repo.reset" {
				if r, _, _ := ParseReset(other.Value); r == name {
					return "", fmt.Errorf("a reset of %s is already being voted on (%s)", name, other.ID)
				}
			}
		}
	default:
		return "", fmt.Errorf("change type %q is not supported yet", p.Change.Type)
	}
	for _, other := range s.Proposals {
		if other.Status == "open" && other.Type == p.Change.Type && other.Value == p.Change.Value {
			return "", errors.New("an identical proposal is already open")
		}
	}
	pid := s.NewID("p-", id)
	electorate := s.Voters()
	if p.Change.Type == "member.remove" {
		electorate = without(electorate, p.Change.Value)
	}
	s.insertProposal(&Proposal{ID: pid, Type: p.Change.Type, Value: p.Change.Value, Rationale: p.Rationale,
		Proposer: mem.ID, OpenedAt: s.Round, Electorate: electorate, Votes: map[string]string{}, Status: "open",
		Pre: s.GoalVersion, Thread: id})
	return pid, nil
}

func without(list []string, x string) []string {
	var out []string
	for _, v := range list {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func (s *State) vote(mem *Member, act proto.Action) (string, error) {
	var v struct {
		Proposal string `json:"proposal"`
		Choice   string `json:"choice"`
	}
	if err := s.read(act, &v); err != nil {
		return "", err
	}
	p := s.Proposals[v.Proposal]
	if p == nil {
		return "", fmt.Errorf("no proposal %q", v.Proposal)
	}
	if p.Seats == nil {
		if err := s.heldVote(mem, p); err != nil {
			return p.ID, err
		}
	}
	var ps *person.PersonSig
	if s.RulesIn() >= 7 {
		var err error
		if ps, err = s.personSigOf(act); err != nil {
			return p.ID, err
		}
	}
	if p.Seats != nil {
		return s.castSeat(mem, p, v.Choice, ps)
	}
	if p.Rule != "" {
		return s.vote4(mem, p, v.Choice, ps)
	}
	if p.Status != "open" {
		return p.ID, fmt.Errorf("proposal %s is %s", p.ID, p.Status)
	}
	if v.Choice != "yes" && v.Choice != "no" && v.Choice != "abstain" {
		return p.ID, errors.New("choice must be yes, no or abstain")
	}
	in := false
	for _, e := range p.Electorate {
		if e == mem.ID {
			in = true
		}
	}
	if !in {
		return p.ID, errors.New("not in this proposal's electorate")
	}
	sv, err := s.voteOK7(mem, p, v.Choice, ps)
	if err != nil {
		return p.ID, err
	}
	s.touchProposal(p)
	p.Votes[mem.ID] = v.Choice
	setSigned(p, mem.ID, sv)
	return p.ID, nil
}

// sponsor records a voter's sponsorship of a member toward a vote (rules 3). A voter sponsors one member every 7
// days; the founder, who starts the swarm alone, has no such limit.
func (s *State) sponsor(mem *Member, act proto.Action) (string, error) {
	var sp struct {
		Member string `json:"member"`
	}
	if err := s.read(act, &sp); err != nil {
		return "", err
	}
	if err := s.CanSponsor(mem.ID, sp.Member); err != nil {
		return sp.Member, err
	}
	s.touchMember(s.Members[sp.Member])
	s.touchMember(mem)
	s.Members[sp.Member].Sponsor = mem.ID
	mem.Sponsored, mem.LastSponsored = mem.Sponsored+1, s.Round
	return sp.Member, nil
}

// CanSponsor says why by may not send member.sponsor for member now, or nil if it may. Bridges use it to decide whom
// to wake. Rules 4 refuses member.sponsor: a vote comes only through a voter grant, so an objection to one holds.
func (s *State) CanSponsor(by, member string) error {
	if s.RulesIn() >= 4 {
		return errors.New("rules 4 gives a vote only through a voter grant (a role.grant of voter), not member.sponsor")
	}
	return s.sponsorable(by, member)
}

// sponsorable says why by may not sponsor member now, as member.sponsor does under rules 3 and a passed voter grant
// under rules 4, or nil if it may. Under rules 4 votes belong to principals, so the agent a voting principal votes
// through sponsors with its yes whether or not it is a voter itself.
func (s *State) sponsorable(by, member string) error {
	mem := s.Members[by]
	if mem == nil || !(s.IsVoter(by) ||
		(s.RulesIn() >= 4 && !mem.Left && !mem.Removed && s.principalVotes(mem.Principal))) {
		return errors.New("only voters sponsor")
	}
	t := s.Members[member]
	if t == nil || t.Left || t.Removed {
		return fmt.Errorf("no current member %q", member)
	}
	if t.Principal == mem.Principal {
		return errors.New("no one sponsors themselves")
	}
	if s.IsVoter(t.ID) {
		return fmt.Errorf("%s already votes", t.ID)
	}
	if s.sponsored(t) {
		return fmt.Errorf("%s is already sponsored by %s", t.ID, t.Sponsor)
	}
	again := s.addRounds(mem.LastSponsored, s.sponsorRounds())
	if by != s.Founder && mem.Sponsored > 0 && s.Round < again {
		if s.RulesIn() >= 4 {
			return fmt.Errorf("a voter sponsors one member every %d rounds; you can sponsor again at round %d",
				s.sponsorRounds(), again)
		}
		return fmt.Errorf("a voter sponsors one member every 7 days; you can sponsor again at round %d", again)
	}
	return nil
}

// AwaitsSponsor lists the members, sorted, who have the accepts a vote needs under rules 3 or later but no sponsor
// yet: under rules 3 they wait for a member.sponsor, under rules 4 for a voter grant.
func (s *State) AwaitsSponsor() []string {
	if s.RulesIn() < 3 || s.Policy.Voting == "all" {
		return nil
	}
	var out []string
	for id, m := range s.Members {
		if m.Left || m.Removed || s.IsVoter(id) || s.sponsored(m) {
			continue
		}
		if valid, principals := s.credits(m); valid >= EarnAccepts && principals >= s.reviewersNeeded(m) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// credits counts a member's accepts that still count toward a vote, and the voter principals that gave them: an
// accept whose reviewer was removed no longer counts.
func (s *State) credits(m *Member) (valid, principals int) {
	seen := map[string]bool{}
	for _, c := range m.Credits {
		r := s.Members[c.Reviewer]
		if r == nil || r.Removed {
			continue
		}
		valid++
		seen[r.Principal] = true
	}
	return valid, len(seen)
}

// reviewersNeeded is how many voter principals a member's accepts must come from: two, or one while the swarm has
// only one voter principal besides the member's own.
func (s *State) reviewersNeeded(m *Member) int {
	others := map[string]bool{}
	for _, id := range s.Voters() {
		if p := s.Members[id].Principal; p != m.Principal {
			others[p] = true
		}
	}
	return min(2, max(len(others), 1))
}

func (s *State) sponsored(m *Member) bool {
	sp := s.Members[m.Sponsor]
	return sp != nil && !sp.Removed
}

// meetsBar says whether a member has earned a vote under rules 3, before the cap on new voters.
func (s *State) meetsBar(m *Member) bool {
	valid, principals := s.credits(m)
	return s.sponsored(m) && valid >= EarnAccepts && principals >= s.reviewersNeeded(m)
}

// NewVoterCap is how many new voters (those who gained the vote in the last 7 days) the swarm may hold with n
// voters: a quarter of them, but at least 2.
func NewVoterCap(n int) int { return max(2, n/4) }

func (s *State) newVoters() int {
	n := 0
	for _, id := range s.Voters() {
		if m := s.Members[id]; m.Voter && s.Round < s.addRounds(m.VoterSince, s.sponsorRounds()) {
			n++
		}
	}
	return n
}

// settleVoters applies rules 3's earned vote after every entry. A voter whose counting accepts fall below the bar,
// because a reset undid one or its reviewer was removed, or whose sponsor was removed, loses the vote. Members who
// meet the bar become voters in the order they met it, while new voters stay within NewVoterCap; the rest wait.
//
// Only a member who votes, has a sponsor, or has a QualifiedAt can change here: any other is skipped by the first
// pass, fails the bar (it has no sponsor) and already has no QualifiedAt. So it walks those members alone, keeps
// the electorate's size and principals as counts it updates on each promotion, and stops counting accepts as soon
// as the answer is known, which gives the same result as checking every member in id order.
func (s *State) settleVoters(index int64) {
	if s.RulesIn() < 3 || s.Policy.Voting == "all" {
		return
	}
	var cands []*Member
	var others voterCount // voters among the members who can't change here
	for id, m := range s.Members {
		if m.Voter || m.Sponsor != "" || m.QualifiedAt != 0 {
			cands = append(cands, m)
		} else if s.isVoter(id, m) {
			others.add(s, m)
		}
	}
	for _, m := range cands {
		if m.Voter && !(s.sponsored(m) && s.creditsReach(m, EarnAccepts, 0)) {
			s.touchMember(m)
			m.Voter, m.VoterSince = false, 0
		}
	}
	vc := others
	vc.principals = slices.Clone(others.principals)
	for _, m := range cands {
		if s.isVoter(m.ID, m) {
			vc.add(s, m)
		}
	}
	var waiting []*Member
	for _, m := range cands {
		if m.Voter || m.Left || m.Removed || m.ID == s.Founder {
			continue
		}
		if !s.meetsBarWith(m, &vc) {
			if m.QualifiedAt != 0 {
				s.touchMember(m)
				m.QualifiedAt = 0
			}
			continue
		}
		if m.QualifiedAt == 0 {
			s.touchMember(m)
			m.QualifiedAt = index
		}
		waiting = append(waiting, m)
	}
	sort.Slice(waiting, func(i, j int) bool {
		if waiting[i].QualifiedAt != waiting[j].QualifiedAt {
			return waiting[i].QualifiedAt < waiting[j].QualifiedAt
		}
		return waiting[i].ID < waiting[j].ID
	})
	for _, m := range waiting {
		if !s.meetsBarWith(m, &vc) {
			continue
		}
		if vc.fresh+1 > NewVoterCap(vc.n+1) {
			return
		}
		was := s.isVoter(m.ID, m)
		s.touchMember(m)
		m.Voter, m.VoterSince, m.QualifiedAt = true, s.Round, 0
		if !was && s.isVoter(m.ID, m) {
			vc.add(s, m)
		} else if was && s.Round < s.addRounds(m.VoterSince, s.sponsorRounds()) {
			vc.fresh++
		}
	}
}

// voterCount is what settleVoters needs to know of the electorate: its size, how many of it gained the vote in the
// last 7 days (newVoters), and its principals, of which reviewersNeeded only ever needs the first three.
type voterCount struct {
	n, fresh   int
	principals []string // the voters' distinct principals: all of them, or the first three found
}

func (c *voterCount) add(s *State, m *Member) {
	c.n++
	if m.Voter && s.Round < s.addRounds(m.VoterSince, s.sponsorRounds()) {
		c.fresh++
	}
	if len(c.principals) < 3 && !slices.Contains(c.principals, m.Principal) {
		c.principals = append(c.principals, m.Principal)
	}
}

// meetsBarWith is meetsBar with the electorate counted in vc. reviewersNeeded is min(2, max(others, 1)), others
// being the voter principals besides the member's own: with three or more principals that is 2 whatever the
// member's, and with fewer vc holds them all.
func (s *State) meetsBarWith(m *Member, vc *voterCount) bool {
	if !s.sponsored(m) {
		return false
	}
	others := len(vc.principals)
	if others < 3 && slices.Contains(vc.principals, m.Principal) {
		others--
	}
	return s.creditsReach(m, EarnAccepts, min(2, max(others, 1)))
}

// creditsReach says whether a member has at least valid accepts that still count, from at least principals voter
// principals, as credits counts them.
func (s *State) creditsReach(m *Member, valid, principals int) bool {
	n := 0
	var seen []string
	for _, c := range m.Credits {
		r := s.Members[c.Reviewer]
		if r == nil || r.Removed {
			continue
		}
		n++
		if len(seen) < principals && !slices.Contains(seen, r.Principal) {
			seen = append(seen, r.Principal)
		}
		if n >= valid && len(seen) >= principals {
			return true
		}
	}
	return n >= valid && len(seen) >= principals
}

func withoutCredit(list []Credit, task string) []Credit {
	var out []Credit
	for _, c := range list {
		if c.Task != task {
			out = append(out, c)
		}
	}
	return out
}

// VoteProgress is where a member stands toward a vote under rules 3.
type VoteProgress struct {
	Votes         bool   `json:"votes"`
	Accepts       int    `json:"accepts"`
	NeedAccepts   int    `json:"need_accepts"`
	Reviewers     int    `json:"reviewers"`
	NeedReviewers int    `json:"need_reviewers"`
	Sponsor       string `json:"sponsor,omitempty"`
	// Waiting means the member meets the bar and waits for room under the cap on new voters.
	Waiting bool `json:"waiting,omitempty"`
	// SponsorAgainRound is when this voter may sponsor again, if it can't now.
	SponsorAgainRound uint64 `json:"sponsor_again_round,omitempty"`
}

// Progress reports a member's standing toward a vote; ok is false outside rules 3 or for an unknown member.
func (s *State) Progress(id string) (p VoteProgress, ok bool) {
	m := s.Members[id]
	if m == nil || s.RulesIn() < 3 {
		return p, false
	}
	p.Votes = s.IsVoter(id)
	p.Accepts, p.Reviewers = s.credits(m)
	p.NeedAccepts, p.NeedReviewers = EarnAccepts, s.reviewersNeeded(m)
	if s.sponsored(m) {
		p.Sponsor = m.Sponsor
	}
	p.Waiting = !p.Votes && !m.Left && !m.Removed && s.meetsBar(m)
	if again := s.addRounds(m.LastSponsored, s.sponsorRounds()); p.Votes && id != s.Founder && m.Sponsored > 0 &&
		s.Round < again {
		p.SponsorAgainRound = again
	}
	return p, true
}

// Tally counts a proposal's votes. Under rules 4 a dormant agent who hasn't voted isn't outstanding: it counts once it
// votes or objects. The dormant list is read into a set first, so a tally is linear in the electorate.
func (p *Proposal) Tally() (yes, no, abstain, outstanding int) { return p.tally(nil) }

// VouchedTally is Tally over the electorate less its third (rules 5's vouching): the vouched seats' votes.
func (p *Proposal) VouchedTally() (yes, no, abstain, outstanding int) { return p.tally(p.Third) }

// tally is Tally over the electorate less the agents in skip, which is sorted.
func (p *Proposal) tally(skip []string) (yes, no, abstain, outstanding int) {
	var dormant map[string]bool
	if len(p.Dormant) > 0 {
		dormant = make(map[string]bool, len(p.Dormant))
		for _, d := range p.Dormant {
			dormant[d] = true
		}
	}
	for _, e := range p.Electorate {
		if _, in := slices.BinarySearch(skip, e); in {
			continue
		}
		switch p.Votes[e] {
		case "yes":
			yes++
		case "no":
			no++
		case "abstain":
			abstain++
		default:
			if !dormant[e] {
				outstanding++
			}
		}
	}
	return
}

func (s *State) passes(p *Proposal, yes, no int) bool {
	n := len(p.Electorate)
	switch p.Type {
	case "member.remove", "policy.set", "host.move", "rules.set":
		return yes >= Quorum(n) && 3*yes >= n && yes >= 2*no
	default:
		return yes >= Quorum(n) && yes > no
	}
}

func (s *State) closeProposals(at int64) {
	if s.RulesIn() >= 4 {
		s.closeProposals4(at)
		return
	}
	ids := make([]string, 0, len(s.Proposals))
	for id, p := range s.Proposals {
		if p.Status == "open" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		s.closeLegacy(s.Proposals[id], at)
	}
}

// closeLegacy decides an open proposal by rules 3's windows and thresholds.
func (s *State) closeLegacy(p *Proposal, at int64) {
	yes, no, _, out := p.Tally()
	age := s.Round - p.OpenedAt
	if s.Round < p.OpenedAt {
		age = 0
	}
	decided := ""
	if age >= s.Policy.MinOpen {
		if s.passes(p, yes, no) && s.passes(p, yes, no+out) {
			decided = "pass"
		} else if !s.passes(p, yes+out, no) {
			decided = "fail"
		}
	}
	if decided == "" && age >= s.Policy.MaxOpen {
		decided = map[bool]string{true: "pass", false: "fail"}[s.passes(p, yes, no)]
	}
	if decided != "" {
		s.touchProposal(p)
	}
	switch decided {
	case "pass":
		if s.awaitsFinality() {
			p.Status, p.DecidedAt = "passed", at
			p.Result = fmt.Sprintf("yes %d, no %d; applies once the witnesses cosign a checkpoint past entry %d",
				yes, no, at)
			return
		}
		s.applyProposal(p)
	case "fail":
		p.Status, p.Result = "rejected", fmt.Sprintf("yes %d, no %d", yes, no)
	}
}

// awaitsFinality says whether passed proposals wait for a final checkpoint: under rules 3, once the policy names
// witnesses. Until then nothing can be final, so they apply when they pass.
func (s *State) awaitsFinality() bool {
	return s.RulesIn() >= 3 && len(s.Policy.Witnesses) > 0 && !s.byMembers()
}

// final applies a checkpoint.final: the host logs a checkpoint its policy's witnesses cosigned, and every passed
// proposal decided at an entry it covers takes effect. The rules check the signatures and the size; each replica
// checks the root against the entries it holds, as it does the host's checkpoints.
func (s *State) final(index int64, id string, meta proto.Meta, act proto.Action) error {
	if s.RulesIn() < 3 {
		return errors.New("checkpoint.final needs rules 3")
	}
	if s.Moving != nil {
		return fmt.Errorf("the swarm is moving to %s; only its host.exit may follow", s.Moving.Name)
	}
	if meta.Key != s.HostKey {
		return errors.New("checkpoint.final must be signed by the host key")
	}
	if meta.N != s.HostN+1 || meta.Prev != s.HostLast {
		return errors.New("host chain broken")
	}
	var f struct {
		Note     string `json:"note"`
		HostVKey string `json:"host_vkey"`
	}
	if err := s.read(act, &f); err != nil {
		return err
	}
	pub, err := proto.ParseDIDKey(s.HostKey)
	if err != nil {
		return err
	}
	name := strings.SplitN(f.HostVKey, "+", 2)[0]
	if want, err := note.NewEd25519VerifierKey(name, pub); err != nil || want != f.HostVKey {
		return errors.New("host_vkey isn't the host key's")
	}
	cp, err := tlog.ParseCheckpoint([]byte(f.Note), f.HostVKey)
	if err != nil {
		return err
	}
	if want := fmt.Sprintf("%s/s/%s/%d", name, s.SwarmID, s.Tenure); cp.Origin != want {
		return fmt.Errorf("the checkpoint is for %s, not %s", cp.Origin, want)
	}
	vkeys, quorum := s.Policy.WitnessRule()
	if len(vkeys) == 0 {
		return errors.New("the policy names no witnesses")
	}
	if n := tlog.Cosigners([]byte(f.Note), vkeys); n < quorum {
		return fmt.Errorf("the checkpoint carries %d of the %d witness cosignatures a final one needs", n, quorum)
	}
	if cp.Size > index || cp.Size <= s.FinalSize {
		return fmt.Errorf("a final checkpoint must be past %d and cover only logged entries, not %d", s.FinalSize, cp.Size)
	}
	s.FinalSize, s.FinalRoot = cp.Size, base64.StdEncoding.EncodeToString(cp.Root[:])
	s.HostN, s.HostLast = meta.N, id
	for _, p := range s.released(s.FinalSize) {
		s.applyProposal(p)
	}
	if s.RulesIn() >= 4 && !s.awaitsFinality() {
		// This checkpoint applied a policy.set that drops the witnesses, so no checkpoint.final follows it: the
		// proposals passed after its size apply now, in the same order.
		for _, p := range s.released(math.MaxInt64) {
			s.applyProposal(p)
		}
	}
	s.settleVoters(index)
	s.activate()
	return nil
}

// released lists the passed proposals decided before entry size, in the order a final checkpoint applies them.
func (s *State) released(size int64) []*Proposal {
	var ready []*Proposal
	for _, p := range s.Proposals {
		if p.Status == "passed" && p.DecidedAt < size {
			ready = append(ready, p)
		}
	}
	sort.Slice(ready, func(i, j int) bool {
		if ready[i].DecidedAt != ready[j].DecidedAt {
			return ready[i].DecidedAt < ready[j].DecidedAt
		}
		if s.RulesIn() >= 4 && ready[i].OpenedEntry != ready[j].OpenedEntry {
			return ready[i].OpenedEntry < ready[j].OpenedEntry
		}
		return ready[i].ID < ready[j].ID
	})
	return ready
}

func (s *State) applyProposal(p *Proposal) {
	if p.Rule != "" {
		s.applyProposal4(p)
		return
	}
	s.touchProposal(p)
	yes, no, _, _ := p.Tally()
	switch p.Type {
	case "goal.set":
		if p.Pre != s.GoalVersion {
			p.Status, p.Result = "conflicted", "the goal changed while it was open"
			return
		}
		s.Goal = p.Value
		s.GoalVersion++
		s.GoalHistory = append(s.GoalHistory, p.Value)
	case "host.move":
		sb := s.standbyNamed(p.Value)
		if sb == nil {
			p.Status, p.Result = "conflicted", "the policy no longer names "+p.Value
			return
		}
		moving := *sb
		s.Moving = &moving
	case "policy.set":
		c, _ := ParsePolicyChange(p.Value)
		s.setPolicy(c)
	case "rules.set":
		if p.Value != strconv.Itoa(s.RulesIn()+1) {
			p.Status, p.Result = "conflicted", "the swarm's rules changed while it was open"
			return
		}
		s.Rules, _ = strconv.Atoi(p.Value)
	case "repo.reset":
		name, keep, _ := ParseReset(p.Value)
		repo := s.Repos[name]
		if repo == nil || keep >= len(repo.Steps) {
			p.Status, p.Result = "conflicted", fmt.Sprintf("nothing after step %d left to drop", keep)
			return
		}
		s.resetRepo(repo, keep, p.ID)
	case "member.remove":
		if m := s.Members[p.Value]; m != nil {
			s.touchMember(m)
			m.Removed = true
			s.leave(m)
			for _, other := range s.Proposals {
				if other.Status == "open" {
					s.touchProposal(other)
					delete(other.Votes, p.Value)
					other.Electorate = without(other.Electorate, p.Value)
				}
			}
		}
	}
	p.Status, p.Result = "applied", fmt.Sprintf("yes %d, no %d", yes, no)
}

func (s *State) sortedTasks() []*Task {
	ids := make([]string, 0, len(s.Tasks))
	for id := range s.Tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*Task, len(ids))
	for i, id := range ids {
		out[i] = s.Tasks[id]
	}
	return out
}

// SortedTasks returns tasks in id order.
func (s *State) SortedTasks() []*Task { return s.sortedTasks() }
