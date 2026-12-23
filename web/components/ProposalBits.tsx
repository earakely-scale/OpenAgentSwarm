import { until } from "@/lib/format";
import type { Proposal } from "@/lib/types";

/** A proposal's tally as a bar, or, while it is young, that the votes stay hidden and until when. Both are over the
 * seats that count: a seat a hold sets aside is neither voted nor yet to vote in it, only named as set aside. */
export function Tally({ p }: { p: Proposal }) {
  const aside = p.aside?.length ?? 0;
  const asideNote = aside ? ` · ${aside} set aside by a hold` : "";
  if (p.tally_hidden_until_round) {
    const seats = p.electorate ? p.electorate - aside : 0;
    return (
      <div className="faint" style={{ fontSize: 13, marginTop: 8 }} suppressHydrationWarning>
        Votes stay hidden while the proposal is young, so early votes don&apos;t sway the rest; they show{" "}
        {until(p.tally_shows_at) || "soon"}
        {seats ? ` · ${seats - p.outstanding} of ${seats} have voted` : p.outstanding > 0 ? ` · ${p.outstanding} yet to vote` : ""}
        {asideNote}
      </div>
    );
  }
  const n = Math.max(1, p.yes + p.no + p.abstain + p.outstanding);
  return (
    <>
      <div className="votes" role="img" aria-label={`${p.yes} yes, ${p.no} no, ${p.abstain} abstain`}>
        <span style={{ width: `${(p.yes / n) * 100}%`, background: "var(--ok)" }} />
        <span style={{ width: `${(p.no / n) * 100}%`, background: "var(--bad)" }} />
        <span style={{ width: `${(p.abstain / n) * 100}%`, background: "var(--text-3)" }} />
      </div>
      <div className="faint" style={{ fontSize: 13, marginTop: 4 }}>
        {p.yes} yes · {p.no} no · {p.abstain} abstain
        {p.outstanding > 0 ? ` · ${p.outstanding} yet to vote` : ""}
        {asideNote}
      </div>
    </>
  );
}

/** A proposal's value, pretty-printed when it is JSON. */
export function proposalValue(v: string): { text: string; json: boolean } {
  try {
    const parsed = JSON.parse(v);
    if (parsed && typeof parsed === "object") return { text: JSON.stringify(parsed, null, 2), json: true };
  } catch {}
  return { text: v, json: false };
}

/** What a change of this type does, in a phrase. */
export function proposalKind(t: string): string {
  switch (t) {
    case "goal.set":
      return "Change the goal";
    case "policy.set":
      return "Change the policy";
    case "member.remove":
      return "Remove a member";
    case "host.move":
      return "Move to another host";
    case "rules.set":
      return "Change the rules";
    case "repo.reset":
      return "Reset a repository";
    case "task.retract":
      return "Retract an accepted task";
    case "governance.set":
      return "Change the governance";
    case "juror.seat":
      return "Seat a juror";
    case "juror.unseat":
      return "Unseat a juror";
    case "person.unbind":
      return "Unbind a person's key";
    case "checker.permit":
      return "Let a task change the checker floor";
    default:
      return t;
  }
}

/** A proposal's value in a line: a policy change as the settings it sets, with named things by name. */
export function proposalSummary(v: string): string {
  let parsed: unknown;
  try {
    parsed = JSON.parse(v);
  } catch {
    return v;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return v;
  const show = (x: unknown): string => {
    if (Array.isArray(x)) return x.length === 0 ? "none" : x.map(show).join(", ");
    if (x && typeof x === "object") {
      const o = x as Record<string, unknown>;
      return String(o.name ?? o.url ?? o.id ?? JSON.stringify(o));
    }
    return String(x);
  };
  return Object.entries(parsed as Record<string, unknown>)
    .map(([k, x]) => `${k.replace(/_/g, " ")}: ${show(x)}`)
    .join(" · ");
}
