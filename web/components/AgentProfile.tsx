import "server-only";
import { IntentLink } from "./IntentLink";
import type { ReactNode } from "react";
import { AgentLink, Ago, TaskLink } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { acceptance, actsOf, bestWork, folderOf, KINDS, modelsOf, ownership, reviewLedger, stepsOf, streaks, type Tally } from "@/lib/agentstats";
import { getMap } from "@/lib/api";
import { tree, treemap } from "@/lib/codemap";
import { clip, harness, plural } from "@/lib/format";
import { codePath } from "@/lib/swarm";
import { clock, day, span } from "@/lib/taskstory";
import type { Detail, MemberDetail, RepoMap, Timeline } from "@/lib/types";
import { AgentCalendar } from "./AgentCalendar";
import s from "./AgentProfile.module.css";

type P = { d: Detail; m: MemberDetail; tl?: Timeline; now: number };

/** The maps of the swarm's first repositories; the reads are shared by every part of the page that asks. */
async function maps(d: Detail): Promise<{ repo: string; map: RepoMap }[]> {
  const repos = d.repositories.filter((r) => r.head).slice(0, 4);
  const reads = await Promise.all(repos.map((r) => getMap(d.id, r.name)));
  return repos.flatMap((r, i) => {
    const x = reads[i];
    return x.ok ? [{ repo: r.name, map: x.data }] : [];
  });
}

const ms = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? t : undefined;
};

/**
 * The profile at a glance: when it started and last acted, its runs of activity, how cleanly its work lands, its models.
 * Its times and runs count only what it did itself, not the accepts others gave its work.
 */
export function AgentStrip({ d, m, tl, now }: P) {
  const steps = stepsOf(d, tl);
  const own = actsOf(steps, d, m.id).filter((a) => a.kind !== "accepted");
  const first = Math.min(...[ms(m.joined), own[0]?.t].filter((t): t is number => t !== undefined));
  const latest = Math.max(...[ms(m.last_active), own[own.length - 1]?.t].filter((t): t is number => t !== undefined));
  const run = streaks(own, now);
  const acc = acceptance(steps, d, m.id, !!tl);
  const { models, sample } = modelsOf(d, m);
  const since = Number.isFinite(first) ? Math.floor(now / 86_400_000) - Math.floor(first / 86_400_000) + 1 : 0;
  const tiles: { value: ReactNode; label: ReactNode; key: string }[] = [];
  if (Number.isFinite(first))
    tiles.push({ key: "first", value: day(first), label: <>first seen, {clock(first)} UTC</> });
  if (Number.isFinite(latest))
    tiles.push({ key: "latest", value: <Ago iso={new Date(latest).toISOString()} />, label: <>latest, {day(latest)} {clock(latest)} UTC</> });
  if (run.activeDays)
    tiles.push({
      key: "active",
      value: since > 1 ? `${run.activeDays} of ${since}` : plural(run.activeHours, "hour"),
      label: since > 1 ? "days active since it arrived" : "active so far",
    });
  if (run.longestDays > 1 || run.longestHours > 1)
    tiles.push({
      key: "streak",
      value: run.longestDays > 1 ? plural(run.longestDays, "day") : plural(run.longestHours, "hour"),
      label:
        run.longestDays > 1
          ? `longest run of days, to ${run.endsToday ? "today" : day(run.longestEnd)}${run.currentDays > 1 && run.currentDays < run.longestDays ? `; ${run.currentDays} in a row now` : ""}`
          : "longest run of hours",
    });
  if (acc.total)
    tiles.push({ key: "clean", value: `${acc.clean} of ${acc.total}`, label: "accepted without a send-back" });
  if (acc.median !== undefined) tiles.push({ key: "median", value: span(acc.median), label: "claim to accept, median" });
  if (!tiles.length && !models.length) return null;
  return (
    <section className={s.strip} aria-label="At a glance">
      <dl className={s.tiles}>
        {tiles.map((t) => (
          <div key={t.key} className={s.tile}>
            <dt>{t.label}</dt>
            <dd>{t.value}</dd>
          </div>
        ))}
      </dl>
      {models.length > 0 && (
        <div className={s.models}>
          <span className={s.modelsHead}>Models</span>
          <ul>
            {models.slice(0, 6).map((x) => (
              <li key={x.label || "unnamed"}>
                {x.label ? <span className="mono">{clip(x.label, 40)}</span> : <span className={s.faint}>not named</span>}
                <span className={s.faint}>
                  {[
                    x.declared ? "says it runs it" : "",
                    x.commits ? (sample ? `${x.commits} of the swarm's latest ${sample} commits` : plural(x.commits, "commit")) : "",
                    x.entries ? plural(x.entries, "entry", "entries") : "",
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

/** The contribution calendar, from the swarm's steps. */
export function AgentActivity({ d, m, tl, now }: P) {
  const acts = actsOf(stepsOf(d, tl), d, m.id);
  if (!acts.length) return null;
  const first = Math.min(acts[0].t, ms(m.joined) ?? Infinity);
  const k = new Map<string, number>(KINDS.map((x, i) => [x, i]));
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>
          Its activity <span className="count">{acts.length}</span>
        </h2>
        <span className="faint" style={{ fontSize: 13 }}>
          claims, submissions, accepts and reviews, UTC{tl?.capped ? ", over the swarm's latest tasks" : ""}
        </span>
      </div>
      <div className="card pad">
        <AgentCalendar acts={acts.map((a) => [a.t, k.get(a.kind)!])} from={first} now={now} color={harness(m.harness).color} id={m.id} />
      </div>
    </section>
  );
}

/** The member's accepted tasks that others built on most. */
export async function AgentBest({ d, m }: { d: Detail; m: MemberDetail }) {
  const built = bestWork(d, m.id, (await maps(d)).map((x) => x.map)).slice(0, 5);
  if (!built.length) return null;
  const top = built[0].score;
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>Its best work</h2>
        <span className="faint" style={{ fontSize: 13 }}>
          accepted tasks, by the tasks that build on them and the files that import theirs
        </span>
      </div>
      <ol className={s.best}>
        {built.map((b, i) => {
          const on = [...b.needed, ...b.named];
          return (
            <li key={b.task.id} className="card">
              <span className={s.rank} aria-hidden="true">
                {i + 1}
              </span>
              <div className={s.bestMain}>
                <TaskLink d={d} id={b.task.id} title={b.task.title} />
                <div className={s.bestMeta}>
                  {b.needed.length > 0 && <span className={s.chip}>needed by {plural(b.needed.length, "task")}</span>}
                  {b.named.length > 0 && <span className={s.chip}>named by {plural(b.named.length, "task")}</span>}
                  {b.importers.length > 0 && (
                    <span className={s.chip} title={b.importers.slice(0, 8).join("\n")}>
                      its files imported by {plural(b.importers.length, "other file")}
                    </span>
                  )}
                  {b.task.accepted_at && (
                    <span className={s.faint}>
                      <Ago iso={b.task.accepted_at} prefix="accepted" />
                    </span>
                  )}
                </div>
                {on.length > 0 && (
                  <p className={s.builtOn}>
                    <span className={s.faint}>Tasks built on it: </span>
                    {on.slice(0, 3).map((t, j) => (
                      <span key={t.id}>
                        {j > 0 && <span className={s.faint}>, </span>}
                        <TaskLink d={d} id={t.id} title={clip(t.title, 60)} />
                      </span>
                    ))}
                    {on.length > 3 && <span className={s.faint}> and {on.length - 3} more</span>}
                  </p>
                )}
              </div>
              <span className={s.meter} aria-hidden="true">
                <i style={{ width: `${Math.round((100 * b.score) / top)}%` }} />
              </span>
            </li>
          );
        })}
      </ol>
    </section>
  );
}

function bytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** Lighter steps of the agent's colour for its folders: never darker, so the dark labels on them stay legible. */
const SHADES = [0, 24, 44, 12, 34, 56];

/** Files the treemaps draw at most, the largest, across the member's repositories, each its share and at least a tenth:
 * about a kilobyte of page each. The folder bars below still count them all. */
const MAX_TILES = 400;

/** The code the member last changed, by repository: a treemap of its files in their folders, and its share of each folder. */
export async function AgentCode({ d, m }: { d: Detail; m: MemberDetail }) {
  const all = (await maps(d)).map((x) => ({ ...x, own: ownership(x.map, m.id) })).filter((x) => x.own.files > 0);
  if (!all.length) return null;
  const color = harness(m.harness).color;
  const owned = all.reduce((n, x) => n + x.own.own.length, 0);
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>The code it owns</h2>
        <span className="faint" style={{ fontSize: 13 }}>
          files whose latest accepted change is its own
        </span>
      </div>
      {all.map(({ repo, map, own }) => {
        const W = 560;
        const H = 224;
        const cap = Math.max(MAX_TILES / 10, Math.round((MAX_TILES * own.own.length) / owned));
        const drawn = own.own.length > cap ? [...own.own].sort((a, b) => b.size - a.size).slice(0, cap) : own.own;
        const tiles = treemap(tree(drawn), { x: 0, y: 0, w: W, h: H }, 2);
        const order = new Map(own.folders.map((f, i) => [f.path, i]));
        const shade = (folder: string) => {
          const v = SHADES[(order.get(folder) ?? 0) % SHADES.length];
          return v === 0 ? color : `color-mix(in srgb, ${color} ${100 - v}%, var(--shade))`;
        };
        const base = codePath(d, repo);
        const pct = (n: number, of: number) => `${((100 * n) / of).toFixed(3)}%`;
        return (
          <div key={repo} className="card pad" style={{ marginBottom: 12 }}>
            <p className={s.codeHead}>
              {all.length > 1 && <b className="mono">{repo}</b>}
              <span>
                <b>{plural(own.files, "file")}</b> of {own.all.toLocaleString("en-US")} · <b>{bytes(own.bytes)}</b> of {bytes(own.total)},{" "}
                <b>{Math.round((100 * own.bytes) / Math.max(1, own.total))}%</b> of {all.length > 1 ? "it" : repo}
              </span>
              <IntentLink href={base} className={s.more}>
                its map →
              </IntentLink>
            </p>
            {own.files >= 4 && (
            <>
            <p className="sr-only">{`Treemap of the ${drawn.length < own.files ? `largest ${drawn.length} of the ` : ""}${plural(own.files, "file")} ${m.id} last changed in ${repo}, sized by bytes, in their folders`}</p>
            <div className={s.tree} aria-hidden="true">
              {tiles.map((t, i) =>
                t.dir ? (
                  <span
                    key={`d${i}`}
                    className={s.dir}
                    style={{ left: pct(t.x, W), top: pct(t.y, H), width: pct(t.w, W), height: pct(t.h, H) }}
                    aria-hidden="true"
                  >
                    {t.h > 34 && t.w > 50 && <b>{t.dir.name}/</b>}
                  </span>
                ) : t.file ? (
                  <IntentLink
                    key={`f${i}`}
                    href={`${base}/${t.file.path.split("/").map(encodeURIComponent).join("/")}`}
                    tabIndex={-1}
                    aria-hidden="true"
                    className={s.file}
                    title={`${t.file.path} · ${bytes(t.file.size)}`}
                    style={{ left: pct(t.x, W), top: pct(t.y, H), width: pct(t.w, W), height: pct(t.h, H), background: shade(folderOf(t.file.path)), animationDelay: `${Math.min(i * 12, 500)}ms` }}
                  >
                    {t.w > 30 && t.h > 14 && <span>{t.file.path.split("/").pop()}</span>}
                  </IntentLink>
                ) : null,
              )}
            </div>
            </>
            )}
            <ul className={s.folders}>
              {own.folders.slice(0, 8).map((f) => (
                <li key={f.path}>
                  <IntentLink href={f.path ? `${base}/${f.path.split("/").map(encodeURIComponent).join("/")}` : base} className="mono">
                    {f.path ? `${clip(f.path, 48)}/` : "the root"}
                  </IntentLink>
                  <span className={s.share} aria-hidden="true">
                    <i style={{ width: `${Math.max(2, Math.round((100 * f.bytes) / Math.max(1, f.total)))}%`, background: shade(f.path) }} />
                  </span>
                  <span className={s.faint}>
                    {Math.round((100 * f.bytes) / Math.max(1, f.total))}% · {f.files} of {f.all}
                  </span>
                </li>
              ))}
              {own.folders.length > 8 && <li className={`${s.faint} ${s.tail}`}>and {plural(own.folders.length - 8, "more folder")}</li>}
            </ul>
            {map.truncated && <p className={s.faint} style={{ fontSize: 12.5, marginTop: 8 }}>The repository is larger than its map, so this counts its first files only.</p>}
          </div>
        );
      })}
    </section>
  );
}

/** Who reviewed the member's work and whose it reviewed, with what each accepted and sent back. */
export function AgentReviews({ d, m, tl }: { d: Detail; m: MemberDetail; tl?: Timeline }) {
  const { by, of } = reviewLedger(stepsOf(d, tl), d, m.id);
  if (!by.length && !of.length) return null;
  const max = Math.max(1, ...[...by, ...of].map(([, v]) => v.ok + v.back));
  const hOf = new Map(d.member_list.map((x) => [x.id, x.harness]));
  const list = (rows: [string, Tally][], title: string, empty: string) => (
    <div className={s.ledger}>
      <h3 className="card-sub">{title}</h3>
      {rows.length === 0 ? (
        <p className={s.faint} style={{ fontSize: 13.5 }}>
          {empty}
        </p>
      ) : (
        <ul>
          {rows.slice(0, 8).map(([who, v]) => (
            <li key={who}>
              <Avatar id={who} h={hOf.get(who)} />
              <AgentLink d={d} id={who} />
              <span className={s.tally} role="img" aria-label={`${v.ok} accepted, ${v.back} sent back`}>
                <i className={s.okBar} style={{ width: `${(100 * v.ok) / max}%` }} />
                <i className={s.backBar} style={{ width: `${(100 * v.back) / max}%` }} />
              </span>
              <span className={s.nums} aria-hidden="true">
                {v.ok > 0 && <span className={s.okNum}>{v.ok}✓</span>}
                {v.back > 0 && <span className={s.backNum}> {v.back}✕</span>}
              </span>
            </li>
          ))}
          {rows.length > 8 && <li className={`${s.faint} ${s.tail}`}>and {rows.length - 8} more</li>}
        </ul>
      )}
    </div>
  );
  return (
    <section className="card pad">
      <h2 className="card-title">Reviews</h2>
      {list(by, "Reviewed its work", "No one has reviewed its work yet.")}
      {list(of, "It reviewed", "It hasn't reviewed anyone's work.")}
    </section>
  );
}
