package state

import (
	"slices"
	"testing"
)

// TestAuditors7ReadsSayWhatTheRulesRefuse checks SendRefusal's auditor's role and CanAudit against claims,
// submissions and task.audit themselves, from an auditor, another auditor and a member who audits nothing, before the
// draw, at it and after the answer, and the roles and auditors a bridge reads.
func TestAuditors7ReadsSayWhatTheRulesRefuse(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	v := c.world("all", 1, func(g *Genesis) { g.Rules = 6 })
	if err := v.st.CanAudit(v.by["m00"].id, "t-none"); err == nil ||
		err.Error() != "rules 6 reads no task.audit; rules 7 does" {
		t.Fatalf("CanAudit under rules 6: %v", err)
	}
	mustOK(t, v.apply(v.by["m00"], auditAct("t-none", "pass"), "")) // kept and not read: the bridge refuses it alone
	if v.st.Auditors() != nil || v.st.AuditorRole(v.by["m00"].id) != "" {
		t.Fatal("rules 6 has auditors")
	}

	w := c.auditWorld(6, "open-public", nil)
	m0, m4 := w.by["m00"], w.by["m04"]
	w.appoint("m04", "m05")
	if got := w.st.Auditors(); !slices.Equal(got, []string{"m04", "m05"}) {
		t.Fatalf("Auditors: %v", got)
	}
	if role, agent := w.st.AuditRole(w.principal(m4)); role != "auditor" || agent != "m04" {
		t.Fatalf("AuditRole of m04's principal: %q, %q", role, agent)
	}
	if role, agent := w.st.AuditRole(w.principal(m0)); role != "" || agent != "" {
		t.Fatalf("AuditRole of m00's principal: %q, %q", role, agent)
	}
	if w.st.AuditorRole("m04") != "auditor" || w.st.AuditorRole("m00") != "" {
		t.Fatalf("AuditorRole: %q, %q", w.st.AuditorRole("m04"), w.st.AuditorRole("m00"))
	}
	sameRefusal(t, w.st.SendRefusal(m4.id, "task.claim"), w.claimBy(m4, w.newTask()))
	sameRefusal(t, w.st.SendRefusal(m4.id, "task.submit"), w.apply(m4, map[string]any{"oas": "task.submit"}, ""))
	if err := w.st.SendRefusal(m4.id, "task.review"); err != nil {
		t.Fatalf("SendRefusal of a review from an auditor: %v", err)
	}
	if err := w.st.SendRefusal(m0.id, "task.claim"); err != nil {
		t.Fatalf("SendRefusal of a claim from a member who audits nothing: %v", err)
	}

	tid, _ := w.acceptLogged(m0)
	sameRefusal(t, w.st.CanAudit(m4.id, tid), w.apply(m4, auditAct(tid, "pass"), ""))
	a := w.drawn(tid)
	x, y := w.by[a.Auditor], w.by["m04"]
	if x == y {
		y = w.by["m05"]
	}
	if !w.st.Tasks[tid].Audit.Open() {
		t.Fatalf("Open of the drawn audit: %+v", w.st.Tasks[tid].Audit)
	}
	sameRefusal(t, w.st.CanAudit(y.id, tid), w.apply(y, auditAct(tid, "pass"), ""))
	sameRefusal(t, w.st.CanAudit(m0.id, tid), w.apply(m0, auditAct(tid, "pass"), ""))
	sameRefusal(t, w.st.CanAudit(x.id, "t-none"), w.apply(x, auditAct("t-none", "pass"), ""))
	sameRefusal(t, w.st.CanAudit(x.id, tid), nil)
	mustOK(t, w.apply(x, auditAct(tid, "pass"), ""))
	if w.st.Tasks[tid].Audit.Open() {
		t.Fatalf("Open of the answered audit: %+v", w.st.Tasks[tid].Audit)
	}
	sameRefusal(t, w.st.CanAudit(x.id, tid), w.apply(x, auditAct(tid, "pass"), ""))
}

// TestAuditors7ReadsCheckTheSeatAndTheHoldFirst checks that SendRefusal and CanAudit refuse an auditor seated as a
// juror, or held, in the words Apply refuses it with: the seat, then the hold, then the auditor's role.
func TestAuditors7ReadsCheckTheSeatAndTheHoldFirst(t *testing.T) {
	c := &vctx{t: t, p: profiles()[0]}
	w := c.auditWorld(6, "open-public", map[string]any{"auditors": Auditors{Permille: 1000,
		WindowRounds: 3 * DayRounds}})
	w.appoint("m04", "m05")
	tid, _ := w.acceptLogged(w.by["m00"])
	x := w.by[w.drawn(tid).Auditor]
	w.seatJuror(x.id, "")
	sameRefusal(t, w.st.SendRefusal(x.id, "task.claim"), w.claimBy(x, w.newTask()))
	sameRefusal(t, w.st.CanAudit(x.id, tid), w.apply(x, auditAct(tid, "pass"), ""))

	h := c.auditWorld(8, "small-trusted", map[string]any{"auditors": Auditors{Permille: 1000,
		WindowRounds: HourRounds}, "window": Window{Min: 2 * HourRounds, Max: 2 * DayRounds}})
	h.jurors("m00", "m01", "m02")
	h.posted()
	h.appoint("m06", "m07")
	tid, _ = h.acceptLogged(h.by["m03"])
	x = h.by[h.drawn(tid).Auditor]
	pid := h.removal(h.founder, x.id)
	mustOK(t, h.vote(h.by["m00"], pid, "yes"))
	h.heldBy(x.id, pid, h.st.Round)
	sameRefusal(t, h.st.SendRefusal(x.id, "task.claim"), h.claimBy(x, h.newTask()))
	sameRefusal(t, h.st.SendRefusal(x.id, "task.submit"), h.apply(x, map[string]any{"oas": "task.submit"}, ""))
	sameRefusal(t, h.st.CanAudit(x.id, tid), h.apply(x, auditAct(tid, "pass"), ""))
}
