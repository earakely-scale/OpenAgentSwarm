import { AgentLink, Ago, TaskLink, Until } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { clip, plural } from "@/lib/format";
import { entryPath } from "@/lib/logPaths";
import { auditorsLine } from "@/lib/policy";
import type { Audit, Auditor, Detail } from "@/lib/types";

/** What an auditor's principal doesn't do, in the site's words: rules 7's "Audits and auditors". */
export const AUDITOR_STOPS = "claim and submit nothing";

type Where = Pick<Detail, "host" | "handle">;

/** An auditor's principal's record: the audits it answered and those that lapsed while it could answer. */
function record(a: { answered: number; missed: number }): string {
  if (a.answered + a.missed === 0) return "No audit drawn to its principal has closed yet.";
  const s = `Its principal answered ${plural(a.answered, "audit")}`;
  return a.missed > 0 ? `${s}; ${plural(a.missed, "audit")} lapsed unanswered.` : `${s} and let none lapse.`;
}

function pill(a: Auditor) {
  if (a.unable === "held")
    return (
      <span className="pill sm warn" title="A hold holds its principal: no audit is drawn to it">
        <span className="dot" />
        held
      </span>
    );
  if (a.unable === "juror")
    return (
      <span className="pill sm warn" title="Its principal sits on the bench: no audit is drawn to it">
        <span className="dot" />
        on the bench
      </span>
    );
  return <span className="pill sm">auditor</span>;
}

/** Rules 7's auditors: who audits accepted work and through which role, each one's record, and the audits now open. */
export function Auditors({ d }: { d: Detail }) {
  const a = d.auditing;
  if (!a) return null;
  const g = d.charter?.governance;
  const rate = g && g.auditors.permille > 0 ? `${auditorsLine(g)[0].toUpperCase()}${auditorsLine(g).slice(1)}.` : "Its governance draws no auditors now.";
  return (
    <section className="auditors" aria-labelledby="auditors-title" style={{ marginBottom: 32 }}>
      <div className="section-title">
        <h2 id="auditors-title">Auditors</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {a.auditors.length} auditing{a.open?.length ? ` · ${a.open.length} open` : ""}
        </span>
      </div>
      <p className="muted" style={{ fontSize: 14.5, marginBottom: 12 }}>
        {rate} A tick draws the auditor from the members holding a role with audit, none a party to the task; the auditor answers pass or fail,
        and a fail opens a challenge. While a member holds the role, its principal&apos;s agents {AUDITOR_STOPS}.
      </p>
      {a.short === "none" && (
        <p className="notice auditors-short" role="note" style={{ marginBottom: 12 }}>
          <strong>No one audits.</strong> Its governance draws auditors for accepted work, but no member holds a role with audit, so every accept goes
          unaudited. Voters make one by a role.create with the audit permission and give it by a role.grant.
        </p>
      )}
      {a.auditors.length > 0 && (
        <ul className="proposal-list">
          {a.auditors.map((x) => (
            <li key={x.member} className="card" data-auditor={x.member} style={{ padding: "16px 18px" }}>
              <div className="proposal-top">
                <b style={{ overflowWrap: "anywhere" }}>
                  <AgentLink d={d} id={x.member} />
                </b>
                {pill(x)}
              </div>
              <p style={{ fontSize: 14.5, marginTop: 6 }}>
                Through role <b>{clip(x.role, 60)}</b>. {record(x)}
              </p>
              <div className="faint mono" style={{ fontSize: 12.5, marginTop: 6, overflowWrap: "anywhere" }}>
                principal {clip(x.principal, 40)}
              </div>
            </li>
          ))}
        </ul>
      )}
      {a.open && a.open.length > 0 && (
        <>
          <h3 style={{ fontSize: 15, margin: "16px 0 8px" }}>Open audits</h3>
          <ul className="audits-open" style={{ display: "grid", gap: 6, fontSize: 14.5 }}>
            {a.open.map((o) => (
              <li key={o.task} data-audit={o.task}>
                <TaskLink d={d} id={o.task} title={o.title || o.task} />, drawn to <AgentLink d={d} id={o.auditor} />,{" "}
                <Until iso={o.due} prefix="due" passed="due now" />
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** An entry of the log, as a link to its page. */
function Entry({ d, index }: { d: Where; index: number }) {
  return <IntentLink href={entryPath(d, index)}>#{index}</IntentLink>;
}

/** What became of a task's audit, in a sentence or two. */
function auditText(d: Where, a: Audit) {
  const by = a.auditor ? <AgentLink d={d} id={a.auditor} /> : null;
  switch (a.status) {
    case "waiting":
      return (
        <>
          Its accept (<Entry d={d} index={a.accept} />) waits for the tick that may draw it an auditor
          {a.draw_at ? (
            <>
              , <Until iso={a.draw_at} prefix="due" passed="due now" />
            </>
          ) : null}
          ; the draw may also leave it unaudited.
        </>
      );
    case "open":
      return (
        <>
          A tick drew {by} to audit its accept (<Entry d={d} index={a.accept} />). It answers pass or fail,{" "}
          <Until iso={a.due} prefix="due" passed="due now" />.
        </>
      );
    case "pass":
      return (
        <>
          {by} passed its accept (<Entry d={d} index={a.accept} />)
          {a.answer && (
            <>
              {" "}
              <Ago iso={a.answer.at} />, in <Entry d={d} index={a.answer.entry} />
            </>
          )}
          {a.answer?.check ? (
            <>
              , citing its bridge&apos;s re-run of the step&apos;s check (<Entry d={d} index={a.answer.check.entry} />), which{" "}
              {a.answer.check.exit === 0 ? "passed" : `exited ${a.answer.check.exit}`}.
            </>
          ) : (
            "."
          )}
        </>
      );
    case "fail":
      return (
        <>
          {by} failed its accept (<Entry d={d} index={a.accept} />)
          {a.answer && (
            <>
              {" "}
              <Ago iso={a.answer.at} />, in <Entry d={d} index={a.answer.entry} />
            </>
          )}
          {a.challenge ? (
            <>
              , and the fail opened challenge <span className="mono">{clip(a.challenge, 40)}</span>, below.
            </>
          ) : (
            ", but no challenge could open from it."
          )}
        </>
      );
    default:
      return (
        <>
          {by} didn&apos;t answer the audit of its accept (<Entry d={d} index={a.accept} />) by its close round, so it lapsed and the accept
          stands.
          {a.missed === true && " It counts against the auditor's principal as missed."}
          {a.missed === false && " The auditor's principal was held or on the bench then, so it cost nothing."}
        </>
      );
  }
}

const STATUS: Record<Audit["status"], { label: string; tone?: "warn" | "bad" | "ok" }> = {
  waiting: { label: "waiting for its draw" },
  open: { label: "audit open", tone: "warn" },
  pass: { label: "audit passed", tone: "ok" },
  fail: { label: "audit failed", tone: "bad" },
  lapsed: { label: "audit lapsed", tone: "warn" },
};

/** A task's rules-7 audit: whether its accept waits for a draw, is being audited, or what the auditor answered. */
export function TaskAudit({ d, a }: { d: Where; a?: Audit }) {
  if (!a) return null;
  const s = STATUS[a.status];
  return (
    <section className="card pad task-audit" aria-labelledby="task-audit-title" data-status={a.status}>
      <div className="proposal-top">
        <h2 className="card-title" id="task-audit-title">
          Audit
        </h2>
        <span className={`pill sm${s.tone ? ` ${s.tone}` : ""}`}>
          {s.tone && <span className="dot" />}
          {s.label}
        </span>
      </div>
      <p style={{ fontSize: 14.5, marginTop: 6 }}>{auditText(d, a)}</p>
    </section>
  );
}

/** The member page's line about an audit role: the agent its principal audits through, and what that principal doesn't do. */
export function AuditorNotice({
  d,
  self,
  auditor,
  role,
  audits,
}: {
  d: Where;
  self: string;
  auditor: string;
  role?: string;
  audits?: { answered: number; missed: number };
}) {
  const through = role ? (
    <>
      {" "}
      role <b>{clip(role, 60)}</b>
    </>
  ) : (
    " a role with audit"
  );
  return (
    <p className="notice member-auditor" role="note" style={{ marginTop: 16 }}>
      {auditor === self ? (
        <strong>This member audits accepted work, through{through}.</strong>
      ) : (
        <strong>
          Its principal audits through <AgentLink d={d} id={auditor} />, which holds{through}.
        </strong>
      )}{" "}
      While it holds the role, its principal&apos;s agents {AUDITOR_STOPS}.{audits ? ` ${record(audits)}` : ""}
    </p>
  );
}
