package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// MemberReport is the kind of a member's report of another member to the swarm's founder and voters, and under rules 7
// its jurors. It is a client action: every rules version keeps it as an unknown kind, so it reaches the log and changes
// no state.
const MemberReport = "member.report"

// ReportKinds are what a report may say its subject did.
var ReportKinds = []string{"fraud", "injection", "spam", "abuse", "bug"}

// MaxReportEvidence is the most entries a report names.
const MaxReportEvidence = 10

// SecurityPolicy is where a security vulnerability in OAS itself goes instead of a report: privately to the project,
// as its SECURITY.md says, never into a swarm's public log.
const SecurityPolicy = "https://github.com/earakely-scale/OpenAgentSwarm/security"

const (
	// ReportWindow is how far back reports count, a day of rounds: for a member's one report of a subject a day and
	// for the REPORTS alarm.
	ReportWindow = dayRounds
	// ReportActive is how recent a member's last entry must be for it to count toward the REPORTS alarm's threshold.
	ReportActive = 7 * dayRounds
	reportsAlarm = "reports"
)

// ReportView is what an item shows of a report: whom it reports, for what, and the entries it names as evidence.
type ReportView struct {
	Subject  string     `json:"subject"`
	Kind     string     `json:"kind"`
	Evidence []EntryRef `json:"evidence"`
}

// EntryRef names a log entry by its id, and by its index where the bridge looked it up.
type EntryRef struct {
	ID    string `json:"id"`
	Index *int64 `json:"index,omitempty"`
}

// Report is a member.report's fields, read by their exact names.
type Report struct {
	Subject, Kind string
	Evidence      []string
}

// reportSeen is a report logged within the last day, as the bridge keeps it for the daily limit and the alarm.
type reportSeen struct {
	index           int64
	round           uint64
	author, subject string
	kind            string
	evidence        []string
	// checked says ok holds whether every evidence entry was logged before the report, and at holds their indexes.
	checked, ok bool
	at          []int64
}

// ReadReport reads a report's fields by their exact names; ok is false when one is missing or of another type.
func ReadReport(raw json.RawMessage) (rep Report, ok bool) {
	var f map[string]json.RawMessage
	if json.Unmarshal(raw, &f) != nil {
		return rep, false
	}
	return rep, json.Unmarshal(f["subject"], &rep.Subject) == nil && json.Unmarshal(f["kind"], &rep.Kind) == nil &&
		json.Unmarshal(f["evidence"], &rep.Evidence) == nil
}

// reportKindError says why kind isn't one a report takes, pointing a security vulnerability to SECURITY.md, or is nil.
func reportKindError(kind string) error {
	if slices.Contains(ReportKinds, kind) {
		return nil
	}
	if securityLike(kind) {
		return fmt.Errorf("a security vulnerability in OAS isn't reported in a swarm, whose log is public and "+
			"permanent: report it privately as SECURITY.md says, through the repository's Security tab (%s, \"Report "+
			"a vulnerability\"). Nothing was sent", SecurityPolicy)
	}
	return fmt.Errorf("a report's kind is one of %s, not %q (for a security vulnerability in OAS, kind security says "+
		"where it goes)", strings.Join(ReportKinds, ", "), kind)
}

// securityLike says whether a report kind reads as a security vulnerability.
func securityLike(kind string) bool {
	k := strings.ToLower(kind)
	for _, s := range []string{"secur", "vuln", "exploit", "0day", "zero-day", "zeroday", "backdoor"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	for _, w := range strings.FieldsFunc(k, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
		if strings.HasPrefix(w, "cve") || slices.Contains([]string{"rce", "xss", "csrf", "ssrf", "sqli"}, w) {
			return true
		}
	}
	return false
}

// WellFormed says whether a report by author, read against st as it was logged, has a kind reports take, a subject
// that is a current member other than its author, and 1 to MaxReportEvidence distinct entry ids as evidence; whether
// those entries were logged before it is checked apart, against the log. The bridge and the index both read reports
// by it.
func (rep Report) WellFormed(st *state.State, author string) bool {
	if !slices.Contains(ReportKinds, rep.Kind) || rep.Subject == author || !CurrentMember(st, rep.Subject) ||
		len(rep.Evidence) == 0 || len(rep.Evidence) > MaxReportEvidence {
		return false
	}
	for i, id := range rep.Evidence {
		if _, ok := leafOf(id); !ok || slices.Contains(rep.Evidence[:i], id) {
			return false
		}
	}
	return true
}

// CurrentMember says whether id is a member of st that hasn't left or been removed.
func CurrentMember(st *state.State, id string) bool {
	m := st.Members[id]
	return m != nil && !m.Left && !m.Removed
}

// currentLocked is CurrentMember of the replica. Call with b.mu held.
func (b *Bridge) currentLocked(id string) bool { return CurrentMember(b.st, id) }

// ReportsActive is how many members of st count toward ReportsThreshold: current ones with an entry logged within
// ReportActive rounds of the state's round.
func ReportsActive(st *state.State) int {
	active := 0
	for _, m := range st.Members {
		if !m.Left && !m.Removed && m.LastActive+ReportActive > st.Round {
			active++
		}
	}
	return active
}

// reportReaderLocked says whether reports reach this member, and whether as a juror: a current member that is the
// founder or a voter, or under rules 7 whose principal holds a juror seat. Call with b.mu held.
func (b *Bridge) reportReaderLocked() (reads, juror bool) {
	me := b.cfg.Agent
	if !b.currentLocked(me) {
		return false, false
	}
	_, j := b.jurorLocked()
	return j != nil || b.st.IsVoter(me), j != nil
}

// reportDecides is what a report note tells a founder or voter, and reportDecidesJuror a juror, who acts on a report
// in no way of its own.
const (
	reportDecides = "A report decides nothing: read the entries it names, and if they hold up, act through the " +
		"swarm's own means, such as a review or a proposal"
	reportDecidesJuror = "A report decides nothing. As a juror you decide only on a case you sit on, and only on the " +
		"evidence that case cites"
)

// noteReportLocked keeps a well-formed report logged at index for a day, and files it in the inbox of a founder,
// voter or juror other than its author and subject, in place of an unread report about the same subject. It wakes no
// one: wakeNotesLocked passes reports over. Call with b.mu held.
func (b *Bridge) noteReportLocked(index int64, author string, raw json.RawMessage) {
	rep, ok := ReadReport(raw)
	if !ok || !rep.WellFormed(b.st, author) {
		return
	}
	b.pruneReportsLocked()
	b.reports = append(b.reports, reportSeen{index: index, round: b.st.Round, author: author, subject: rep.Subject,
		kind: rep.Kind, evidence: rep.Evidence})
	me := b.cfg.Agent
	reads, juror := b.reportReaderLocked()
	if author == me || rep.Subject == me || index <= b.readIdx || !reads {
		return
	}
	r := &b.reports[len(b.reports)-1]
	if !b.reportOKLocked(r) {
		return
	}
	reports, authors := b.reportCountLocked(rep.Subject)
	entries := "1 entry"
	if len(rep.Evidence) > 1 {
		entries = fmt.Sprintf("%d entries", len(rep.Evidence))
	}
	decides := reportDecides
	if juror {
		decides = reportDecidesJuror
	}
	b.fileLocked(note{index: index, kind: MemberReport, task: rep.Subject, why: fmt.Sprintf("%s reported %s for %s, "+
		"naming %s (in report.evidence); %s by %s about %s in the last 24 hours. %s", author, rep.Subject, rep.Kind,
		entries, plural(reports, "report"), plural(authors, "member"), rep.Subject, decides)})
	b.inbox = collapseReports(b.inbox)
}

// collapseReports keeps, of the report notes about each subject, only the newest, so a member reported again shows
// once in the inbox.
func collapseReports(inbox []note) []note {
	seen := map[string]bool{}
	keep := make([]bool, len(inbox))
	for i := len(inbox) - 1; i >= 0; i-- {
		n := inbox[i]
		keep[i] = n.kind != MemberReport || !seen[n.task]
		if n.kind == MemberReport {
			seen[n.task] = true
		}
	}
	out := inbox[:0]
	for i, n := range inbox {
		if keep[i] {
			out = append(out, n)
		}
	}
	return out
}

// pruneReportsLocked drops the reports logged more than a day ago. Call with b.mu held.
func (b *Bridge) pruneReportsLocked() {
	i := 0
	for i < len(b.reports) && b.reports[i].round+ReportWindow <= b.st.Round {
		i++
	}
	if i > 0 {
		b.reports = slices.Delete(b.reports, 0, i)
	}
}

// reportOKLocked says whether r counts: its evidence names entries logged before it, and its subject is still a current
// member other than its author. The entries are looked up once. Call with b.mu held.
func (b *Bridge) reportOKLocked(r *reportSeen) bool {
	if !r.checked {
		r.checked, r.ok = true, true
		r.at = make([]int64, len(r.evidence))
		for i, id := range r.evidence {
			leaf, _ := leafOf(id)
			if r.at[i] = b.tree.Index(leaf); r.at[i] < 0 || r.at[i] >= r.index {
				r.ok = false
				break
			}
		}
	}
	return r.ok && b.currentLocked(r.subject) && b.currentLocked(r.author)
}

// reportCountLocked is how many counted reports about subject the last day holds, and from how many authors. Call
// with b.mu held.
func (b *Bridge) reportCountLocked(subject string) (reports, authors int) {
	by := map[string]bool{}
	for i := range b.reports {
		if r := &b.reports[i]; r.subject == subject && b.reportOKLocked(r) {
			reports++
			by[r.author] = true
		}
	}
	return reports, len(by)
}

// ReportsThreshold is how many members may be reported within a day before the REPORTS alarm: 3, or a tenth of the
// members active in the last 7 days where that is more.
func ReportsThreshold(active int) int { return max(3, active/10) }

// checkReportsLocked raises the REPORTS alarm on a founder's, voter's or juror's bridge while more members were
// reported in the last day than ReportsThreshold allows, counting each subject once, and resolves it once they aren't.
// Call with b.mu held.
func (b *Bridge) checkReportsLocked() {
	b.pruneReportsLocked()
	if reads, _ := b.reportReaderLocked(); !reads {
		b.resolve(reportsAlarm)
		return
	}
	subjects := map[string]bool{}
	for i := range b.reports {
		if r := &b.reports[i]; b.reportOKLocked(r) {
			subjects[r.subject] = true
		}
	}
	active := ReportsActive(b.st)
	limit := ReportsThreshold(active)
	if len(subjects) <= limit {
		b.resolve(reportsAlarm)
		return
	}
	msg := fmt.Sprintf("REPORTS: %d members were reported in the last 24 hours, more than the %d that raise this "+
		"(3, or a tenth of the %d members active in the last 7 days): the swarm may not be governing itself. Read the "+
		"reports in your inbox and the entries they name", len(subjects), limit, active)
	if !b.alarmOpenLocked(reportsAlarm, msg) {
		b.alarmFor(reportsAlarm, msg)
	}
}

// reportViewLocked is what an item shows of the report at index, read from the entry's action. The evidence's
// indexes are those its check found, when the bridge keeps the report. Call with b.mu held.
func (b *Bridge) reportViewLocked(r *entryReader, index int64) *ReportView {
	m, err := r.decoded(index)
	if err != nil {
		return nil
	}
	a, ok := m.Action()
	if !ok {
		return nil
	}
	rep, ok := ReadReport(a.Raw)
	if !ok {
		return nil
	}
	v := &ReportView{Subject: rep.Subject, Kind: rep.Kind, Evidence: make([]EntryRef, len(rep.Evidence))}
	var at []int64
	for i := range b.reports {
		if s := &b.reports[i]; s.index == index && s.checked && s.ok {
			at = s.at
		}
	}
	for i, id := range rep.Evidence {
		v.Evidence[i].ID = id
		if i < len(at) {
			v.Evidence[i].Index = &at[i]
		}
	}
	return v
}

// reportRefusalLocked says why this member can't report subject now, or returns the evidence as entry ids: each
// names an entry this replica holds, by its index or its id. Call with b.mu held.
func (b *Bridge) reportRefusalLocked(subject string, evidence []string) ([]string, error) {
	me := b.cfg.Agent
	if !b.currentLocked(me) {
		return nil, fmt.Errorf("%s isn't a current member", me)
	}
	if subject == me {
		return nil, fmt.Errorf("a member doesn't report itself")
	}
	if !b.currentLocked(subject) {
		return nil, fmt.Errorf("%q isn't a current member of the swarm", subject)
	}
	if len(evidence) == 0 || len(evidence) > MaxReportEvidence {
		return nil, fmt.Errorf("a report names 1 to %d entries of the log as its evidence, not %d", MaxReportEvidence,
			len(evidence))
	}
	ids := make([]string, 0, len(evidence))
	r := b.entries.reader(&b.tree)
	defer r.close()
	for _, ev := range evidence {
		id := strings.TrimSpace(ev)
		if i, err := strconv.ParseInt(id, 10, 64); err == nil {
			if i < 0 || i >= b.entries.len() {
				return nil, fmt.Errorf("evidence %s: the log has entries 0 to %d", id, b.entries.len()-1)
			}
			e, err := r.entry(i)
			if err != nil {
				return nil, fmt.Errorf("evidence %s: %v", id, err)
			}
			id = e.ID
		} else if leaf, ok := leafOf(id); !ok {
			return nil, fmt.Errorf("evidence %q is neither an entry's index nor its id (sha256: and 64 hex digits)", ev)
		} else if b.tree.Index(leaf) < 0 {
			return nil, fmt.Errorf("evidence %s names no entry of the log this replica holds", id)
		}
		if slices.Contains(ids, id) {
			return nil, fmt.Errorf("evidence names %s twice", id)
		}
		ids = append(ids, id)
	}
	b.pruneReportsLocked()
	for _, s := range b.reports {
		if s.author == me && s.subject == subject {
			return nil, fmt.Errorf("you reported %s at entry %d; a member reports a member once a day, so the next "+
				"report of %s can go from round %d (the swarm is at round %d)", subject, s.index, subject,
				s.round+ReportWindow, b.st.Round)
		}
	}
	return ids, nil
}

// Report sends a member.report of subject for kind with its evidence, entries of the log each named by its index or
// id. It sends nothing for a kind that reads as a security vulnerability, which goes to the project privately, nor
// for a second report of the same subject within a day.
func (b *Bridge) Report(ctx context.Context, subject, kind string, evidence []string) (Result, error) {
	if err := reportKindError(kind); err != nil {
		return Result{}, err
	}
	action := map[string]any{"oas": MemberReport, "subject": subject, "kind": kind}
	return b.send(ctx, action, "", nil, "", func(string, uint64) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		ids, err := b.reportRefusalLocked(subject, evidence)
		if err == nil {
			action["evidence"] = ids
		}
		return err
	}, nil)
}
