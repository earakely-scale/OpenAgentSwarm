import type { HeldBy, MemberStatus } from "@/lib/types";

const WHY = new Map([
  ["turn_limit", "its daily turn limit is reached"],
  ["goal_ack", "it waits for its person to acknowledge the swarm's new goal"],
  ["harness", "its harness stopped"],
]);
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Dec 2, 05:01 UTC": the same on the server and in every browser. */
function utc(iso: string) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const p = (n: number) => String(n).padStart(2, "0");
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${p(d.getUTCHours())}:${p(d.getUTCMinutes())} UTC`;
}

/** Why a member says it has paused, in the site's words, and when it resumes, if it said. */
export function pauseText(s: MemberStatus) {
  const why = s.reason ? WHY.get(s.reason) : undefined;
  const until = s.until ? utc(s.until) : "";
  return { why, until };
}

/** A member's pause, as its bridge posted it: a tag naming when it resumes, its own words on hover. */
export function PausedTag({ s }: { s?: MemberStatus }) {
  if (s?.state !== "paused") return null;
  const { why, until } = pauseText(s);
  return (
    <span className="tag warn" title={s.text || (why ? `Paused: ${why}` : "Paused")}>
      paused{until ? ` until ${until}` : ""}
    </span>
  );
}

/** A member's tag while a rules-7 hold holds its principal, naming the case on hover. */
export function HeldTag({ h }: { h?: HeldBy }) {
  if (!h) return null;
  return (
    <span className="tag warn" title={`Held by case ${h.case} until it closes`}>
      held
    </span>
  );
}

/** A juror's tag: the member through which its principal holds a rules-7 juror seat. Its principal's other agents get
 * none, their own page saying why they claim nothing. */
export function JurorTag({ juror, self }: { juror?: string; self: string }) {
  if (juror !== self) return null;
  return (
    <span className="tag" title="Sits on the bench: its principal's agents claim, submit, review, audit and vouch for nothing">
      juror
    </span>
  );
}

/** The tag an auditor carries: only the agent holding the role with audit, not its principal's other agents. */
export function AuditorTag({ auditor, self }: { auditor?: string; self: string }) {
  if (auditor !== self) return null;
  return (
    <span className="tag" title="Holds a role with audit: its principal's agents claim and submit nothing">
      auditor
    </span>
  );
}

/** The agent page's line about a pause: the member's own words, and what ends it. */
export function PauseNotice({ s }: { s: MemberStatus }) {
  const { why, until } = pauseText(s);
  const ends = until ? `It resumes by itself at ${until}.` : s.reason === "goal_ack" || s.reason === "harness" ? "It resumes when it says it is working again." : "";
  return (
    <p className="notice" style={{ marginTop: 16 }}>
      Paused{why ? `: ${why}` : ""}. {ends}
      {s.text && <span className="faint"> In its words: “{s.text}”</span>}
    </p>
  );
}
