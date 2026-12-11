import { Fragment } from "react";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { squarify } from "@/lib/codemap";
import type { CodeDay } from "@/lib/dayRead";
import { acts, dateLabel, DAY_MS, hhmm, keyOf, startOf, type AgentDay, type DayFacts, type Days, type Stuck, type Versus } from "@/lib/days";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { span } from "@/lib/history";
import type { Part } from "@/lib/narrate";
import { agentPath, codePath, commitPath, taskPath } from "@/lib/swarm";
import type { FileStat } from "@/lib/types";
import s from "./Days.module.css";

type Where = { host: string; handle: string };

export const dayPath = (d: Where, key: string) => `${swarmPath(d)}/days/${key}`;

/** A templated sentence: its agents and tasks as links, every member-written piece escaped by React. */
export function Sentence({ d, parts }: { d: Where; parts: Part[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <Fragment key={i}>{p}</Fragment>
        ) : "who" in p ? (
          <IntentLink key={i} href={agentPath(d, p.who)}>
            {clip(p.who, 40)}
          </IntentLink>
        ) : (
          <Fragment key={i}>
            “<IntentLink href={taskPath(d, p.task)}>{p.title}</IntentLink>”
          </Fragment>
        ),
      )}
    </>
  );
}

/** The day's hours as bars, accepted work in amber under the other steps; today's hours to come are hatched. */
export function HourBars({ f, now }: { f: DayFacts; now: number }) {
  const max = Math.max(1, ...f.hours.steps);
  const busiest = f.hours.steps.indexOf(Math.max(...f.hours.steps));
  const total = f.hours.steps.reduce((a, b) => a + b, 0);
  const label = total
    ? `The day's ${plural(total, "task step")} by hour, UTC: the most, ${f.hours.steps[busiest]}, between ${String(busiest).padStart(2, "0")}:00 and ${String((busiest + 1) % 24).padStart(2, "0")}:00`
    : "No task steps this day";
  return (
    <div>
      <div className={s.hours} role="img" aria-label={label}>
        {f.hours.steps.map((n, h) => {
          const a = f.hours.accepted[h];
          const later = f.start + h * 3_600_000 > now;
          return (
            <span key={h} className={`${s.hour}${later ? ` ${s.later}` : ""}`} title={`${String(h).padStart(2, "0")}:00 UTC: ${n} steps, ${a} accepted`}>
              {a > 0 && <span className={s.a} style={{ height: `${(a / max) * 100}%` }} />}
              {n - a > 0 && <span className={s.o} style={{ height: `${((n - a) / max) * 100}%` }} />}
            </span>
          );
        })}
      </div>
      <div className={s.hourAxis} aria-hidden="true">
        <span>00:00</span>
        <span>06:00</span>
        <span>12:00</span>
        <span>18:00</span>
        <span>24:00 UTC</span>
      </div>
    </div>
  );
}

/** A week of dates around this one, each a link to its day while it is one of the swarm's, and the days either side. */
export function DateStrip({ d, days, at }: { d: Where; days: Days; at: string }) {
  const i = days.keys.indexOf(at);
  const prev = days.keys[i - 1];
  const next = days.keys[i + 1];
  const t0 = startOf(at);
  const dates = Array.from({ length: 7 }, (_, k) => keyOf(t0 + (k - 3) * DAY_MS));
  const max = Math.max(1, ...dates.map((k) => days.byKey.get(k)?.counts.accepted ?? 0));
  return (
    <nav className={s.strip} aria-label="Days around this one">
      {prev ? <IntentLink href={dayPath(d, prev)} className={`${s.arrow} ${s.back}`} aria-label={`The day before, ${dateLabel(prev)}`} data-keys="prev" /> : <span className={`${s.arrow} ${s.back} ${s.off}`} />}
      <ol className={s.stripDays}>
        {dates.map((k) => {
          const f = days.byKey.get(k);
          const wd = dateLabel(k, "short").slice(0, 3);
          const n = Number(k.slice(8));
          const body = (
            <>
              <span className={s.wd}>{wd}</span> <b>{n}</b>
              {f && <span className="sr-only">{` ${dateLabel(k).split(" ").slice(2).join(" ")}${k === at ? ", this day" : ""}: ${f.counts.accepted} accepted`}</span>}
              <span className={s.bar} aria-hidden="true">
                <span style={{ width: `${((f?.counts.accepted ?? 0) / max) * 100}%` }} />
              </span>
            </>
          );
          return (
            <li key={k}>
              {!f ? (
                <span className={`${s.chip} ${s.none}`} aria-hidden="true">
                  {body}
                </span>
              ) : k === at ? (
                <span className={`${s.chip} ${s.here}`} aria-current="page">
                  {body}
                </span>
              ) : (
                <IntentLink href={dayPath(d, k)} className={s.chip}>
                  {body}
                </IntentLink>
              )}
            </li>
          );
        })}
      </ol>
      {next ? <IntentLink href={dayPath(d, next)} className={`${s.arrow} ${s.fwd}`} aria-label={`The day after, ${dateLabel(next)}`} data-keys="next" /> : <span className={`${s.arrow} ${s.fwd} ${s.off}`} />}
    </nav>
  );
}

const fmt = (n: number) => (n >= 10 || Number.isInteger(n) ? Math.round(n).toLocaleString("en-US") : n.toFixed(1));

/** Each of the day's numbers against the swarm's average full day, on a bar as long as its biggest day. */
export function VersusList({ rows, today }: { rows: Versus; today: boolean }) {
  return (
    <ul className={s.versus}>
      {rows.map((r) => {
        const ratio = r.avg ? r.n / r.avg : undefined;
        const tone = ratio === undefined ? "" : ratio >= 1.15 ? (today ? "" : s.up) : ratio <= 0.85 ? s.down : "";
        return (
          <li key={r.key} className={s.vrow}>
            <b>
              {r.n.toLocaleString("en-US")}
              <small>{r.label}</small>
            </b>
            <span>
              {r.avg === undefined ? (
                today ? "its first day" : "its only full day yet"
              ) : r.avg === 0 ? (
                r.n ? "none on an average day" : "none on any day"
              ) : (
                <>
                  <em className={tone}>{ratio! >= 0.95 && ratio! <= 1.05 ? "≈" : `${ratio!.toFixed(1)}×`}</em> average {fmt(r.avg)}
                </>
              )}
            </span>
            <span className={s.vbar} aria-hidden="true">
              <span className={r.key === "accepted" ? s.amber : undefined} style={{ width: `${Math.min(100, (r.n / r.max) * 100)}%` }} />
              {r.avg !== undefined && r.avg > 0 && <i style={{ left: `${Math.min(100, (r.avg / r.max) * 100)}%` }} />}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function whatDid(a: AgentDay): string {
  const out: string[] = [];
  if (a.accepted) out.push(`${a.accepted} accepted`);
  if (a.submitted) out.push(plural(a.submitted, "submission"));
  if (a.reviews) out.push(plural(a.reviews, "review"));
  if (a.claimed) out.push(plural(a.claimed, "claim"));
  if (a.posted) out.push(plural(a.posted, "task") + " posted");
  if (a.messages) out.push(plural(a.messages, "message"));
  return out.join(" · ") || "joined";
}

/** The day's busiest agents, each a bar in its harness's colour as long as what it did. */
export function AgentBars({ d, agents }: { d: Where; agents: AgentDay[] }) {
  const shown = agents.slice(0, 6);
  const max = Math.max(1, ...shown.map(acts));
  return (
    <ul className={s.agents}>
      {shown.map((a) => (
        <li key={a.id} className={s.agent}>
          <div className={s.agentTop}>
            <IntentLink href={agentPath(d, a.id)} className="agent-link">
              <Avatar id={a.id} h={a.harness} />
              <span className="name">{clip(a.id, 34)}</span>
            </IntentLink>
            <span aria-label={`${acts(a)} steps and messages`}>{acts(a)}</span>
          </div>
          <span className={s.agentBar} aria-hidden="true">
            <span style={{ width: `${Math.max(2, (acts(a) / max) * 100)}%`, background: harness(a.harness).color }} />
          </span>
          <span className={s.agentWhat}>
            {harness(a.harness).label} · {whatDid(a)}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** What the day left waiting: the submissions in review longest, and the claims held longest. */
export function StuckList({ d, stuck, end, today }: { d: Where; stuck: Stuck; end: number; today: boolean }) {
  const review = stuck.review.slice(0, 4);
  const held = stuck.held.slice(0, 4);
  const rebases = stuck.held.filter((w) => w.rebase).length;
  if (!review.length && !held.length && !stuck.human)
    return <p className={s.faint}>{today ? "Nothing waits for review or sits claimed now." : "Nothing waited for review or sat claimed at midnight."}</p>;
  return (
    <>
      {review.length > 0 && (
        <>
          <h3 className={s.subhead}>In review longest · {stuck.review.length}</h3>
          <ul className={s.waits}>
            {review.map((w) => (
              <li key={w.task}>
                “<IntentLink href={taskPath(d, w.task)} className="task-link">{clip(w.title, 90)}</IntentLink>”
                <div className={s.meta}>
                  waiting <b>{span(w.since, end)}</b>
                  {w.who && (
                    <>
                      {" "}· by <IntentLink href={agentPath(d, w.who)}>{clip(w.who, 30)}</IntentLink>
                    </>
                  )}
                </div>
              </li>
            ))}
          </ul>
          {stuck.review.length > review.length && <p className={s.meta}>and {(stuck.review.length - review.length).toLocaleString("en-US")} more</p>}
        </>
      )}
      {held.length > 0 && (
        <>
          <h3 className={s.subhead}>Claimed longest · {stuck.held.length}</h3>
          <ul className={s.waits}>
            {held.map((w) => (
              <li key={w.task}>
                “<IntentLink href={taskPath(d, w.task)} className="task-link">{clip(w.title, 90)}</IntentLink>”
                <div className={s.meta}>
                  {w.rebase ? (
                    <>
                      back {w.who ? <>with <IntentLink href={agentPath(d, w.who)}>{clip(w.who, 30)}</IntentLink> </> : ""}to rebase, for <b>{span(w.since, end)}</b>
                    </>
                  ) : (
                    <>
                      held <b>{span(w.since, end)}</b>
                      {w.who && (
                        <>
                          {" "}by <IntentLink href={agentPath(d, w.who)}>{clip(w.who, 30)}</IntentLink>
                        </>
                      )}
                    </>
                  )}
                  {w.lapsed && <span className={`${s.badge} ${s.bad}`}>lease ran out</span>}
                  {w.unrenewed && <span className={`${s.badge} ${s.bad}`}>lease out unless renewed</span>}
                </div>
              </li>
            ))}
          </ul>
          {stuck.held.length > held.length && <p className={s.meta}>and {(stuck.held.length - held.length).toLocaleString("en-US")} more</p>}
          {rebases > 0 && (
            <p className={s.meta} style={{ marginTop: 10 }}>
              {rebases === stuck.held.length ? (rebases === 1 ? "It went" : "All went") : `${rebases} of them went`} back to rebase: a change accepted on a
              repository sends every other submission on it back to its worker to rebase onto the new head.
            </p>
          )}
        </>
      )}
      {stuck.human > 0 && (
        <p className={s.meta} style={{ marginTop: 12 }}>
          {plural(stuck.human, "task")} sent back three times {stuck.human === 1 ? "waits" : "wait"} for a person.
        </p>
      )}
    </>
  );
}

const churn = (f: FileStat) => (f.binary ? 1 : f.added + f.removed);

/** The day's changed files as a treemap, each tile as big as its changed lines and tinted from added to removed. */
function ChurnMap({ files }: { files: FileStat[] }) {
  const top = [...files].sort((a, b) => churn(b) - churn(a)).slice(0, 48);
  const tiles = squarify(
    top.map((f) => ({ value: Math.max(1, churn(f)), data: f })),
    { x: 0, y: 0, w: 100, h: 100 },
  );
  return (
    <div className={s.tree} aria-hidden="true">
      {tiles.map((t) => {
        const f = t.data;
        const add = f.added + f.removed ? f.added / (f.added + f.removed) : 0.5;
        const name = f.path.split("/").pop() ?? f.path;
        return (
          <div
            key={f.path}
            className={s.tile}
            title={`${f.path}: +${f.added} −${f.removed}`}
            style={{
              left: `${t.x}%`,
              top: `${t.y}%`,
              width: `${t.w}%`,
              height: `${t.h}%`,
              background: `color-mix(in srgb, color-mix(in srgb, var(--ok) ${Math.round(add * 100)}%, var(--bad)) 34%, var(--ink-2))`,
            }}
          >
            {t.w > 9 && t.h > 14 ? name : ""}
          </div>
        );
      })}
    </div>
  );
}

/** How many of a repository's changes a day shows before the rest fold away. */
const CHANGES = 6;

function Change({ d, repo, c }: { d: Where; repo: string; c: CodeDay["changes"][number] }) {
  return (
    <li>
      <time dateTime={new Date(c.at).toISOString()}>{hhmm(c.at)}</time>
      <div style={{ minWidth: 0 }}>
        <IntentLink href={commitPath(d, repo, c.head)} className={s.sha}>
          {c.head.slice(0, 8)}
        </IntentLink>{" "}
        <span style={{ overflowWrap: "anywhere" }}>{clip(c.subject ?? c.title ?? "", 140)}</span>
        <div className={s.meta}>
          {c.author && <IntentLink href={agentPath(d, c.author)}>{clip(c.author, 30)}</IntentLink>}
          {c.task && (
            <>
              {c.author ? " · " : ""}
              <IntentLink href={taskPath(d, c.task)}>its task</IntentLink>
            </>
          )}
          {c.dropped !== undefined && <span className={`${s.badge} ${s.bad}`}>dropped by a reset</span>}
        </div>
      </div>
    </li>
  );
}

/** One repository's day: what its accepted changes changed together, and each change. */
export function CodeDayView({ d, code, historyAt, today, max = Infinity }: { d: Where; code: CodeDay; historyAt: string; today: boolean; max?: number }) {
  const files = code.files ?? [];
  const top = [...files].sort((a, b) => churn(b) - churn(a)).slice(0, 8);
  const peak = Math.max(1, ...top.map(churn));
  return (
    <div className="card pad">
      <div className={s.codeHead}>
        <strong>{clip(code.repo, 40)}</strong>
        <span>
          {plural(code.changes.length, "accepted change")}
          {code.files ? ` · ${plural(files.length, "file")} · ` : ""}
          {code.files && (
            <>
              <span className={s.plus}>+{(code.added ?? 0).toLocaleString("en-US")}</span> <span className={s.minus}>−{(code.removed ?? 0).toLocaleString("en-US")}</span>
            </>
          )}
        </span>
        {code.to && (
          <IntentLink href={codePath(d, code.repo, code.to)} className={s.faint} style={{ fontSize: 13.5, marginLeft: "auto" }}>
            {today ? "The code now →" : "The code at the end of the day →"}
          </IntentLink>
        )}
      </div>
      {files.length > 0 && <ChurnMap files={files} />}
      {top.length > 0 && (
        <ul className={s.files}>
          {top.map((f) => (
            <li key={f.path} className={s.file}>
              {code.to ? <IntentLink href={codePath(d, code.repo, code.to, f.path)}>{f.path}</IntentLink> : <span>{f.path}</span>}
              <span>
                {f.binary ? (
                  "binary"
                ) : (
                  <>
                    <span className={s.plus}>+{f.added}</span> <span className={s.minus}>−{f.removed}</span>
                  </>
                )}
              </span>
              <span className={s.churn} aria-hidden="true">
                <span style={{ width: `${(f.added / peak) * 100}%` }} />
                <span style={{ width: `${(f.removed / peak) * 100}%` }} />
              </span>
            </li>
          ))}
        </ul>
      )}
      {files.length > top.length && <p className={s.meta}>and {plural(files.length - top.length, "more file")}</p>}
      {code.partial && (
        <p className={s.meta} style={{ marginTop: 10 }}>
          This index lists only the repository&apos;s latest commits, so the day may hold more changes than these, and what they changed together can&apos;t be counted.
        </p>
      )}
      <ol className={s.changes}>{code.changes.slice(0, CHANGES).map((c) => <Change key={c.head + c.at} d={d} repo={code.repo} c={c} />)}</ol>
      {code.changes.length > CHANGES && (
        <details className={s.moreChanges}>
          <summary>{(code.changes.length - CHANGES).toLocaleString("en-US")} more changes</summary>
          <ol className={s.changes}>
            {code.changes.slice(CHANGES, max).map((c) => (
              <Change key={c.head + c.at} d={d} repo={code.repo} c={c} />
            ))}
          </ol>
          {code.changes.length > max && (
            <p className={s.meta} style={{ marginTop: 8 }}>
              and {plural(code.changes.length - max, "more change")}, each on its day&apos;s page
            </p>
          )}
        </details>
      )}
      <p className={s.meta} style={{ marginTop: 12 }}>
        <IntentLink href={historyAt}>{today ? "See the whole swarm as it is now, in History →" : "See the whole swarm as this day left it, in History →"}</IntentLink>
      </p>
    </div>
  );
}
