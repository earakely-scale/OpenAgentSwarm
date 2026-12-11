import { Ago } from "@/components/Bits";
import { Avatar } from "@/components/Avatar";
import { IntentLink } from "@/components/IntentLink";
import { PartFailed } from "@/components/states/PartFailed";
import { clip, plural, swarmPath } from "@/lib/format";
import { CHECK_STATES, dayOf, perDay, problemURL, statesOf, type CheckState, type Group, type Result, type Results, type Seen, type Tally } from "@/lib/results";
import type { Unread } from "@/lib/resultsRead";
import { agentPath, taskPath } from "@/lib/swarm";
import { CheckLink } from "./ResultsFilters";
import s from "./Results.module.css";

type Where = { host: string; handle: string };

export const resultsPath = (d: Where, key?: string) => `${swarmPath(d)}/results${key ? `/${encodeURIComponent(key)}` : ""}`;

const fmt = (n: number) => n.toLocaleString("en-US");
const day = 86_400_000;

/** The span every strip of a page shares: its swarm's first result to its last, so strips side by side compare. */
export function lifeOf(rs: Result[]): { start: number; end: number } | undefined {
  const ts = rs.map((r) => Date.parse(r.at ?? "")).filter((t) => !Number.isNaN(t));
  if (!ts.length) return undefined;
  return { start: Math.min(...ts), end: Math.max(...ts) };
}

/** The fewest days a strip of bars is drawn over: a shorter life says nothing a date doesn't. */
export const RIBBON_DAYS = 3;

/** Whether a life is long enough for a strip. */
export const ribboned = (life?: { start: number; end: number }): life is { start: number; end: number } =>
  !!life && Math.floor(life.end / day) - Math.floor(life.start / day) + 1 >= RIBBON_DAYS;

/** Results a day as bars, the busiest day full height. */
export function Ribbon({ rs, life, small, what }: { rs: Result[]; life: { start: number; end: number }; small?: boolean; what: string }) {
  const counts = perDay(rs, life.start, life.end);
  const max = Math.max(1, ...counts);
  const top = counts.indexOf(max);
  const first = dayOf(new Date(Math.floor(life.start / day) * day).toISOString());
  const topDay = dayOf(new Date((Math.floor(life.start / day) + top) * day).toISOString());
  const label =
    counts.length === 1
      ? `${plural(counts[0], "result")} ${what}, all on ${first}`
      : `${what[0].toUpperCase()}${what.slice(1)}: results a day from ${first} to ${dayOf(new Date(life.end).toISOString())}, most on ${topDay} (${counts[top]})`;
  return (
    <div className={s.ribbon} role="img" aria-label={label}>
      <div className={`${s.bars}${small ? ` ${s.small}` : ""}`}>
        {counts.map((n, i) => (
          <span key={i} className={n ? undefined : s.none} style={n ? { height: `${Math.max(8, Math.round((n / max) * 100))}%` } : undefined} />
        ))}
      </div>
      {!small && (
        <div className={s.axis} aria-hidden="true">
          <span>{first}</span>
          <span>{dayOf(new Date(life.end).toISOString())}</span>
        </div>
      )}
    </div>
  );
}

/** The states a group holds, for the filter's stylesheet to keep or hide it by. */
export const hasOf = (states: Map<CheckState, number>) => CHECK_STATES.filter((k) => (states.get(k) ?? 0) > 0).join(" ");

/** How many of the groups hold a result in each state, for a count of them under the filter. */
export function holding(gs: Group[]): Map<CheckState, number> {
  const m = new Map<CheckState, number>();
  for (const g of gs) for (const [k, n] of g.states) if (n) m.set(k, (m.get(k) ?? 0) + 1);
  return m;
}

/** A count for every check the filter can show: the stylesheet shows the one shown. */
export function Counts({ all, states, filtered }: { all: number; states: Map<CheckState, number>; filtered: boolean }) {
  if (!filtered) return <>{fmt(all)}</>;
  return (
    <>
      <span data-n="all">{fmt(all)}</span>
      {CHECK_STATES.map((k) => (
        <span key={k} data-n={k}>
          {fmt(states.get(k) ?? 0)}
        </span>
      ))}
    </>
  );
}

const TONE: Record<CheckState, string> = { verified: "var(--ok)", failed: "var(--bad)", pending: "var(--warn)", dropped: "var(--text-3)", reviewed: "var(--line-2)" };
const SAID: Record<CheckState, string> = { verified: "verified", failed: "not verified", pending: "not checked yet", dropped: "dropped by a reset", reviewed: "reviewed only" };

/** How a group's results stand with the independent check, as one bar and in words. */
function Mix({ g }: { g: Group }) {
  const n = g.results.length;
  const parts = CHECK_STATES.filter((k) => g.states.get(k));
  return (
    <div className={s.mix} role="img" aria-label={parts.map((k) => `${fmt(g.states.get(k)!)} ${SAID[k]}`).join(", ")}>
      {parts.map((k) => (
        <span key={k} style={{ width: `${(g.states.get(k)! / n) * 100}%`, ["--tone" as string]: TONE[k] }} />
      ))}
    </div>
  );
}

/** Up to five of the agents who did a group's work, the most first, and how many more. */
function Crew({ list }: { list: (Tally & { h?: string })[] }) {
  const shown = list.slice(0, 5);
  return (
    <span className={s.avatars} title={list.map((w) => `${w.id} (${w.n})`).join(", ")}>
      {shown.map((w) => (
        <Avatar key={w.id} id={w.id} h={w.h} />
      ))}
      <span className="sr-only">by {list.slice(0, 3).map((w) => clip(w.id, 40)).join(", ")}{list.length > 3 ? ` and ${plural(list.length - 3, "other")}` : ""}</span>
      {list.length > shown.length && <small aria-hidden="true">+{list.length - shown.length}</small>}
    </span>
  );
}

/** A problem the swarm worked on, as a card: its number, how many results, when, the latest of them in its own words,
 * who did them and how they stand with the check. */
export function ProblemCard({ d, g, life, filtered, checked, harnesses }: { d: Where; g: Group; life: { start: number; end: number }; filtered: boolean; checked: boolean; harnesses: Map<string, string> }) {
  const latest = g.results[0];
  const href = resultsPath(d, g.key);
  return (
    <li className={`card ${s.problem}`} data-has={filtered ? hasOf(g.states) : undefined}>
      <div className={s.problemHead}>
        <div className={s.problemName}>
          <small>{g.problem !== undefined ? "Erdős problem" : "Beyond the problems"}</small>
          <CheckLink href={href}>{g.problem !== undefined ? `#${g.problem}` : "Other work"}</CheckLink>
        </div>
        <div className={s.count}>
          <b>
            <Counts all={g.results.length} states={g.states} filtered={filtered} />
          </b>
          {g.results.length === 1 ? "result" : "results"}
        </div>
      </div>
      {ribboned(life) && <Ribbon rs={g.results} life={life} small what={g.problem !== undefined ? `on #${g.problem}` : "beyond the problems"} />}
      <p className={s.latest}>
        Latest: <IntentLink href={taskPath(d, latest.id)}>{clip(latest.title, 160) || latest.id}</IntentLink>
      </p>
      <div className={s.crew}>
        <Crew list={g.workers.map((w) => ({ ...w, h: harnesses.get(w.id) }))} />
        <span>{spanText(g)}</span>
      </div>
      {checked && <Mix g={g} />}
      <div className={s.cardLinks}>
        <CheckLink href={href}>{g.results.length === 1 ? "Its result →" : `All ${fmt(g.results.length)} →`}</CheckLink>
        {g.problem !== undefined && (
          <a className={s.out} href={problemURL(g.problem)} rel="noopener noreferrer" target="_blank" aria-label={`Erdős Problem #${g.problem} on erdosproblems.com`}>
            erdosproblems.com
          </a>
        )}
      </div>
    </li>
  );
}

const spanText = (g: Group) => {
  const [a, b] = [dayOf(g.first), dayOf(g.last)];
  if (!a) return "";
  if (a === b) return a.split(" ").slice(0, 2).join(" ");
  const [ad, am] = a.split(" ");
  const [bd, bm] = b.split(" ");
  return am === bm ? `${ad}–${bd} ${bm}` : `${ad} ${am} – ${bd} ${bm}`;
};

/** Every problem by its number, each with how many results it has. */
export function ProblemIndex({ d, groups, filtered }: { d: Where; groups: Group[]; filtered: boolean }) {
  const byNumber = [...groups].sort((a, b) => a.problem! - b.problem!);
  const most = Math.log1p(Math.max(1, ...groups.map((g) => g.results.length)));
  return (
    <ol className={s.index}>
      {byNumber.map((g) => (
        <li key={g.key} data-has={filtered ? hasOf(g.states) : undefined}>
          <CheckLink href={resultsPath(d, g.key)} style={{ ["--heat" as string]: `${Math.round((Math.log1p(g.results.length) / most) * 24)}%` }}>
            #{g.problem}{" "}
            <span>
              {"· "}
              <Counts all={g.results.length} states={g.states} filtered={filtered} />
              <span className="sr-only">{g.results.length === 1 ? " result" : " results"}</span>
            </span>
          </CheckLink>
        </li>
      ))}
    </ol>
  );
}

/** Who did a group's work and who checked it, with how much of each. */
export function People({ d, g, harnesses }: { d: Where; g: Group | Results; harnesses: Map<string, string> }) {
  const list = (title: string, xs: Tally[], verb: string) => {
    const max = Math.max(1, ...xs.map((x) => x.n));
    return (
      <div>
        <h3>{title}</h3>
        <ol>
          {xs.slice(0, 8).map((x) => (
            <li key={x.id}>
              <Avatar id={x.id} h={harnesses.get(x.id)} />
              <span className={s.who}>
                <IntentLink href={agentPath(d, x.id)}>{clip(x.id, 40)}</IntentLink>
                <span className={s.share} aria-hidden="true">
                  <span style={{ width: `${(x.n / max) * 100}%` }} />
                </span>
              </span>
              <span>
                {fmt(x.n)}
                <span className="sr-only"> {verb}</span>
              </span>
            </li>
          ))}
        </ol>
        {xs.length > 8 && <p className={s.live}>and {plural(xs.length - 8, "other")}</p>}
      </div>
    );
  };
  return (
    <div className={s.people}>
      {list("Who did the work", g.workers, "done")}
      {g.reviewers.length > 0 && list("Who checked it", g.reviewers, "checked")}
    </div>
  );
}

const short = (h: string) => h.slice(0, 7);

/** The swarm's latest independent check of each of its repositories, said once for the page: what it found at which
 * head, when, and how many of the results in that repository it holds; or that the swarm has none, so each result rests
 * on its review. Its messages, where the checks are, and its timeline, which places them, as partly read states when
 * the index didn't answer for them. */
export function CheckLine({ d, checks, results, unread, hasCode }: { d: Where; checks: (Seen & { repo?: string })[]; results: Result[]; unread: Unread; hasCode: boolean }) {
  if (unread.messages) return <PartFailed what="The swarm's talk, which holds its independent checks," error={unread.messages} endpoint />;
  const placed = unread.timeline && checks.length > 0 && (
    <PartFailed what="Its timeline, which places each result against the check," error={unread.timeline} style={{ marginTop: 10 }} />
  );
  if (!checks.length)
    return hasCode ? (
      <p className={`${s.checkLine} ${s.toneNone}`}>
        <span className={s.mark} aria-hidden="true">
          ✓
        </span>
        <span>
          Its founder hasn&apos;t posted an independent check of its code among its latest messages, so each result here rests on its <b>review</b>: another
          member went through the work and accepted it.
        </span>
      </p>
    ) : null;
  return (
    <>
      {checks.map((v) => (
        <Checked key={`${v.repo ?? ""} ${v.post}`} d={d} v={v} states={statesOf(results.filter((x) => x.repo === v.repo))} />
      ))}
      {placed}
    </>
  );
}

/** One repository's latest check, and how the results in that repository stand with it. */
function Checked({ d, v, states }: { d: Where; v: Seen & { repo?: string }; states: Map<CheckState, number> }) {
  const n = (k: CheckState) => states.get(k) ?? 0;
  const report = `${swarmPath(d)}/talk#post-${v.post}`;
  const told = [
    n("verified") && `${fmt(n("verified"))} ${n("verified") === 1 ? "result is" : "results are"} in the code it verified`,
    n("failed") && `${fmt(n("failed"))} ${n("failed") === 1 ? "is" : "are"} in the code it couldn't verify`,
    n("pending") && `${fmt(n("pending"))} came after it`,
    n("dropped") && `${fmt(n("dropped"))} ${n("dropped") === 1 ? "was" : "were"} dropped by a reset`,
  ].filter(Boolean);
  return (
    <p className={`${s.checkLine} ${v.ok ? s.toneOk : s.toneBad}`}>
      <span className={s.mark} aria-hidden="true">
        {v.ok ? "✓" : "✕"}
      </span>
      <span>
        <b>{v.ok ? "Independently verified" : "Not verified"}</b> at head {short(v.head)}
        {v.repo ? ` of ${clip(v.repo, 40)}` : ""}, <Ago iso={v.at} />
        {v.ok ? "" : v.reason ? ` (${clip(v.reason, 160)})` : ""}: a checker the swarm&apos;s operator runs outside it rebuilt that head from a clean checkout.{" "}
        {told.length > 0 && `${told.join("; ")}. `}
        <IntentLink href={report}>Read the report</IntentLink>
      </span>
    </p>
  );
}
