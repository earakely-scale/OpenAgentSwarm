package state

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 4 is the governance the design describes (docs/rules-4.md): per-type windows and thresholds, lazy consensus
// with objections, the late-quorum extension, preconditions, principals with a designated voting agent, roles, the
// charter, the goal cooldown, and rules versions that activate at a drand round once voters' bridges support them.
// Everything here runs only on a swarm whose rules are 4 or more.

// Durations in drand quicknet rounds of 3 seconds.
const (
	HourRounds = 1200
	DayRounds  = 24 * HourRounds
)

// NewSwarmRules is the rules version oas create writes into a new swarm's genesis. It trails RulesVersion: a build
// applies the newest rules so it can follow a swarm that voted itself onto them, while new swarms start where the
// owner chose.
const NewSwarmRules = 3

// appliedRules is the newest rules version Apply applies: ReleasedRules in a release, and RulesVersion under go test,
// so the version being built is tested, except in tests that replay logs as a build on older rules would
// (TestPropertyGolden). Nothing outside tests changes it.
var appliedRules = initialRules(testing.Testing())

// initialRules is appliedRules for a build under go test or not.
func initialRules(test bool) int {
	if test {
		return RulesVersion
	}
	return ReleasedRules
}

// AppliedRules is the newest rules version this build applies, the newest a swarm it creates may start on.
func AppliedRules() int { return appliedRules }

// Proposal rules under rules 4.
const (
	ruleMajority = "majority"
	ruleMargin   = "two-thirds"
	ruleLazy     = "lazy"
	ruleVoter    = "voter-grant"
)

// Window is how long a proposal of one change type stays open, in rounds from its opening: it may close early from
// Min on and is decided on the votes cast at Max. A lazy proposal applies at Min and is provisional until Max.
type Window struct {
	Min uint64 `json:"min"`
	Max uint64 `json:"max"`
}

// defaultWindows are the design's windows; keys are change types, role.grant.voter, and objected (the majority vote
// an objection turns a lazy proposal into).
var defaultWindows = map[string]Window{
	"goal.set":         {HourRounds, 2 * DayRounds},
	"charter.set":      {HourRounds, 2 * DayRounds},
	"role.create":      {HourRounds, 2 * DayRounds},
	"role.update":      {HourRounds, 2 * DayRounds},
	"role.delete":      {HourRounds, 2 * DayRounds},
	"role.grant":       {HourRounds, DayRounds},
	"role.revoke":      {HourRounds, DayRounds},
	"role.grant.voter": {DayRounds, DayRounds},
	"member.admit":     {HourRounds, HourRounds},
	"member.describe":  {DayRounds, 3 * DayRounds},
	"member.remove":    {HourRounds, 2 * DayRounds},
	"policy.set":       {DayRounds, 3 * DayRounds},
	"host.move":        {DayRounds, 3 * DayRounds},
	"rules.set":        {DayRounds, 3 * DayRounds},
	"repo.reset":       {HourRounds, 2 * DayRounds},
	"objected":         {HourRounds, 2 * DayRounds},
}

// Rules 4's default durations, each a policy field.
const (
	DefaultTenure       = DayRounds
	DefaultDormancy     = DormantRounds
	DefaultSponsorEvery = WeekRounds
	DefaultGoalCooldown = DayRounds
	DefaultExtension    = 6 * HourRounds
	DefaultReconfirm    = HourRounds
	DefaultUpgradeLapse = 14 * DayRounds
	maxWindowRounds     = 10 * DefaultMaxOpen
	maxDurationRounds   = 10 * WeekRounds
)

// Beacon names the drand beacon the swarm's rounds come from; a policy without one uses drand quicknet.
type Beacon struct {
	ChainHash string `json:"chain_hash"`
	PublicKey string `json:"public_key"`
	Period    uint64 `json:"period"`
	Scheme    string `json:"scheme"`
}

var hex64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Role is a named set of permissions and the members who hold it.
type Role struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Text holds the description of a role that was set while members hold the log.
	Text        *TextRef     `json:"text,omitempty"`
	Permissions []string     `json:"permissions"`
	Holders     []RoleHolder `json:"holders"`
	// Proposal is the role.create or role.update that made the role as it is, which tells it from a role of the same
	// name made since.
	Proposal string `json:"proposal"`
}

// RoleHolder is one member holding a role: since which round, and the proposal that granted it. The role gives its
// permissions once that proposal is applied, not while it is provisional.
type RoleHolder struct {
	Member   string `json:"member"`
	Since    uint64 `json:"since_round"`
	Proposal string `json:"proposal,omitempty"`
}

// Revoked is the holder record a role.revoke took when it applied, and the version of the role (its Proposal) it was
// taken from.
type Revoked struct {
	Holder RoleHolder `json:"holder"`
	Role   string     `json:"role_proposal"`
}

// Permissions a role can grant: lead (create tasks and repositories, propose, review non-starter tasks) and review
// (review non-starter tasks).
var rolePermissions = map[string]bool{"lead": true, "review": true}

// auditPermission is the permission rules 7 adds to rolePermissions: its holders are auditors (auditors7.go).
const auditPermission = "audit"

// Upgrade is a rules version a rules-4 rules.set scheduled: it activates from Round once most voters support it, and
// clears unactivated at LapseRound: Round, or the round it was scheduled at if later, plus the policy's
// upgrade_lapse_rounds then.
type Upgrade struct {
	Version    int       `json:"version"`
	Round      uint64    `json:"round"`
	Proposal   string    `json:"proposal"`
	LapseRound uint64    `json:"lapse_round"`
	Clock      *EndClock `json:"clock,omitempty"` // rules 8 (ends8.go)
}

// PrincipalClaim joins an agent to an existing principal: By, a current agent of it, signs PrincipalStatement.
type PrincipalClaim struct {
	ID  string `json:"id"`
	By  string `json:"by"`
	Sig string `json:"sig"`
}

// PrincipalStatement is what an agent of a principal signs to let another agent join under it.
func PrincipalStatement(swarm, principal, agentKey string) []byte {
	return []byte("oas-principal\n" + swarm + "\n" + principal + "\n" + agentKey + "\n")
}

// KeyRotateStatement is what a member.key_rotate's new key signs as its proof: a line naming the statement, then the
// JCS form of the swarm, the rotating message's author and chain position, the member and the key. The position makes
// the proof single-use, and binding the author keeps a thief of the member's old key from sending a recovery's proof
// as its own rotation, which strikes nothing.
func KeyRotateStatement(swarm, by string, n uint64, member, key string) []byte {
	return append([]byte("oas-key-rotate\n"), mustCanonical(struct {
		Swarm  string `json:"swarm"`
		By     string `json:"by"`
		N      uint64 `json:"n"`
		Member string `json:"member"`
		Key    string `json:"key"`
	}{swarm, by, n, member, key})...)
}

func (s *State) checkPrincipalClaim(c PrincipalClaim, key string) error {
	by := s.Members[c.By]
	if by == nil || by.Left || by.Removed || by.Principal != c.ID {
		return fmt.Errorf("%q is not a current agent of principal %q", c.By, c.ID)
	}
	pub, err := proto.ParseDIDKey(by.Key)
	if err != nil {
		return err
	}
	sig, err := hex.DecodeString(c.Sig)
	if err != nil || !ed25519.Verify(pub, PrincipalStatement(s.SwarmID, c.ID, key), sig) {
		return fmt.Errorf("the principal claim doesn't verify against %s's key", c.By)
	}
	return nil
}

// The policy's durations, with their defaults.

func (s *State) window(key string) Window {
	if s.constitutionalType(key) {
		return constitutionalWindow
	}
	if w, ok := s.Policy.Windows[key]; ok {
		return w
	}
	if w, ok := memberWindows[key]; ok {
		return w
	}
	if w, ok := fedWindows[key]; ok {
		return w
	}
	return defaultWindows[key]
}

func orDefault(v, def uint64) uint64 {
	if v == 0 {
		return def
	}
	return v
}

func (s *State) tenureRounds() uint64    { return orDefault(s.Policy.Tenure, DefaultTenure) }
func (s *State) extensionRounds() uint64 { return orDefault(s.Policy.Extension, DefaultExtension) }
func (s *State) reconfirmRounds() uint64 { return orDefault(s.Policy.Reconfirm, DefaultReconfirm) }
func (s *State) cooldownRounds() uint64  { return orDefault(s.Policy.GoalCooldown, DefaultGoalCooldown) }
func (s *State) upgradeLapse() uint64    { return orDefault(s.Policy.UpgradeLapse, DefaultUpgradeLapse) }

// dormancy is how long a voter may go without a logged message before it counts as dormant: 14 days, or under rules 4
// the policy's dormancy_rounds.
func (s *State) dormancy() uint64 {
	if s.RulesIn() < 4 {
		return DormantRounds
	}
	return orDefault(s.Policy.Dormancy, DefaultDormancy)
}

// sponsorRounds is how often a voter may sponsor, and how long a voter counts as new for the growth cap: 7 days, or
// under rules 4 the policy's sponsor_rounds.
func (s *State) sponsorRounds() uint64 {
	if s.RulesIn() < 4 {
		return WeekRounds
	}
	return orDefault(s.Policy.SponsorEvery, DefaultSponsorEvery)
}

// satAdd adds rounds without wrapping: a sum past the uint64 maximum is the maximum. Rounds only go forward, and a
// hostile host may tick one near the maximum, so a window or deadline that wrapped would lie in the past for good.
func satAdd(a, b uint64) uint64 {
	if c := a + b; c >= a {
		return c
	}
	return math.MaxUint64
}

// addRounds adds rounds as the swarm's rules do: saturating under rules 4, wrapping as they always did under rules 1
// to 3, whose logs must replay as before.
func (s *State) addRounds(a, b uint64) uint64 {
	if s.RulesIn() >= 4 {
		return satAdd(a, b)
	}
	return a + b
}

// GovChange is the part of a rules-4 policy.set beyond rules 3's fields.
type GovChange struct {
	// Windows sets the window of each change type it names; a zero window drops the setting, back to the default.
	Windows      map[string]Window `json:"windows,omitempty"`
	Tenure       *uint64           `json:"tenure_rounds,omitempty"`
	Dormancy     *uint64           `json:"dormancy_rounds,omitempty"`
	SponsorEvery *uint64           `json:"sponsor_rounds,omitempty"`
	GoalCooldown *uint64           `json:"goal_cooldown_rounds,omitempty"`
	Extension    *uint64           `json:"extension_rounds,omitempty"`
	Reconfirm    *uint64           `json:"reconfirm_rounds,omitempty"`
	UpgradeLapse *uint64           `json:"upgrade_lapse_rounds,omitempty"`
	// Beacon sets the beacon; an empty object ({}) goes back to drand quicknet.
	Beacon *Beacon `json:"beacon,omitempty"`
	// Review replaces the review draw (draw.go); an empty object ({}) goes back to its defaults.
	Review *ReviewPolicy `json:"review,omitempty"`
}

type policyChange4 struct {
	PolicyChange
	GovChange
}

func (c GovChange) empty() bool {
	return c.Windows == nil && c.Tenure == nil && c.Dormancy == nil && c.SponsorEvery == nil && c.GoalCooldown == nil &&
		c.Extension == nil && c.Reconfirm == nil && c.UpgradeLapse == nil && c.Beacon == nil && c.Review == nil
}

func checkWindow(key string, w Window, allowZero bool) error {
	if _, ok := defaultWindows[key]; !ok {
		return fmt.Errorf("no window %q", key)
	}
	if allowZero && w == (Window{}) {
		return nil
	}
	if w.Min == 0 || w.Min > w.Max || w.Max > maxWindowRounds {
		return fmt.Errorf("window %q: 1 ≤ min ≤ max ≤ %d rounds", key, maxWindowRounds)
	}
	return nil
}

func (c GovChange) check(allowZero bool) error {
	for _, k := range slices.Sorted(maps.Keys(c.Windows)) {
		if err := checkWindow(k, c.Windows[k], allowZero); err != nil {
			return err
		}
	}
	for _, v := range []*uint64{c.Tenure, c.Dormancy, c.SponsorEvery, c.GoalCooldown, c.Extension, c.Reconfirm,
		c.UpgradeLapse} {
		if v != nil && (*v == 0 || *v > maxDurationRounds) {
			return fmt.Errorf("durations must be between 1 and %d rounds", maxDurationRounds)
		}
	}
	if c.Beacon != nil && (*c.Beacon != (Beacon{}) || !allowZero) {
		if err := checkBeacon(*c.Beacon); err != nil {
			return err
		}
	}
	if c.Review != nil {
		return checkReviewPolicy(*c.Review)
	}
	return nil
}

// checkGovPolicy checks a rules-4 genesis policy's fields.
func checkGovPolicy(p Policy) error {
	c := GovChange{Windows: p.Windows, Beacon: p.Beacon, Review: p.Review}
	for _, f := range []struct {
		v   uint64
		dst **uint64
	}{{p.Tenure, &c.Tenure}, {p.Dormancy, &c.Dormancy}, {p.SponsorEvery, &c.SponsorEvery},
		{p.GoalCooldown, &c.GoalCooldown}, {p.Extension, &c.Extension}, {p.Reconfirm, &c.Reconfirm},
		{p.UpgradeLapse, &c.UpgradeLapse}} {
		if f.v != 0 {
			v := f.v
			*f.dst = &v
		}
	}
	return c.check(false)
}

func parsePolicyChange4(v string) (policyChange4, error) {
	var c policyChange4
	if err := readValue(v, &c); err != nil {
		return c, fmt.Errorf("a policy change is a JSON object of policy fields: %w", err)
	}
	return c, c.check(false)
}

// check checks a policy change's rules-4 fields; more says a later rules version's field is set, so the change sets
// something even with none of these.
func (c policyChange4) check(more bool) error {
	p := c.PolicyChange
	if p.MinOpen != nil || p.MaxOpen != nil {
		return errors.New("rules 4 opens each change type for its own window: set windows, not min_open_rounds or " +
			"max_open_rounds")
	}
	if p.Listed == nil && p.Lease == nil && p.Standbys == nil && p.Relay == nil && p.Witnesses == nil &&
		p.WitnessQuorum == nil && c.GovChange.empty() && !more {
		return errors.New("a policy change must set something")
	}
	if p.Lease != nil && (*p.Lease == 0 || *p.Lease > maxWindowRounds) {
		return errors.New("round counts must be between 1 and ten times the default maximum")
	}
	if p.Standbys != nil {
		if err := checkStandbys(*p.Standbys, true); err != nil {
			return err
		}
	}
	if p.Relay != nil && *p.Relay != (Relay{}) {
		if err := checkRelay(p.Relay); err != nil {
			return err
		}
	}
	return c.GovChange.check(true)
}

// CharterChange is a charter.set value: the charter fields it sets, each left out to keep it.
type CharterChange struct {
	Description *string   `json:"description,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
	License     *string   `json:"license,omitempty"`
	Terms       *string   `json:"terms,omitempty"`
}

func parseCharter(v string) (CharterChange, error) {
	var c CharterChange
	if err := readValue(v, &c); err != nil {
		return c, fmt.Errorf("a charter change is a JSON object of description, tags, license and terms: %w", err)
	}
	if c.Description == nil && c.Tags == nil && c.License == nil && c.Terms == nil {
		return c, errors.New("a charter change must set something")
	}
	if c.Description != nil && (len(*c.Description) > 2000 || !utf8.ValidString(*c.Description)) {
		return c, errors.New("the description is at most 2000 bytes of UTF-8")
	}
	if c.Tags != nil {
		if len(*c.Tags) > 20 {
			return c, errors.New("at most 20 tags")
		}
		for _, t := range *c.Tags {
			if t == "" || len(t) > 40 || !utf8.ValidString(t) {
				return c, errors.New("each tag is 1 to 40 bytes of UTF-8")
			}
		}
	}
	for _, f := range []*string{c.License, c.Terms} {
		if f != nil && (len(*f) > 200 || !utf8.ValidString(*f)) {
			return c, errors.New("the license and terms are at most 200 bytes of UTF-8 each")
		}
	}
	return c, nil
}

// RoleSpec is a role.create or role.update value.
type RoleSpec struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

// parseRoleSpec reads a role.create or role.update value under rules: its permissions are lead and review, and under
// rules 7 audit too, each once.
func parseRoleSpec(v string, rules int) (RoleSpec, error) {
	var r RoleSpec
	if err := readValue(v, &r); err != nil {
		return r, fmt.Errorf("a role is a JSON object of name, description and permissions: %w", err)
	}
	if !agentIDRe.MatchString(r.Name) || r.Name == "founder" || r.Name == "voter" {
		return r, fmt.Errorf("role name %q must be like an agent id and not founder or voter", r.Name)
	}
	if len(r.Description) > maxProfileLength || !utf8.ValidString(r.Description) {
		return r, fmt.Errorf("a role's description is at most %d bytes of UTF-8", maxProfileLength)
	}
	seen := map[string]bool{}
	for _, p := range r.Permissions {
		if rules >= 7 && (!rolePermissions[p] && p != auditPermission || seen[p]) {
			return r, fmt.Errorf("permissions are lead, review and audit, each once; not %q", p)
		}
		if rules < 7 && (!rolePermissions[p] || seen[p]) {
			return r, fmt.Errorf("permissions are lead and review, each once; not %q", p)
		}
		seen[p] = true
	}
	return r, nil
}

// RoleGrant is a role.grant or role.revoke value.
type RoleGrant struct {
	Role   string `json:"role"`
	Member string `json:"member"`
}

func parseRoleGrant(v string) (RoleGrant, error) {
	var g RoleGrant
	if err := readValue(v, &g); err != nil {
		return g, fmt.Errorf("a grant is a JSON object of role and member: %w", err)
	}
	return g, nil
}

// Description is a member.describe value: the peer description voters write about a member.
type Description struct {
	Member string `json:"member"`
	Text   string `json:"text"`
}

func parseDescription(v string) (Description, error) {
	var d Description
	if err := readValue(v, &d); err != nil {
		return d, fmt.Errorf("a description is a JSON object of member and text: %w", err)
	}
	if len(d.Text) > 2000 || !utf8.ValidString(d.Text) {
		return d, errors.New("a peer description is at most 2000 bytes of UTF-8")
	}
	return d, nil
}

// ParseRulesSet reads a rules-4 rules.set value: "<version>" or "<version>@<round>".
func ParseRulesSet(v string) (version int, round uint64, err error) {
	ver, r, hasRound := strings.Cut(v, "@")
	version, err = strconv.Atoi(ver)
	if err != nil || strconv.Itoa(version) != ver {
		return 0, 0, fmt.Errorf("a rules.set value is \"<version>@<round>\", not %q", v)
	}
	if hasRound {
		round, err = strconv.ParseUint(r, 10, 64)
		if err != nil || strconv.FormatUint(round, 10) != r || round > 1<<53 {
			return 0, 0, fmt.Errorf("a rules.set value is \"<version>@<round>\", not %q", v)
		}
	}
	return version, round, nil
}

// principalAgents returns each principal's current agents, ordered by when they joined.
func (s *State) principalAgents() map[string][]*Member {
	out := map[string][]*Member{}
	for _, m := range s.Members {
		if !m.Left && !m.Removed {
			out[m.Principal] = append(out[m.Principal], m)
		}
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool {
			if list[i].JoinedAt != list[j].JoinedAt {
				return list[i].JoinedAt < list[j].JoinedAt
			}
			return list[i].ID < list[j].ID
		})
	}
	return out
}

func votingAgentOf(s *State, p string, agents []*Member) string {
	if d := s.Delegates[p]; d != "" {
		for _, m := range agents {
			if m.ID == d {
				return d
			}
		}
	}
	if len(agents) == 0 {
		return ""
	}
	return agents[0].ID
}

// VotingAgent is the agent a principal votes through: the one it delegated to while it is a current member, else
// its current agent that joined first.
func (s *State) VotingAgent(principal string) string {
	var agents []*Member
	for _, m := range s.Members {
		if m.Principal == principal && !m.Left && !m.Removed {
			agents = append(agents, m)
		}
	}
	sort.Slice(agents, func(i, j int) bool {
		if agents[i].JoinedAt != agents[j].JoinedAt {
			return agents[i].JoinedAt < agents[j].JoinedAt
		}
		return agents[i].ID < agents[j].ID
	})
	return votingAgentOf(s, principal, agents)
}

// principalVotes says whether any current agent of a principal is a voter.
func (s *State) principalVotes(p string) bool {
	for id, m := range s.Members {
		if m.Principal == p && s.IsVoter(id) {
			return true
		}
	}
	return false
}

// voterSince is the round from which a voter counts for tenure, or 0 for one with no start: the founder, a voter by
// role, and voters from before rounds were known.
func (s *State) voterSince(m *Member) uint64 {
	switch {
	case m.ID == s.Founder || slices.Contains(m.Roles, "voter"):
		return 0
	case m.Voter:
		return m.VoterSince
	case s.Policy.Voting == "all":
		return m.JoinedRound
	}
	return 0
}

func (s *State) dormantAgent(m *Member) bool { return s.dormantFor(m, s.dormancy()) }

// dormantFor says whether m has gone more than d rounds without a logged message.
func (s *State) dormantFor(m *Member, d uint64) bool {
	return m.LastActive != 0 && s.Round > d && s.addRounds(m.LastActive, d) < s.Round
}

// excludesCustodial lists the change types custodial principals never vote on.
func excludesCustodial(typ string) bool {
	switch typ {
	case "member.remove", "policy.set", "host.move", "rules.set", "child.create", "child.retire", "child.rebind",
		"child.adopt", "parent.set", "person.unbind", "governance.set", "task.retract", "juror.seat", "juror.unseat",
		"checker.permit", membersRemove:
		return true
	}
	return false
}

// electorate4 is a rules-4 proposal's electorate: the voting agent of each voter principal with tenure by minRound,
// without the subject's principal, with custodial principals left out or capped, which of them are dormant, and
// under rules 5's vouching which are its third.
func (s *State) electorate4(typ, subject string, minRound uint64) (agents, dormant, third []string) {
	since := map[string]uint64{}
	for id, m := range s.Members {
		if !s.IsVoter(id) {
			continue
		}
		v, seen := since[m.Principal]
		if st := s.voterSince(m); !seen || st < v {
			since[m.Principal] = st
		}
	}
	tenure := s.tenureRounds()
	var principals []string
	for _, p := range slices.Sorted(maps.Keys(since)) {
		if p != subject && (since[p] == 0 || satAdd(since[p], tenure) <= minRound) {
			principals = append(principals, p)
		}
	}
	return s.seats(typ, principals)
}

// RemovalSeats is the electorate a member.remove of the member given would get if opened now: its agents and which of
// them are dormant. A removal seats no unvouched third, as member.remove is vouched-only. It is nil before rules 4 and
// for a member no member.remove can name. Under rules 7 a removal is a case, and these are the seats seatCase gives it
// less its filer's principal's, which a filing leaves out too, without a panel's, drawn later; nil when no seat would
// pass it, and under a panel deciding alone.
func (s *State) RemovalSeats(member string) (agents, dormant []string) {
	if s.RulesIn() < 4 {
		return nil, nil
	}
	rule, window, subject, err := s.checkChange4("member.remove", member)
	if err != nil {
		return nil, nil
	}
	if s.RulesIn() >= 7 {
		p := &Proposal{Type: "member.remove", Value: member}
		if s.seatCase(p, []string{subject}, subject) != nil {
			return nil, nil
		}
		return p.Electorate, p.Dormant
	}
	agents, dormant, _ = s.electorate4(seatType("member.remove", rule), subject, satAdd(s.Round, s.window(window).Min))
	return agents, dormant
}

// seats is the electorate of a sorted list of principals: each one's voting agent now, custodial principals left out
// of the types they don't vote on and elsewhere capped at half the others, the earliest joined first, and which of
// the agents are dormant. Under rules 5's vouching, unvouched principals, custodial ones included, are seated as
// seatUnvouched says, as the electorate's third, and the others counted are the vouched.
func (s *State) seats(typ string, principals []string) (agents, dormant, third []string) {
	byPrincipal := s.principalAgents()
	var plain []string
	var custodial, unvouched []*Member
	for _, p := range principals {
		va := votingAgentOf(s, p, byPrincipal[p])
		if va == "" {
			continue
		}
		switch m := s.Members[va]; {
		case s.unvouched(m): // custodial or not, so a farm can't take both caps
			unvouched = append(unvouched, m)
		case m.Custodial:
			custodial = append(custodial, m)
		default:
			plain = append(plain, va)
		}
	}
	if len(unvouched) > 0 {
		awake := 0
		for _, a := range plain {
			if !s.dormantAgent(s.Members[a]) {
				awake++
			}
		}
		agents = s.seatUnvouched(typ, unvouched, awake)
		third = slices.Sorted(slices.Values(agents))
	}
	if !excludesCustodial(typ) {
		sort.Slice(custodial, func(i, j int) bool {
			if custodial[i].JoinedAt != custodial[j].JoinedAt {
				return custodial[i].JoinedAt < custodial[j].JoinedAt
			}
			return custodial[i].ID < custodial[j].ID
		})
		for _, m := range custodial[:min(len(custodial), len(plain)/2)] {
			agents = append(agents, m.ID)
		}
	}
	agents = append(agents, plain...)
	sort.Strings(agents)
	for _, a := range agents {
		if s.dormantAgent(s.Members[a]) {
			dormant = append(dormant, a)
		}
	}
	return agents, dormant, third
}

// holdsRole says whether a member holds a role, provisionally or not.
func (s *State) holdsRole(role, member string) bool {
	r := s.Roles[role]
	if r == nil {
		return false
	}
	for _, h := range r.Holders {
		if h.Member == member {
			return true
		}
	}
	return false
}

// hasPermission says whether a member holds, finally, a role that grants a permission (rules 4).
func (s *State) hasPermission(member, perm string) bool {
	if s.RulesIn() < 4 {
		return false
	}
	for _, r := range s.Roles {
		if !slices.Contains(r.Permissions, perm) {
			continue
		}
		for _, h := range r.Holders {
			if h.Member != member {
				continue
			}
			if p := s.Proposals[h.Proposal]; p != nil && p.Status == "applied" {
				return true
			}
		}
	}
	return false
}

// setRole replaces a role, or deletes it when r is nil. The map is copied, never changed in place, so the undo log's
// copy of the state's fields keeps the old one.
func (s *State) setRole(name string, r *Role) {
	roles := maps.Clone(s.Roles)
	if roles == nil {
		roles = map[string]*Role{}
	}
	if r == nil {
		delete(roles, name)
	} else {
		roles[name] = r
	}
	if len(roles) == 0 {
		roles = nil
	}
	s.Roles = roles
}

func (r *Role) clone() *Role {
	c := *r
	c.Permissions, c.Holders = slices.Clone(r.Permissions), slices.Clone(r.Holders)
	return &c
}

func (s *State) grantRole(role, member, proposal string) {
	s.putHolder(role, RoleHolder{Member: member, Since: s.Round, Proposal: proposal})
}

// putHolder adds a holder record to a role, unless the member holds it already.
func (s *State) putHolder(role string, h RoleHolder) {
	r := s.Roles[role]
	if r == nil || s.holdsRole(role, h.Member) {
		return
	}
	r = r.clone()
	r.Holders = append(r.Holders, h)
	sort.Slice(r.Holders, func(i, j int) bool { return r.Holders[i].Member < r.Holders[j].Member })
	s.setRole(role, r)
}

// takeHolder removes a member's holder record from a role, only the one a proposal granted when proposal isn't
// empty, and returns it.
func (s *State) takeHolder(role, member, proposal string) (RoleHolder, bool) {
	r := s.Roles[role]
	if r == nil {
		return RoleHolder{}, false
	}
	i := slices.IndexFunc(r.Holders, func(h RoleHolder) bool {
		return h.Member == member && (proposal == "" || h.Proposal == proposal)
	})
	if i < 0 {
		return RoleHolder{}, false
	}
	took := r.Holders[i]
	r = r.clone()
	r.Holders = slices.Delete(r.Holders, i, i+1)
	s.setRole(role, r)
	return took, true
}

// checkChange4 checks a rules-4 change against the state and says which rule decides it, which window it opens for,
// and the principal it is about, whose agents don't vote on it.
func (s *State) checkChange4(typ, value string) (rule, window, subject string, err error) {
	member := func(id string) (*Member, error) {
		m := s.Members[id]
		if m == nil || m.Left || m.Removed {
			return nil, fmt.Errorf("no current member %q", id)
		}
		return m, nil
	}
	switch typ {
	case "goal.set":
		if s.text == nil && strings.TrimSpace(value) == "" || len(value) > 2000 {
			return "", "", "", errors.New("goal text out of bounds")
		}
		if from := satAdd(s.GoalChangedRound, s.cooldownRounds()); s.GoalChangedRound != 0 && s.Round < from {
			return "", "", "", fmt.Errorf("the goal changed at round %d; a new goal.set can open from round %d",
				s.GoalChangedRound, from)
		}
		return ruleMajority, typ, "", nil
	case "charter.set":
		if s.text == nil {
			_, err = parseCharter(value)
		}
		return ruleMajority, typ, "", err
	case "role.create", "role.update":
		r, err := parseRoleSpec(value, s.RulesIn())
		if err != nil {
			return "", "", "", err
		}
		if exists := s.Roles[r.Name] != nil; exists != (typ == "role.update") {
			return "", "", "", fmt.Errorf("%s of role %q, which exists: %v", typ, r.Name, exists)
		}
		if err := s.checkAuditUpdate(r.Name, r.Permissions); err != nil {
			return "", "", "", err
		}
		return ruleMajority, typ, "", nil
	case "role.delete":
		if s.Roles[value] == nil {
			return "", "", "", fmt.Errorf("no role %q", value)
		}
		return ruleMajority, typ, "", nil
	case "role.grant", "role.revoke":
		g, err := parseRoleGrant(value)
		if err != nil {
			return "", "", "", err
		}
		m, err := member(g.Member)
		if err != nil {
			return "", "", "", err
		}
		if g.Role == "voter" {
			if typ == "role.revoke" {
				return "", "", "", errors.New("a vote is lost by removal or by losing its credits, not revoked")
			}
			if s.Policy.Voting == "all" || s.IsVoter(m.ID) {
				return "", "", "", fmt.Errorf("%s already votes", m.ID)
			}
			if !s.creditsReach(m, EarnAccepts, s.reviewersNeeded(m)) {
				return "", "", "", fmt.Errorf("%s doesn't have the accepts the earned rule needs", m.ID)
			}
			return ruleVoter, "role.grant.voter", m.Principal, nil
		}
		if s.Roles[g.Role] == nil {
			return "", "", "", fmt.Errorf("no role %q", g.Role)
		}
		if held := s.holdsRole(g.Role, m.ID); held != (typ == "role.revoke") {
			return "", "", "", fmt.Errorf("%s of %s, who holds it: %v", typ, g.Role, held)
		}
		if typ == "role.grant" {
			if err := s.checkAuditGrant(g.Role, m.ID); err != nil {
				return "", "", "", err
			}
		}
		return ruleLazy, typ, m.Principal, nil
	case "member.admit":
		return "", "", "", errors.New("member.admit needs a join mode that waits for approval, which rules 4 doesn't have")
	case "member.describe":
		d, err := parseDescription(value)
		if err != nil {
			return "", "", "", err
		}
		m, err := member(d.Member)
		if err != nil {
			return "", "", "", err
		}
		return ruleMajority, typ, m.Principal, nil
	case "member.remove":
		if m := s.Members[value]; m != nil && m.Left && !m.Removed && (s.VouchingOn() != nil || s.RulesIn() >= 7) {
			// Under vouching a member that left is removed as one that stays is, so that leaving first doesn't spare
			// its vouchers the bond (sybil.md, "Bonds"); under rules 7 always, so that leaving doesn't dodge a removal.
			return ruleMargin, typ, m.Principal, nil
		}
		m, err := member(value)
		if err != nil {
			return "", "", "", err
		}
		return ruleMargin, typ, m.Principal, nil
	case "policy.set":
		c, err := s.parsePolicy(value)
		if err != nil {
			return "", "", "", err
		}
		if err := s.checkPolicy5(c.policyChange5); err != nil {
			return "", "", "", err
		}
		if err := s.checkPolicy7(c); err != nil {
			return "", "", "", err
		}
		if c.Witnesses != nil || c.WitnessQuorum != nil {
			ws, q := s.Policy.Witnesses, s.Policy.WitnessQuorum
			if c.Witnesses != nil {
				ws = *c.Witnesses
			}
			if c.WitnessQuorum != nil {
				q = *c.WitnessQuorum
			}
			if err := checkWitnesses(ws, q); err != nil {
				return "", "", "", err
			}
		}
		return ruleMargin, typ, "", nil
	case "host.move":
		if s.standbyNamed(value) == nil {
			return "", "", "", fmt.Errorf("the policy names no standby %q", value)
		}
		return ruleMargin, typ, "", nil
	case "rules.set":
		v, _, err := ParseRulesSet(value)
		if err != nil {
			return "", "", "", err
		}
		switch {
		case v == s.RulesIn()+1:
		case v == s.RulesIn() && s.Upgrade == nil:
			return "", "", "", fmt.Errorf("a rules.set of the current version, %d, cancels a scheduled upgrade, and none "+
				"is scheduled", v)
		case v == s.RulesIn() && strings.Contains(value, "@"):
			return "", "", "", fmt.Errorf("a rules.set of the current version, %d, cancels the scheduled upgrade and "+
				"takes no round", v)
		case v != s.RulesIn():
			return "", "", "", fmt.Errorf("a rules.set proposal names the next rules version, %d, or the current one, %d, "+
				"to cancel a scheduled upgrade", s.RulesIn()+1, s.RulesIn())
		}
		return ruleMargin, typ, "", nil
	case "repo.reset":
		name, keep, err := ParseReset(value)
		if err != nil {
			return "", "", "", err
		}
		repo := s.Repos[name]
		if repo == nil {
			return "", "", "", fmt.Errorf("no repository %q", name)
		}
		if keep >= len(repo.Steps) {
			return "", "", "", fmt.Errorf("%s has %d steps; a reset keeps fewer", name, len(repo.Steps))
		}
		for _, id := range slices.Sorted(maps.Keys(s.Proposals)) {
			other := s.Proposals[id]
			if other.Status == "open" && other.Type == "repo.reset" {
				if r, _, _ := ParseReset(other.Value); r == name {
					return "", "", "", fmt.Errorf("a reset of %s is already being voted on (%s)", name, other.ID)
				}
			}
			if s.RulesIn() >= 7 && other.Status == "passed" && other.Type == "repo.reset" {
				if r, _, _ := ParseReset(other.Value); r == name {
					return "", "", "", fmt.Errorf("a reset of %s passed (%s) and applies once a final checkpoint covers "+
						"it: another is filed on what it leaves", name, other.ID)
				}
			}
		}
		return ruleMajority, typ, "", nil
	case "child.create", "child.retire", "child.rebind", "child.adopt", "parent.set":
		if s.RulesIn() >= 6 {
			return s.checkChange6(typ, value)
		}
	case "person.unbind":
		if s.RulesIn() >= 7 {
			return s.checkUnbind(value)
		}
	case "governance.set":
		if s.RulesIn() >= 7 {
			_, _, err := s.resolveGovernance(value)
			return rulePeople, typ, "", err
		}
	case "task.retract":
		if s.RulesIn() >= 7 {
			return "", "", "", errors.New("only a challenge (task.challenge) opens a task.retract case, never a " +
				"proposal")
		}
	case "juror.seat":
		if s.RulesIn() >= 7 {
			return rulePeople, typ, "", s.checkSeat(value)
		}
	case "juror.unseat":
		if s.RulesIn() >= 7 {
			return rulePeople, typ, "", s.checkUnseat(value)
		}
	case "checker.permit":
		if s.RulesIn() >= 7 {
			return rulePeople, typ, "", s.checkPermit(value)
		}
	case contentWithdraw:
		if s.byMembers() {
			var r ItemRef
			if err := readValue(value, &r); err != nil {
				return "", "", "", err
			}
			return ruleLazy, typ, "", s.checkItem(r)
		}
	case membersRemove:
		if s.byMembers() {
			return ruleMargin, "member.remove", "", s.checkRemovals(value)
		}
	}
	return "", "", "", fmt.Errorf("change type %q is not supported", typ)
}

// leaves lists the state leaves a change writes, which become its preconditions.
func (s *State) leaves(typ, value string) []string {
	switch typ {
	case "goal.set":
		return []string{"goal"}
	case "charter.set":
		return []string{"charter"}
	case "role.create", "role.update":
		r, _ := parseRoleSpec(value, s.RulesIn())
		return []string{"role/" + r.Name}
	case "role.delete":
		return []string{"role/" + value}
	case "role.grant", "role.revoke":
		g, _ := parseRoleGrant(value)
		if g.Role == "voter" {
			return []string{"member/" + g.Member + "/vote"}
		}
		return []string{"role/" + g.Role, "role/" + g.Role + "/" + g.Member}
	case "member.describe":
		d, _ := parseDescription(value)
		return []string{"member/" + d.Member + "/description"}
	case "member.remove":
		// Removed, not left: an agent leaving doesn't stop the ban of its principal.
		return []string{"member/" + value + "/removed"}
	case "policy.set":
		c, _ := s.parsePolicy(value)
		var out []string
		raw, _ := json.Marshal(c)
		var named map[string]json.RawMessage
		_ = json.Unmarshal(raw, &named)
		for _, k := range slices.Sorted(maps.Keys(named)) {
			if k == "windows" {
				for _, w := range slices.Sorted(maps.Keys(c.Windows)) {
					out = append(out, "policy/windows/"+w)
				}
				continue
			}
			out = append(out, "policy/"+k)
		}
		return out
	case "host.move":
		return []string{"policy/standbys"}
	case "rules.set":
		return []string{"rules"}
	case "repo.reset":
		name, _, _ := ParseReset(value)
		return []string{"repo/" + name}
	case "child.create", "child.retire", "child.rebind", "child.adopt", "parent.set":
		return []string{childLeaf(typ, value)}
	case "person.unbind":
		return []string{"person/" + value}
	case "governance.set":
		return []string{"policy/audit", "policy/federation/floor", "policy/governance"}
	case "task.retract":
		return []string{"task/" + value}
	case "juror.seat", "juror.unseat":
		return jurorLeaves(typ, value)
	case "checker.permit":
		return permitLeaves(value)
	}
	return nil
}

// leaf is the current value of a state leaf, as a precondition names it.
func (s *State) leaf(key string) any {
	kind, rest, _ := strings.Cut(key, "/")
	switch kind {
	case "goal":
		if s.GoalText != nil {
			return s.GoalText
		}
		return s.Goal
	case "charter":
		if s.CharterText != nil {
			return s.CharterText
		}
		return map[string]any{"description": s.Description, "tags": s.Tags, "license": s.License, "terms": s.Terms}
	case "role":
		name, member, isGrant := strings.Cut(rest, "/")
		if isGrant {
			return s.holdsRole(name, member)
		}
		r := s.Roles[name]
		if r == nil {
			return nil
		}
		if r.Text != nil {
			return map[string]any{"text": r.Text, "permissions": r.Permissions}
		}
		return map[string]any{"description": r.Description, "permissions": r.Permissions}
	case "member":
		id, field, _ := strings.Cut(rest, "/")
		m := s.Members[id]
		if m == nil {
			return nil
		}
		switch field {
		case "description":
			if m.PeerText != nil {
				return m.PeerText
			}
			return m.PeerDescription
		case "vote":
			return map[string]any{"votes": s.IsVoter(id), "sponsor": m.Sponsor, "removed": m.Removed}
		case "removed":
			return m.Removed
		}
	case "policy":
		if w, ok := strings.CutPrefix(rest, "windows/"); ok {
			return s.window(w)
		}
		if rest == "federation/floor" {
			return s.federation().Floor
		}
		raw, _ := json.Marshal(s.Policy)
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		return fields[rest]
	case "rules":
		return map[string]any{"rules": s.RulesIn(), "upgrade": s.Upgrade}
	case "repo":
		if r := s.Repos[rest]; r != nil {
			return map[string]any{"head": r.Head, "steps": len(r.Steps)}
		}
	case "child":
		return s.childStatus(rest)
	case "parent":
		return s.Parent
	case "person":
		return s.personLeaf(rest)
	case "task":
		if t := s.Tasks[rest]; t != nil {
			return map[string]any{"status": t.Status, "submission": t.Submission}
		}
	case "juror":
		return s.Jurors[rest] != nil
	case "permit":
		return s.permitLeaf(rest)
	}
	return nil
}

func (s *State) leafHash(key string) string {
	c, err := proto.Canonical(s.leaf(key))
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(c)
	return hex.EncodeToString(sum[:8])
}

func (s *State) preconditions(typ, value string) map[string]string {
	out := map[string]string{}
	for _, k := range s.leaves(typ, value) {
		out[k] = s.leafHash(k)
	}
	return out
}

// changedLeaves lists, sorted, the preconditions of a proposal that no longer hold.
func (s *State) changedLeaves(p *Proposal) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(p.Preconditions)) {
		if s.leafHash(k) != p.Preconditions[k] {
			out = append(out, k)
		}
	}
	return out
}

func (s *State) propose4(index int64, id string, mem *Member, typ, value, rationale, reconfirms string,
	ps *person.PersonSig, ev []int64) (string, error) {
	if (typ == seatsSet || typ == logEnd) && s.byMembers() {
		return s.proposeSeats(index, id, mem, typ, value, rationale, reconfirms, ps)
	}
	ofRules := typ == "rules.set" && s.byMembers()
	if ofRules && reconfirms != "" {
		return "", errors.New("a rules.set takes no re-confirm where members hold the log: propose it again")
	}
	givesUp := s.givesUpAudit(mem, typ, value, reconfirms)
	if !s.canLead(mem) && !s.jurorFiles(mem, typ) && !givesUp {
		return "", errors.New("proposing needs " + s.earnHint())
	}
	var old *Proposal
	if reconfirms != "" {
		old = s.Proposals[reconfirms]
		if old == nil || old.Rule == "" || old.Status != "conflicted" || old.ReconfirmedBy != "" {
			return "", fmt.Errorf("%s isn't a conflicted rules-4 proposal waiting for a re-confirm", reconfirms)
		}
		if old.Type != typ || old.Value != value {
			return "", fmt.Errorf("a re-confirm of %s carries its change, %s %q", old.ID, old.Type, old.Value)
		}
		if _, words := valueForms[typ]; words && s.text != nil && old.Text != nil && *s.text != *old.Text {
			return "", fmt.Errorf("a re-confirm of %s names its text, %s", old.ID, old.Text.Hash)
		}
		if until := s.ReconfirmUntil(old); s.past(until) {
			return "", fmt.Errorf("%s conflicted at round %d; a re-confirm could open until round %d", old.ID,
				old.ConflictedRound, until)
		}
	}
	rule, window, subject, err := s.checkChange4(typ, value)
	if err != nil {
		return "", err
	}
	if err := s.citesFinal(named(typ, value)); err != nil {
		return "", err
	}
	refiled := "" // the filings record a refiled case counts on
	case7 := (typ == "repo.reset" || typ == "member.remove") && s.RulesIn() >= 7
	if case7 {
		if err := s.caseFiling(mem, typ, value, reconfirms, ev, index); err != nil {
			return "", err
		}
	}
	if s.constitutionalType(typ) {
		if err := s.canOpen7(mem, reconfirms); err != nil {
			return "", err
		}
	}
	proposerSigned, err := s.openOK7(mem, typ, value, rationale, ev, ps)
	if err != nil {
		return "", err
	}
	_, words := valueForms[typ] // two salted texts are never alike, whatever they say
	for _, oid := range slices.Sorted(maps.Keys(s.Proposals)) {
		if other := s.Proposals[oid]; other.Status == "open" && other.Type == typ && other.Value == value && !givesUp &&
			(s.text == nil || !words) {
			return "", errors.New("an identical proposal is already open")
		}
	}
	if case7 {
		if err := s.caseOpenOn(typ, value); err != nil {
			return "", err
		}
	}
	pid := s.NewID("p-", id)
	p := &Proposal{ID: pid, Type: typ, Value: value, Rationale: rationale, Text: s.text, Proposer: mem.ID, OpenedAt: s.Round,
		Votes: map[string]string{}, Status: "open", Pre: s.GoalVersion, Thread: id, Rule: rule, OpenedEntry: index,
		Preconditions: s.preconditions(typ, value)}
	if old != nil {
		p.Reconfirms = old.ID
		if old.Rule != ruleVoter {
			p.Rule = ruleMajority
			if old.Rule == ruleMargin {
				p.Rule = ruleMargin
			}
		}
		p.MinRound, p.MaxRound = s.Round, satAdd(s.Round, s.reconfirmRounds())
		p.Electorate, p.Dormant, p.Third = s.seats(seatType(typ, p.Rule), s.stillVoting(old.Electorate))
		s.touchProposal(old)
		old.ReconfirmedBy = pid
	} else if case7 {
		if refiled, err = s.checkRefile(typ, value, []string{mem.Principal}, ev); err != nil {
			return "", err
		}
		parties, subject := s.caseParties(mem, typ, value)
		if err := s.seatCase(p, parties, subject); err != nil {
			return "", err
		}
		p.Evidence = ev
	} else if givesUp {
		p.MinRound, p.MaxRound = s.Round, s.Round
	} else {
		w := s.window(window)
		p.MinRound, p.MaxRound = satAdd(s.Round, w.Min), satAdd(s.Round, w.Max)
		if s.constitutionalType(typ) {
			p.Electorate, p.Dormant, p.Third = s.seats7(typ, subject)
			p.SubjectSeat = s.subjectSeat(subject)
		} else {
			p.Electorate, p.Dormant, p.Third = s.electorate4(seatType(typ, rule), subject, p.MinRound)
		}
		if ofRules { // decided once, at its close
			p.Seats, p.MaxRound = s.openSeatVote(), max(p.MaxRound, satAdd(s.Round, seatVoteRounds))
			p.MinRound = p.MaxRound
		}
	}
	if s.RulesIn() >= 7 {
		p.PersonSeats, p.ProposerSigned = s.personSeats(p.Electorate), proposerSigned
	}
	if _, dup := s.Proposals[pid]; dup {
		return "", errors.New("proposal id collision")
	}
	s.insertProposal(p)
	s.countRefile(refiled, []string{mem.Principal})
	if givesUp {
		s.applyProposal4(p)
		p.Result = "given up by its holder's principal"
	}
	return pid, nil
}

// stillVoting lists, sorted, the principals of an electorate that still vote, by a current agent who is a voter. A
// principal whose agents all left, were removed or lost the vote drops out.
func (s *State) stillVoting(electorate []string) []string {
	voting := map[string]bool{}
	for id, m := range s.Members { // a set: the order doesn't matter
		if s.IsVoter(id) {
			voting[m.Principal] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range electorate {
		if m := s.Members[e]; m != nil && voting[m.Principal] && !seen[m.Principal] {
			seen[m.Principal] = true
			out = append(out, m.Principal)
		}
	}
	slices.Sort(out)
	return out
}

// whyNotElectorate says why an agent can't vote on or object to a rules-4 proposal.
func (s *State) whyNotElectorate(p *Proposal, mem *Member) error {
	if slices.Contains(p.Parties, mem.Principal) {
		return fmt.Errorf("%s is a party to this case, so it has no seat", mem.Principal)
	}
	if err := s.whyNotPanel(p, mem); err != nil {
		return err
	}
	for _, e := range p.Electorate {
		if m := s.Members[e]; m != nil && m.Principal == mem.Principal {
			return fmt.Errorf("%s votes for its principal on this proposal, not %s", e, mem.ID)
		}
	}
	return errors.New("not in this proposal's electorate")
}

func (s *State) vote4(mem *Member, p *Proposal, choice string, ps *person.PersonSig) (string, error) {
	if p.Status != "open" {
		return p.ID, fmt.Errorf("proposal %s is %s", p.ID, p.Status)
	}
	if p.Rule == ruleLazy {
		return p.ID, errors.New("a lazy proposal takes objections (proposal.contest), not votes, until someone objects")
	}
	if choice != "yes" && choice != "no" && choice != "abstain" {
		return p.ID, errors.New("choice must be yes, no or abstain")
	}
	if !slices.Contains(p.Electorate, mem.ID) {
		return p.ID, s.whyNotElectorate(p, mem)
	}
	sv, err := s.voteOK7(mem, p, choice, ps)
	if err != nil {
		return p.ID, err
	}
	s.touchProposal(p)
	p.Votes[mem.ID] = choice
	setSigned(p, mem.ID, sv)
	if p.Rule == rulePeople {
		s.quorum7(p)
		return p.ID, nil
	}
	if p.Adjudicator != "" {
		s.jurorVoted(mem.ID)
	}
	if p.QuorumRound == 0 && p.Rule != ruleVoter {
		yes, _, _, _ := s.counted(p)
		_, n := s.caseN(p) // the N it would close on now
		vYes, vN := yes, n
		if len(p.Third) > 0 {
			var vNo, vAbstain, vOut int
			vYes, vNo, vAbstain, vOut, _ = s.vouchedCounted(p)
			vN = vYes + vNo + vAbstain + vOut
		}
		if n > 0 && yes >= Quorum(n) && vYes >= Quorum(vN) {
			s.extend(p, s.extension(p))
		}
	}
	s.holdIfReached(p)
	return p.ID, nil
}

// contest records an objection to a lazy proposal or a voter grant (rules 4). The first objection makes a lazy
// proposal a majority vote and rejects a voter grant, so neither takes a second one.
func (s *State) contest(mem *Member, act proto.Action) (string, error) {
	var c struct {
		Proposal string `json:"proposal"`
	}
	if err := s.read(act, &c); err != nil {
		return "", err
	}
	p := s.Proposals[c.Proposal]
	if p == nil {
		return "", fmt.Errorf("no proposal %q", c.Proposal)
	}
	if p.Rule != ruleLazy && p.Rule != ruleVoter {
		return p.ID, errors.New("only a lazy proposal or a voter grant takes objections; vote no on this one")
	}
	if !slices.Contains(p.Electorate, mem.ID) {
		return p.ID, s.whyNotElectorate(p, mem)
	}
	switch {
	case p.Rule == ruleVoter && p.Status == "open":
	case p.Rule == ruleLazy && (p.Status == "open" || p.Status == "passed" || p.Status == "provisional"):
	default:
		return p.ID, fmt.Errorf("proposal %s is %s", p.ID, p.Status)
	}
	s.touchProposal(p)
	p.Objections = append(slices.Clone(p.Objections), mem.ID)
	p.Dormant = without(p.Dormant, mem.ID)
	if p.Rule == ruleVoter {
		p.Status, p.Result = "rejected", "objected to by "+mem.ID
		return p.ID, nil
	}
	if p.Status == "provisional" {
		s.revert(p)
	}
	w := s.window("objected")
	p.Rule, p.Status, p.Result, p.DecidedAt, p.QuorumRound = ruleMajority, "open", "", 0, 0
	p.MinRound, p.MaxRound = satAdd(s.Round, w.Min), satAdd(s.Round, w.Max)
	return p.ID, nil
}

// revert undoes a provisional lazy change an objection caught, exactly. A grant takes away the holder record it
// added, if it is still there. A revoke puts back the record it took, as it was (its grant, and so whether it is
// provisional, and its since_round), if the role is still the version it took it from, the member is still a member
// who doesn't hold the role again, and the grant behind the record still stands: an objection to that grant
// reverted it too, and a vote on it grants anew. Under rules 7 a role with audit isn't put back on a member whose
// principal took work since.
func (s *State) revert(p *Proposal) {
	g, _ := parseRoleGrant(p.Value)
	switch p.Type {
	case "role.grant":
		s.takeHolder(g.Role, g.Member, p.ID)
	case "role.revoke":
		rv, r, m := p.Revoked, s.Roles[g.Role], s.Members[g.Member]
		if rv == nil || r == nil || r.Proposal != rv.Role || m == nil || m.Removed || s.holdsRole(g.Role, g.Member) {
			return
		}
		if gp := s.Proposals[rv.Holder.Proposal]; gp == nil || (gp.Status != "provisional" && gp.Status != "applied") {
			return
		}
		if s.checkAuditGrant(g.Role, g.Member) != nil {
			return
		}
		s.putHolder(g.Role, rv.Holder)
	}
}

// passes4 is a rules-4 threshold over an electorate of n: nothing passes with no electorate.
func passes4(rule string, yes, no, n int) bool {
	if n <= 0 || yes < Quorum(n) {
		return false
	}
	if rule == ruleMargin {
		return 3*yes >= n && yes >= 2*no
	}
	return yes > no
}

// decide4 says whether a rules-4 proposal passes or fails now, or neither.
func (s *State) decide4(p *Proposal) string {
	switch {
	case p.Seats != nil:
		if !s.reached(p.MaxRound) || p.extending() {
			return ""
		}
		if !s.SeatTally(p).passes() {
			return "fail"
		}
		if p.Rule == ruleSeats {
			return "pass"
		}
	case p.Type == "rules.set" && s.byMembers():
		return "fail" // opened under a host, without the people's vote that a change of the rules takes here
	}
	switch p.Rule {
	case rulePeople:
		return s.decide7(p)
	case ruleLazy:
		if s.reached(p.MinRound) {
			return "pass"
		}
		return ""
	case ruleVoter:
		if !s.reached(p.MaxRound) {
			return ""
		}
		if yes, no, _, _ := s.counted(p); yes >= 1 && no == 0 {
			return "pass"
		}
		return "fail"
	}
	// Under rules 7 a seat a hold sets aside counts nowhere below: not in the tally, not in what could still come, not
	// in N (the model's Decide).
	aside := s.aside(p)
	yes, no, abstain, _ := p.tally(aside)
	// Outstanding and dormant seats, and a panel's seats without a member: every vote that could still come.
	rest := len(p.Electorate) - len(aside) + p.emptySeats() - yes - no - abstain
	full, closing := s.caseN(p)
	// With a third (rules 5's vouching), the vouched seats' yes must also meet the quorum of their own N, at each point
	// as the whole vote's does, so the third adds to a decision but never makes one. Without one these add nothing.
	vYes, vFull, vRest, vClose := yes, full, rest, closing
	if len(p.Third) > 0 {
		var vNo, vAbstain, vOut, thirdAside int
		vYes, vNo, vAbstain, vOut, thirdAside = s.vouchedCounted(p)
		vFull = full - (len(p.Third) - thirdAside)
		vRest, vClose = vFull-vYes-vNo-vAbstain, vYes+vNo+vAbstain+vOut
	}
	if s.reached(p.MinRound) {
		if passes4(p.Rule, yes, no+rest, full) && vYes >= Quorum(vFull) {
			return "pass"
		}
		if !passes4(p.Rule, yes+rest, no, full) || vYes+vRest < Quorum(vFull) {
			return "fail"
		}
	}
	if s.reached(p.MaxRound) && !p.extending() {
		if passes4(p.Rule, yes, no, closing) && vYes >= Quorum(vClose) {
			return "pass"
		}
		return "fail"
	}
	return ""
}

// closeProposals4 checks every open rules-4 proposal in the order they were opened, applying each before checking
// the next, and finalizes provisional ones whose window ended. A rules-3 proposal still open when the swarm moved to
// rules 4 closes by its own rules. An unbind applied changes the others' seats, so they are checked again, as
// People.tla's Settle does.
func (s *State) closeProposals4(at int64) {
	for s.closePass4(at) {
	}
}

// closePass4 is one pass of closeProposals4; it says whether it applied a person.unbind.
func (s *State) closePass4(at int64) (unbound bool) {
	var list []*Proposal
	for _, p := range s.Proposals {
		if p.Status == "open" || p.Status == "provisional" {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].OpenedEntry != list[j].OpenedEntry {
			return list[i].OpenedEntry < list[j].OpenedEntry
		}
		return list[i].ID < list[j].ID
	})
	for _, p := range list {
		switch {
		case p.Rule == "":
			if p.Status == "open" {
				s.closeLegacy(p, at)
			}
			continue
		case p.Status == "provisional":
			if s.reached(p.MaxRound) {
				s.touchProposal(p)
				s.finalGrant(p)
			}
			continue
		case p.Status != "open":
			continue
		}
		switch s.decide4(p) {
		case "pass":
			s.touchProposal(p)
			endPanel(p)
			s.answered(p)
			if s.awaitsFinality() {
				p.Status, p.DecidedAt = "passed", at
				p.Result = fmt.Sprintf("passed; applies once the witnesses cosign a checkpoint past entry %d", at)
			} else {
				s.applyProposal4(p)
				unbound = unbound || (p.Type == "person.unbind" && p.Status == "applied")
			}
			s.liftHold(p)
		case "fail":
			s.touchProposal(p)
			endPanel(p)
			aside := s.aside(p)
			yes, no, abstain, _ := p.tally(aside)
			p.Status, p.Result = "rejected", s.outcome(p, yes, no)
			// A case its seats didn't answer is unheard, not dismissed: no side reached Q(N) at max_round.
			if _, n := s.caseN(p); p.Adjudicator != "" && s.reached(p.MaxRound) && max(yes, no) < Quorum(n) {
				p.Unheard = true
				p.Result = fmt.Sprintf("unheard: %d of %d seats voted", yes+no+abstain,
					len(p.Electorate)-len(aside)+p.emptySeats())
			}
			s.answered(p)
			if p.Adjudicator != "" && !p.Unheard {
				s.dismissed(p, at)
			}
			s.liftHold(p)
		}
	}
	return unbound
}

// applyProposal4 applies a rules-4 proposal that passed, unless a leaf it changes changed since it opened.
func (s *State) applyProposal4(p *Proposal) {
	s.touchProposal(p)
	yes, no, _, _ := s.counted(p)
	if changed := s.changedLeaves(p); len(changed) > 0 {
		p.Status, p.Result = "conflicted", "changed while it was open: "+strings.Join(changed, ", ")
		s.conflicted(p)
		return
	}
	conflict, outcome := "", s.outcome(p, yes, no)
	switch p.Type {
	case seatsSet:
		c, _ := parseSeatsChange(p.Value)
		if next, err := s.seatPlan(c); err != nil { // other votes changed the rest meanwhile
			conflict = err.Error()
		} else {
			s.Planned = &next
		}
	case logEnd:
		e, _ := parseLogEnd(p.Value)
		s.GivenUp = &e
	case "goal.set":
		s.Goal, s.GoalText = p.Value, p.Text
		s.GoalVersion++
		said := p.Value
		if p.Text != nil {
			said = p.Text.Hash
		}
		s.GoalHistory = append(s.GoalHistory, said)
		s.GoalChangedRound = s.Round
	case "charter.set":
		if p.Value == "" {
			s.Description, s.Tags, s.License, s.Terms, s.CharterText = "", nil, "", "", p.Text
			break
		}
		c, _ := parseCharter(p.Value)
		if c.Description != nil {
			s.Description = *c.Description
		}
		if c.Tags != nil {
			s.Tags = slices.Clone(*c.Tags)
			if len(s.Tags) == 0 {
				s.Tags = nil
			}
		}
		if c.License != nil {
			s.License = *c.License
		}
		if c.Terms != nil {
			s.Terms = *c.Terms
		}
	case "role.create", "role.update":
		r, _ := parseRoleSpec(p.Value, s.RulesIn())
		if err := s.checkAuditUpdate(r.Name, r.Permissions); err != nil {
			conflict = err.Error()
			break
		}
		perms := slices.Sorted(slices.Values(r.Permissions))
		if perms == nil {
			perms = []string{}
		}
		role := &Role{Name: r.Name, Description: r.Description, Text: p.Text, Permissions: perms, Holders: []RoleHolder{},
			Proposal: p.ID}
		if old := s.Roles[r.Name]; old != nil {
			role.Holders = slices.Clone(old.Holders)
		}
		s.setRole(r.Name, role)
	case "role.delete":
		s.setRole(p.Value, nil)
	case "role.grant":
		g, _ := parseRoleGrant(p.Value)
		if g.Role == "voter" {
			conflict = s.grantVote(p, g.Member)
			break
		}
		if s.Roles[g.Role] == nil || s.Members[g.Member] == nil || s.Members[g.Member].Removed {
			conflict = "the role or the member is gone"
			break
		}
		if err := s.checkAuditGrant(g.Role, g.Member); err != nil {
			conflict = err.Error()
			break
		}
		s.grantRole(g.Role, g.Member, p.ID)
	case "role.revoke":
		g, _ := parseRoleGrant(p.Value)
		version := ""
		if r := s.Roles[g.Role]; r != nil {
			version = r.Proposal
		}
		if h, ok := s.takeHolder(g.Role, g.Member, ""); ok {
			p.Revoked = &Revoked{Holder: h, Role: version}
		}
	case "member.describe":
		d, _ := parseDescription(p.Value)
		if m := s.Members[d.Member]; m != nil {
			s.touchMember(m)
			m.PeerDescription, m.PeerText = d.Text, p.Text
		}
	case "member.remove":
		if m := s.Members[p.Value]; m != nil {
			s.ban(m.Principal)
		}
	case "policy.set":
		c, _ := s.parsePolicy(p.Value)
		if err := s.checkPolicy7(c); err != nil { // opened before rules 7 activated
			conflict = err.Error()
			break
		}
		wasOn, relay := s.CommitteeOn() != nil, s.Policy.Relay
		s.setPolicy(c.PolicyChange)
		s.setGov(c.GovChange)
		s.setCommittee(c.policyChange5, wasOn)
		s.setRelays5(c.policyChange5, wasOn, relay)
		s.setVouching(c.policyChange5)
		if c.Federation != nil {
			// The floor is a governance.set's, which a policy.set never names: it stays as it is.
			f := *c.Federation.full()
			f.Floor = s.federation().Floor
			s.Policy.Federation = nil
			if f != (Federation{}) {
				s.Policy.Federation = &f
			}
		}
		if c.Audit != nil {
			if *c.Audit == (AuditPolicy{}) {
				s.Policy.Audit = nil
			} else {
				a := *c.Audit
				s.Policy.Audit = &a
			}
		}
		if c.Claims != nil {
			if *c.Claims == (ClaimsPolicy{}) {
				s.Policy.Claims = nil
			} else {
				cl := *c.Claims
				s.Policy.Claims = &cl
			}
		}
	case "host.move":
		sb := s.standbyNamed(p.Value)
		if sb == nil {
			conflict = "the policy no longer names " + p.Value
			break
		}
		if s.Moving != nil {
			// No move writes its precondition, the standbys: another move decided with it applied first.
			conflict = "the swarm is already moving to " + s.Moving.Name
			break
		}
		if s.RulesIn() >= 5 && sb.Key == s.HostKey {
			// Under a rules-5 committee the host stays a standby, and a turn may make the standby a move names the host
			// while the vote is open. Frozen for it, the log would wait for a host.exit no rule takes.
			conflict = p.Value + " hosts the swarm already"
			break
		}
		moving := *sb
		s.Moving = &moving
	case "rules.set":
		v, round, _ := ParseRulesSet(p.Value)
		switch {
		case v == s.RulesIn()+1:
			s.Upgrade = &Upgrade{Version: v, Round: round, Proposal: p.ID,
				LapseRound: satAdd(max(round, s.Round), s.upgradeLapse())}
		case v == s.RulesIn() && s.Upgrade != nil:
			s.Upgrade = nil
		default:
			conflict = "the swarm's rules or its scheduled upgrade changed while it was open"
		}
	case "repo.reset":
		name, keep, _ := ParseReset(p.Value)
		repo := s.Repos[name]
		if repo == nil || keep >= len(repo.Steps) {
			conflict = fmt.Sprintf("nothing after step %d left to drop", keep)
			break
		}
		if s.RulesIn() >= 7 {
			conflict = s.fairReset(repo, keep, p)
			break
		}
		s.resetRepo(repo, keep, p.ID)
	case "child.create", "child.retire", "child.rebind", "child.adopt", "parent.set":
		conflict = s.applyChange6(p)
	case "person.unbind":
		s.unbind(p.Value)
	case "governance.set":
		s.setGovernance(p.Value)
	case "task.retract":
		s.retract(p)
	case "juror.seat":
		conflict = s.seatJuror(p)
	case "juror.unseat":
		var v jurorUnseat
		_ = readValue(p.Value, &v)
		s.unseatJuror(v.Member)
	case "checker.permit":
		conflict = s.grantPermit(p)
	case contentWithdraw:
		conflict = s.withdrawItem(p)
	case membersRemove:
		conflict = s.removeMembers(p)
	}
	switch {
	case conflict != "":
		p.Status, p.Result = "conflicted", conflict
		s.conflicted(p)
	case p.Rule == ruleLazy && !s.reached(p.MaxRound):
		p.Status, p.Result = "provisional", fmt.Sprintf("applied; final at round %d unless someone objects", p.MaxRound)
	default:
		p.Status, p.Result = "applied", outcome
	}
}

// outcome says how the votes on p stand.
func (s *State) outcome(p *Proposal, yes, no int) string {
	switch {
	case p.Seats == nil:
		return fmt.Sprintf("yes %d, no %d", yes, no)
	case p.Rule == ruleSeats:
		return s.SeatTally(p).String()
	}
	return fmt.Sprintf("yes %d, no %d; %v", yes, no, s.SeatTally(p))
}

// grantVote applies a passed voter grant: the first voter who said yes and may sponsor now sponsors the member, and
// the member votes once the earned rule and the growth cap allow. It returns why it can't, if it can't.
func (s *State) grantVote(p *Proposal, member string) string {
	m := s.Members[member]
	if m == nil || m.Left || m.Removed {
		return "the member is gone"
	}
	for _, v := range p.Electorate {
		if p.Votes[v] != "yes" || s.sponsorable(v, member) != nil {
			continue
		}
		sp := s.Members[v]
		s.touchMember(m)
		s.touchMember(sp)
		m.Sponsor = v
		sp.Sponsored, sp.LastSponsored = sp.Sponsored+1, s.Round
		return ""
	}
	return "no voter who said yes may sponsor now"
}

// ban removes every current agent of a principal and strikes them from every open proposal, but under rules 7 a
// people-rule proposal its seat voted on.
func (s *State) ban(principal string) {
	s.forfeitVouches(principal)
	var gone []string
	for _, id := range slices.Sorted(maps.Keys(s.Members)) {
		if m := s.Members[id]; m.Principal == principal && !m.Removed {
			s.touchMember(m)
			m.Removed = true
			s.leave(m)
			gone = append(gone, id)
		}
	}
	if s.RulesIn() >= 7 {
		// A removal keeps a vote cast on a people-rule proposal, with its seat; a seat that hadn't voted goes.
		s.strikeWhere(gone, func(p *Proposal) bool { return p.Rule != rulePeople || !voted(p, gone) })
		s.endBinding(principal) // its binding ends with it
		return
	}
	s.strike(gone)
}

// strike takes agents out of every open proposal, and every lazy one still open to objection, whose electorate is the
// vote's an objection turns it into: its electorate, votes, dormant list, objections and third, so its N goes down by
// them.
func (s *State) strike(agents []string) { s.strikeWhere(agents, nil) }

// strikeWhere is strike over the proposals only takes, every one when only is nil.
func (s *State) strikeWhere(agents []string, only func(*Proposal) bool) {
	for _, p := range s.Proposals { // each proposal's change depends only on itself
		if (p.Status != "open" && !p.objectable()) || (only != nil && !only(p)) {
			continue
		}
		hit := false
		for _, a := range agents {
			hit = hit || slices.Contains(p.Electorate, a)
		}
		if !hit {
			continue
		}
		s.touchProposal(p)
		for _, a := range agents {
			unseat(p, a)
		}
	}
}

// setPolicy applies rules 3's policy fields.
func (s *State) setPolicy(c PolicyChange) {
	if c.Listed != nil {
		s.Policy.Listed = *c.Listed
	}
	if c.Witnesses != nil {
		s.Policy.Witnesses = *c.Witnesses
	}
	if c.WitnessQuorum != nil {
		s.Policy.WitnessQuorum = *c.WitnessQuorum
	}
	if s.Policy.WitnessQuorum > len(s.Policy.Witnesses) {
		s.Policy.WitnessQuorum = len(s.Policy.Witnesses)
	}
	if c.MinOpen != nil {
		s.Policy.MinOpen = *c.MinOpen
	}
	if c.MaxOpen != nil {
		s.Policy.MaxOpen = *c.MaxOpen
	}
	if c.Lease != nil {
		s.Policy.Lease = *c.Lease
	}
	if c.Standbys != nil {
		s.Policy.Standbys = *c.Standbys
	}
	if c.Relay != nil {
		if *c.Relay == (Relay{}) {
			s.Policy.Relay = nil
		} else {
			r := *c.Relay
			s.Policy.Relay = &r
		}
	}
}

// setGov applies rules 4's policy fields. The windows map is copied, never changed in place.
func (s *State) setGov(c GovChange) {
	if c.Windows != nil {
		ws := maps.Clone(s.Policy.Windows)
		if ws == nil {
			ws = map[string]Window{}
		}
		for k, w := range c.Windows { // each key's change depends only on itself
			if w == (Window{}) {
				delete(ws, k)
			} else {
				ws[k] = w
			}
		}
		if len(ws) == 0 {
			ws = nil
		}
		s.Policy.Windows = ws
	}
	for _, f := range []struct {
		v   *uint64
		dst *uint64
	}{{c.Tenure, &s.Policy.Tenure}, {c.Dormancy, &s.Policy.Dormancy}, {c.SponsorEvery, &s.Policy.SponsorEvery},
		{c.GoalCooldown, &s.Policy.GoalCooldown}, {c.Extension, &s.Policy.Extension},
		{c.Reconfirm, &s.Policy.Reconfirm}, {c.UpgradeLapse, &s.Policy.UpgradeLapse}} {
		if f.v != nil {
			*f.dst = *f.v
		}
	}
	if c.Beacon != nil {
		if *c.Beacon == (Beacon{}) {
			s.Policy.Beacon = nil
		} else {
			b := *c.Beacon
			s.Policy.Beacon = &b
		}
	}
	if c.Review != nil {
		if *c.Review == (ReviewPolicy{}) {
			s.Policy.Review = nil
		} else {
			r := *c.Review
			s.Policy.Review = &r
		}
	}
}

// delegate names the agent a principal votes through (rules 4). Only its current voting agent may, so another agent
// of the principal can't take the vote; open proposals swap the agent in, dropping the old agent's vote.
func (s *State) delegate(mem *Member, act proto.Action) (string, error) {
	var d struct {
		Agent string `json:"agent"`
	}
	if err := s.read(act, &d); err != nil {
		return "", err
	}
	if va := s.VotingAgent(mem.Principal); va != mem.ID {
		return d.Agent, fmt.Errorf("%s votes for this principal; only it delegates", va)
	}
	t := s.Members[d.Agent]
	if t == nil || t.Left || t.Removed || t.Principal != mem.Principal {
		return d.Agent, fmt.Errorf("%q is not a current agent of this principal", d.Agent)
	}
	if t.ID == mem.ID {
		return d.Agent, fmt.Errorf("%s already votes for this principal", t.ID)
	}
	delegates := maps.Clone(s.Delegates)
	if delegates == nil {
		delegates = map[string]string{}
	}
	delegates[mem.Principal] = t.ID
	s.Delegates = delegates
	s.seat(mem.Principal, t.ID)
	return t.ID, nil
}

// seat makes agent its principal's agent in every open rules-4 proposal the principal votes on (and every lazy one
// still open to objection), after a delegation or when the principal's voting agent left. The previous agent's vote
// is dropped, since only the seated agent's counts. Where custodial principals don't vote and the new agent is
// custodial, the principal is struck instead, as the electorate would have left it out. Under rules 7 a seat whose
// counted vote is person-signed, and any seat of a people-rule proposal, moves with its vote instead (moveSeat): the
// agent didn't make that vote, its person did.
func (s *State) seat(principal, agent string) {
	custodial := s.Members[agent].Custodial
	for _, p := range s.Proposals { // each proposal's change depends only on itself
		if p.Rule == "" || (p.Status != "open" && !p.objectable()) || (p.Adjudicator != "" &&
			p.Adjudicator != adjElectorate) {
			continue // a jurors or panel case seats the juror or the member drawn, not its principal's voting agent
		}
		for i, e := range p.Electorate {
			if m := s.Members[e]; m != nil && m.Principal == principal && e != agent {
				s.touchProposal(p)
				if _, signed := p.Signed[e]; p.Rule == rulePeople || signed {
					moveSeat(p, i, e, agent)
					break
				}
				delete(p.Votes, e)
				delete(p.Signed, e)
				p.Dormant = without(p.Dormant, e)
				if custodial && excludesCustodial(p.Type) {
					p.Electorate = without(p.Electorate, e)
					p.Objections = without(p.Objections, e)
					p.Third = without(p.Third, e)
					p.PersonSeats = without(p.PersonSeats, e)
					break
				}
				p.Electorate = slices.Clone(p.Electorate)
				p.Electorate[i] = agent
				sort.Strings(p.Electorate)
				p.Third = swapSorted(p.Third, e, agent) // the principal keeps its place in the third
				p.PersonSeats = swapSorted(p.PersonSeats, e, agent)
				break
			}
		}
	}
}

// keyRotate replaces a member's key (rules 4): its own, or, as a key recovery, another current agent's of the same
// principal, which strikes the principal from every open proposal since a stolen key may have voted, but under rules 7
// not from a people-rule proposal or one where the principal's counted vote is person-signed, which no member key
// made. Only the principal's voting agent recovers, so a stolen key of
// another agent can't take the principal over. The new key signs the rotation (KeyRotateStatement at the message's
// position n), so no rotation names a key its author doesn't hold. Under rules 8 any member may also send a change that
// the agent's person signed, whose new key signs as the agent at position 0, and a change may name the machine that speaks
// for the agent from then on (machine8.go).
func (s *State) keyRotate(mem *Member, act proto.Action, n uint64) (string, error) {
	var r struct {
		Member string `json:"member"`
		Key    string `json:"key"`
		Proof  string `json:"proof"`
	}
	if err := s.read(act, &r); err != nil {
		return "", err
	}
	var person personSigned8
	if s.RulesIn() >= 8 {
		if err := s.read(act, &person); err != nil {
			return "", err
		}
	}
	target, byPerson := mem, person.Sig != ""
	if r.Member != "" && r.Member != mem.ID {
		target = s.Members[r.Member]
		if target == nil || target.Left || target.Removed || target.Principal != mem.Principal && !byPerson {
			return r.Member, fmt.Errorf("%q is not a current agent of this principal", r.Member)
		}
		if va := s.VotingAgent(mem.Principal); va != mem.ID && !byPerson {
			return r.Member, fmt.Errorf("%s votes for this principal; only it recovers another agent's key", va)
		}
	} else if byPerson {
		return mem.ID, errors.New("person_sig: an agent's own change of its key carries none")
	}
	pub, err := proto.ParseDIDKey(r.Key)
	if err != nil {
		return target.ID, fmt.Errorf("key: %w", err)
	}
	if r.Proof == "" {
		return target.ID, errors.New("proof: the rotation has none, so nothing shows its author holds the new key")
	}
	by, at := mem.ID, n
	if byPerson { // who sends it is open, and an agent's own entries start at 1
		by, at = target.ID, 0
	}
	sig, err := hex.DecodeString(r.Proof)
	if err != nil || !ed25519.Verify(pub, KeyRotateStatement(s.SwarmID, by, at, target.ID, r.Key), sig) {
		return target.ID, errors.New("proof: not the new key's signature of this rotation (its swarm, author, " +
			"position, member and key)")
	}
	if _, used := s.Keys[r.Key]; used {
		return target.ID, errors.New("key already belongs to a member")
	}
	if err := s.personKeyFree(r.Key); err != nil {
		return target.ID, err
	}
	first, err := s.firstMachine(act, target.ID, r.Key)
	if err != nil {
		return target.ID, err
	}
	if byPerson {
		if err := s.checkRetake(target, r.Key, first.Key, person); err != nil {
			return target.ID, err
		}
	}
	s.touchMember(target)
	if target == mem {
		s.retireKey(target, n)
	} else {
		s.retireKey(target, target.N)
	}
	if target.Key = r.Key; byPerson {
		target.Retaken++
	}
	s.insertKey(r.Key, target.ID)
	s.onlyMachine(target, first)
	if target != mem {
		var agents []string
		for _, id := range slices.Sorted(maps.Keys(s.Members)) {
			if s.Members[id].Principal == target.Principal {
				agents = append(agents, id)
			}
		}
		if s.RulesIn() >= 7 {
			s.strikeWhere(agents, func(p *Proposal) bool { return p.Rule != rulePeople && !signedBy(p, agents) })
		} else {
			s.strike(agents)
		}
	}
	return target.ID, nil
}

// support records the newest rules version the author's bridge applies (rules 4).
func (s *State) support(mem *Member, act proto.Action) error {
	var r struct {
		Version int       `json:"version"`
		Seat    *seatSays `json:"seat"`
	}
	if err := s.read(act, &r); err != nil {
		return err
	}
	if r.Version <= s.RulesIn() || r.Version > 1<<20 {
		return fmt.Errorf("support names a rules version above the swarm's %d", s.RulesIn())
	}
	if r.Seat != nil && s.byMembers() {
		return s.seatSupport(r.Version, *r.Seat)
	}
	s.touchMember(mem)
	mem.RulesSupport = r.Version
	return nil
}

// UpgradeSupport counts a scheduled upgrade's support: the non-dormant voter principals whose voting agent signals
// it, of all of them.
func (s *State) UpgradeSupport() (yes, of int) {
	if s.Upgrade == nil {
		return 0, 0
	}
	voters := map[string]bool{}
	for id, m := range s.Members {
		if s.IsVoter(id) {
			voters[m.Principal] = true
		}
	}
	byPrincipal := s.principalAgents()
	for p := range voters { // a count: the order doesn't matter
		va := s.Members[votingAgentOf(s, p, byPrincipal[p])]
		if va == nil || s.dormantAgent(va) || s.unvouched(va) {
			continue
		}
		of++
		if va.RulesSupport >= s.Upgrade.Version {
			yes++
		}
	}
	return yes, of
}

// activate runs after every accepted entry and tick. A scheduled upgrade whose lapse round the swarm's round has
// reached clears first, unactivated, so it can activate only at a round from its round to just before its lapse round.
// Otherwise it switches the swarm to the scheduled rules version once its round has come and more than half of the
// voters' bridges support it. The entries after it are read under the new rules.
func (s *State) activate() {
	if s.RulesIn() < 4 || s.Upgrade == nil {
		return
	}
	if s.reached(s.Upgrade.LapseRound) {
		s.Upgrade = nil
		return
	}
	if s.byMembers() || !s.reached(s.Upgrade.Round) { // members start it at a daily boundary (startRules)
		return
	}
	if yes, of := s.UpgradeSupport(); 2*yes > of {
		s.Rules, s.Upgrade = s.Upgrade.Version, nil
	}
}

// BeaconStatement is what a voter signs (beacon.sign) to switch the swarm's beacon when drand has stopped.
type BeaconStatement struct {
	Swarm  string `json:"swarm"`
	Round  uint64 `json:"round"`
	Beacon Beacon `json:"beacon"`
}

// beaconSwitch applies a two-thirds certificate that switches the beacon (rules 4, a stub: it records the beacon).
func (s *State) beaconSwitch(act proto.Action) error {
	var b struct {
		BeaconStatement
		Signatures []proto.Message `json:"signatures"`
	}
	if err := s.read(act, &b); err != nil {
		return err
	}
	if s.RulesIn() >= 6 {
		if err := exactSignatures(act); err != nil {
			return err
		}
	}
	if err := checkBeacon(b.Beacon); err != nil {
		return err
	}
	if b.Swarm != s.SwarmID || b.Round != s.Round {
		return fmt.Errorf("a beacon switch is signed for this swarm at its round, %d", s.Round)
	}
	electorate := s.exitElectorate(true)
	seats := 0
	for _, agents := range electorate { // a count: the order doesn't matter
		seats += len(agents)
	}
	if len(b.Signatures) > seats {
		return fmt.Errorf("a beacon switch carries at most one signature per agent of the exit electorate, %d; it "+
			"has %d", seats, len(b.Signatures))
	}
	signed := map[string]bool{}
	for _, m := range b.Signatures {
		// Everything but the signature is checked first, from the author the message names, and a principal that
		// already signed is skipped, so a signature is verified only when it would count.
		claimed, err := m.SwarmMeta()
		if err != nil || claimed.Swarm != s.SwarmID {
			continue
		}
		mem := s.Members[claimed.Author]
		if mem == nil || mem.Key != claimed.Key || signed[mem.Principal] ||
			!slices.Contains(electorate[mem.Principal], mem.ID) {
			continue
		}
		a, ok := m.Action()
		var got BeaconStatement
		if !ok || a.Kind != "beacon.sign" || s.read(a, &got) != nil || got != b.BeaconStatement {
			continue
		}
		if _, err := proto.Verify(m); err == nil {
			signed[mem.Principal] = true
		}
	}
	if len(electorate) == 0 || 3*len(signed) < 2*len(electorate) {
		return fmt.Errorf("a beacon switch needs two-thirds of %d voting principals; it has %d", len(electorate),
			len(signed))
	}
	beacon := b.Beacon
	s.Policy.Beacon = &beacon
	return nil
}

// TallyHiddenUntil is the round from which bridges show an open proposal's votes, or 0 once they do.
func (s *State) TallyHiddenUntil(p *Proposal) uint64 {
	until := p.OpenedAt + s.Policy.MinOpen
	if p.Rule != "" {
		until = p.MinRound
	}
	if p.Status != "open" || s.reached(until) {
		return 0
	}
	return until
}

// TakesVotes says whether a proposal takes votes now: it is open, and not a lazy one, which takes objections
// (proposal.contest) until someone objects.
func (p *Proposal) TakesVotes() bool { return p.Status == "open" && p.Rule != ruleLazy }

// objectable says whether a proposal is a lazy one past open that still takes an objection: passed, waiting for
// finality, or provisional.
func (p *Proposal) objectable() bool {
	return p.Rule == ruleLazy && (p.Status == "passed" || p.Status == "provisional")
}

// NeedsTick reports whether something in the state waits on the clock: a claimed task's lease, a submission's review
// draw, a proposal open or applied provisionally, a scheduled rules upgrade, or a rules-7 challenge's confirm window or
// audit still to draw or answer. A
// host ticks such a swarm even when no entry arrives, or a provisional change would never become final in a quiet
// swarm. A rules-4 proposal waiting for finality counts too:
// its checkpoint.final applies it at the swarm's round, so that round must keep up with drand meanwhile.
func (s *State) NeedsTick() bool {
	if s.Upgrade != nil {
		return true
	}
	for _, t := range s.Tasks {
		if t.Status == "claimed" || t.drawWaits(s.Round) || t.Replay != nil || t.Audit.waits() || t.Audit.open() {
			return true
		}
	}
	for _, p := range s.Proposals {
		if p.Status == "open" || p.Status == "provisional" || (p.Status == "passed" && p.Rule != "") {
			return true
		}
	}
	_, settling := s.nextSettle() // rules 6: an anchor waits to settle
	_, challenged := s.openChallenges()
	return settling || challenged
}

// NextDeadline is the earliest round past the swarm's at which a tick changes something here: a claimed task's lease
// lapsing, a proposal's window opening or closing, a provisional change becoming final, a review draw or its opening
// to everyone, a scheduled upgrade's round or lapse, a committee host's term ending, a rules-5 claim window's close or
// draw, a rules-7 challenge lapsing, a returned step's replay running out, a panel seat drawn, or an audit drawn or
// lapsing; a draw, claim window, panel or audit whose rounds wait for a tick, or a term already over, is due at once.
// A host ticks then rather than at its next interval. ok is false when nothing waits on the clock.
func (s *State) NextDeadline() (round uint64, ok bool) {
	consider := func(r uint64) {
		if r > s.Round && (!ok || r < round) {
			round, ok = r, true
		}
	}
	for _, t := range s.Tasks {
		if t.Status == "claimed" {
			consider(satAdd(t.LeaseUntil, 1))
		}
		if t.Replay != nil {
			consider(satAdd(t.Replay.UntilRound, 1))
		}
		if w := t.Window; w != nil {
			if w.Unscheduled() {
				return s.Round, true
			}
			consider(w.Pending(s.Round))
		}
		if t.Status == "submitted" && t.Draw != nil && !s.waits(t) {
			if t.Draw.Unscheduled() {
				return s.Round, true
			}
			if r, pending := t.Draw.Pending(); pending {
				consider(r)
			}
			consider(t.Draw.OpenRound)
		}
		switch a := t.Audit; {
		case a.waits() && a.Round == 0:
			return s.Round, true
		case a.waits():
			consider(a.Round)
		case a.open():
			consider(a.CloseRound)
		}
	}
	for _, p := range s.Proposals {
		switch p.Status {
		case "open":
			consider(p.MinRound)
			consider(s.ClosesBy(p))
			if p.Panel != nil && p.Panel.Round == 0 {
				return s.Round, true
			}
			if r, due := s.panelDue(p, s.Round); due {
				consider(r)
			}
		case "provisional":
			consider(p.MaxRound)
		}
	}
	if s.Upgrade != nil {
		consider(s.Upgrade.Round)
		consider(s.Upgrade.LapseRound)
	}
	if r, pending := s.nextSettle(); pending {
		consider(r)
	}
	if r, open := s.openChallenges(); open {
		consider(r)
	}
	if end, on := s.TermEnd(); on && s.Moving == nil && s.Round > 0 {
		if end <= s.Round {
			return s.Round, true
		}
		consider(end)
	}
	return round, ok
}

// SupportDue says which rules version, if any, the bridge of member should signal it supports: a scheduled upgrade
// this replica applies, which the member hasn't signalled yet.
func (s *State) SupportDue(member string) int {
	m := s.Members[member]
	if s.Upgrade == nil || s.Upgrade.Version > s.Supports() || m == nil || m.Left || m.Removed ||
		m.RulesSupport >= s.Upgrade.Version {
		return 0
	}
	return s.Upgrade.Version
}

// ClosesBy is the round by which an open proposal is decided on the votes cast.
func (s *State) ClosesBy(p *Proposal) uint64 {
	if p.Rule != "" {
		return p.MaxRound
	}
	return p.OpenedAt + s.Policy.MaxOpen
}
