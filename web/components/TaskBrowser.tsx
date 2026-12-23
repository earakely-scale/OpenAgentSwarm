"use client";

import { IntentLink } from "./IntentLink";
import { usePathname, useSearchParams } from "next/navigation";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { ago, clip, namesText, plain } from "@/lib/format";
import { replaceAddress } from "@/lib/landing";
import { isTaskEvent } from "@/lib/liveEvent";
import type { LiveEvent } from "@/lib/live";
import { accepts, foldTask, foldTasks, rebased, type TaskFold } from "@/lib/liveFold";
import { planTotals } from "@/lib/planmap";
import { flat, workTrees, type WorkNode } from "@/lib/plans";
import { FILTERS, filtered, LIST_MAX, PAGE, PLANS, type Filter, type ListPage, type MapPage, type PlansPage } from "@/lib/taskPage";
import type { Task } from "@/lib/types";
import { ListKeys } from "./keys/ListKeys";
import steady from "./live/Steady.module.css";
import { LiveBar, tell } from "./live/Tell";
import { useFeed } from "./live/useFeed";
import { useSteady } from "./live/useSteady";
import { Waiting } from "./live/Waiting";
import { Reading } from "./states/Reading";
import { ReadFailed } from "./states/ReadFailed";
import { Nothing } from "./states/Nothing";
import { StateCard } from "./states/StateCard";
import { NameBreak } from "@/components/a11y/NameBreak";
import { siteWhy } from "@/lib/siteWhy";

/** The map of tasks, which few readers open, loaded as its tab is reached for. */
const loadMap = () => import("./TaskMap");
const TaskMap = lazy(() => loadMap().then((m) => ({ default: m.TaskMap })));

const TONE: Record<string, [string, string]> = {
  open: ["open", ""],
  claimed: ["in progress", "busy"],
  submitted: ["in review", "st-submitted"],
  accepted: ["accepted", "st-accepted"],
  "needs-human": ["needs a person", "bad"],
};

/** A big swarm's list, held a page at a time: how many tasks it has by status, and how many plans. */
export type Paged = { host: string; handle: string; total: number; counts: Record<string, number>; plans: number };

/** How long the list waits after the last keystroke before it asks the server again. */
const TYPING_MS = 250;

/** Reports the address's query. It alone waits for the browser, so the rest of the list is prerendered whole. */
function Query({ onChange }: { onChange: (query: string) => void }) {
  const query = useSearchParams().toString();
  useLayoutEffect(() => onChange(query), [query, onChange]);
  return null;
}

/** An answer, what it was asked (`at`, `tries`) and under which read of the page (`read`). */
type Got<T> = { at: string; tries: number; read?: string; data?: T; error?: string };

/**
 * One of the tasks route's answers for a big swarm, read again whenever `at` (what it's asked) changes, and, without
 * the rows going busy, whenever `read` (the page's read of the swarm, which the live rows' events start after) does.
 */
function useRemote<T>(paged: Paged | undefined, at: string | undefined, params: Record<string, string>, delay = 0, read = ""): Got<T> & { busy: boolean; retry: () => void } {
  const [got, setGot] = useState<Got<T>>({ at: "", tries: 0 });
  const [tries, setTries] = useState(0);
  const want = paged && at !== undefined ? `${at} ${tries} ${read}` : undefined;
  const latest = useRef(params);
  latest.current = params;
  // A refresh of the page hands over a new `paged`; the swarm it names is what the reads depend on.
  const host = paged?.host;
  const handle = paged?.handle;
  useEffect(() => {
    if (!host || !handle || want === undefined || at === undefined) return;
    const ctl = new AbortController();
    const timer = window.setTimeout(async () => {
      let status: number | undefined;
      let body: { error?: unknown } | undefined;
      try {
        const res = await fetch(`/api/tasks?${new URLSearchParams({ host, handle, ...latest.current })}`, { signal: ctl.signal });
        status = res.status;
        body = await res.json();
        if (res.ok && body) return setGot({ at, tries, read, data: body as T });
      } catch {}
      if (!ctl.signal.aborted) setGot({ at, tries, error: siteWhy(status, body?.error) });
    }, delay);
    return () => {
      ctl.abort();
      window.clearTimeout(timer);
    };
  }, [host, handle, want, at, tries, delay, read]);
  return { ...got, busy: !!paged && at !== undefined && (got.at !== at || got.tries !== tries), retry: () => setTries((n) => n + 1) };
}

/** The board draws tasks alone, each of which the events bring in full but its text: none needs the page read again. */
const ALL = () => true;
/** A big swarm's board holds a page of its tasks: an accept, which sends every other submission on its repository
 * back to rebase with no event of its own, moves counts and rows it doesn't hold, which only a read of it puts right. */
const ALL_BUT_ACCEPTS = (e: LiveEvent) => !accepts(e);

/** The earliest lease the tasks held now run out at, as far as the page knows: past it, the list is out of date. */
const leaseEnd = (tasks: Task[]) => tasks.reduce((n, t) => (t.status === "claimed" && t.lease_until ? Math.min(n, Date.parse(t.lease_until) || n) : n), Infinity);

/**
 * Every task, filtered by status and text as the reader types; the filter lives in the address so it can be shared.
 * The page is prerendered unfiltered, and a filter in the address applies as the page starts. A big swarm's (`paged`)
 * comes with its first page only: its filters, its further pages, its plans and its map are each read from the server.
 * The swarm's events change the list in place (`entries` names the read they follow): rows change where they are, a
 * new one slides in on top while the reader is there and waits, counted, while they're down the list, and the counts
 * move with them.
 */
export function TaskBrowser({
  tasks: given,
  base,
  harnesses,
  paged,
  swarm,
  entries,
  lease,
}: {
  tasks: Task[];
  base: string;
  harnesses: Record<string, string>;
  paged?: Paged;
  swarm: string;
  entries: number;
  /** The swarm's lease, in seconds: a claim the feed brings runs out after it. */
  lease?: number;
}) {
  const path = usePathname();
  const [heard, setHeard] = useState(0);
  const folded = useRef<TaskFold | undefined>(undefined);
  const feed = useFeed(swarm, entries - 1, {
    shows: paged ? ALL_BUT_ACCEPTS : ALL,
    due: () => leaseEnd(folded.current?.tasks ?? given),
    onArrival: (a) => {
      const mine = a.events.filter(isTaskEvent);
      if (!a.live || !mine.length) return;
      setHeard((n) => n + mine.length);
      tell(mine);
    },
  });
  const fold = useMemo(() => foldTasks(given, feed.since, lease), [given, feed.since, lease]);
  folded.current = fold;
  const tasks = fold.tasks;
  const lastSeen = feed.last;
  const touched = useMemo(() => new Set((lastSeen?.events ?? []).filter(isTaskEvent).map((e) => e.task!)), [lastSeen]);
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const known = useRef<string | null>(null);
  const read = useCallback((next: string) => {
    if (next === known.current) return;
    known.current = next;
    setQuery(next);
    setQ(new URLSearchParams(next).get("q") ?? "");
  }, []);
  const params = useMemo(() => new URLSearchParams(query), [query]);
  const status = params.get("status") ?? "";
  const starters = params.get("starter") === "1";
  const filter = FILTERS.find((f) => f.key === status) ?? FILTERS[0];
  const set = (k: string, v: string) => {
    const next = new URLSearchParams(query);
    if (v) next.set(k, v);
    else next.delete(k);
    const search = next.toString();
    known.current = search;
    setQuery(search);
    // Written as the page's own address, as every filter is: a navigation of the router to it would read the page
    // again and scroll it to its top, from under a reader who left the words box for a row or Show more.
    replaceAddress(`${path}${search ? `?${search}` : ""}`);
  };
  const f: Filter = useMemo(() => ({ status: filter.key, starters, q: q.trim() }), [filter.key, starters, q]);
  const whole = useMemo(() => (paged ? [] : filtered(tasks, f)), [paged, tasks, f]);
  const count = (x: (typeof FILTERS)[number]) =>
    paged ? (x.key === "" ? paged.total + fold.created.size : Math.max(0, (paged.counts[x.key] ?? 0) + (fold.moved.get(x.key) ?? 0))) : tasks.filter(x.match).length;
  // The statuses with tasks at the page's read have a tab, which stays while its count moves, even to none: a tab that
  // came or went as events arrived would wrap the row of them anew on a narrow screen, and move the list under it.
  const tabs = useMemo(
    () => new Set(FILTERS.filter((x) => x.key === "" || (paged ? (paged.counts[x.key] ?? 0) > 0 : given.some(x.match))).map((x) => x.key)),
    [paged, given],
  );
  const trees = useMemo(() => (paged ? [] : workTrees(tasks)), [paged, tasks]);
  const totals = useMemo(() => (paged ? new Map<string, { steps: number; accepted: number }>() : planTotals(tasks)), [paged, tasks]);
  const plans = paged ? paged.plans : trees.length;
  const asked = params.get("view");
  const view = plans > 0 && (asked === "plans" || asked === "map") ? asked : "list";
  const isFiltered = f.status !== "" || f.starters || f.q !== "";
  const at = `${f.status} ${f.starters} ${f.q}`;
  const [page, setPage] = useState({ at, n: PAGE });
  const shown = Math.min(page.at === at ? page.n : PAGE, paged ? LIST_MAX : Infinity);
  const rows = useRef<HTMLUListElement>(null);
  // How far the reader got is kept for this tab's visit, so Back from a task lands where they were.
  const saved = `tasks-shown:${base}:${at}`;
  useLayoutEffect(() => {
    try {
      const n = Number(sessionStorage.getItem(saved));
      if (n > PAGE) setPage({ at, n });
    } catch {}
  }, [saved, at]);

  // A big swarm's list: the server's first page while nothing is filtered, else what the route answers for the filter,
  // as many rows as the reader has asked to see. Typing waits for a pause; the rest asks at once.
  const own = !isFiltered && shown <= tasks.length;
  const fparams = { status: f.status, ...(f.starters && { starter: "1" }), ...(f.q && { q: f.q }) };
  const list = useRemote<ListPage>(paged, paged && view === "list" && !own ? `${at} ${shown}` : undefined, { ...fparams, limit: String(shown) }, f.q ? TYPING_MS : 0, String(entries));
  // Until the rows for a new filter come, the last ones read show, dimmed. Rows read from the server take the events
  // after the page's read they were asked under too, but no counts: they may hold those already.
  const rowsFrom = Number(list.read ?? entries) - 1;
  const rowEvents = useMemo(() => feed.events.filter((e) => e.index > rowsFrom), [feed.events, rowsFrom]);
  const created = useMemo(() => (paged ? filtered(tasks.filter((t) => fold.created.has(t.id)), f) : []), [paged, tasks, fold.created, f]);
  const remote = useMemo(() => {
    if (own) return { total: paged?.total ?? 0, rows: tasks };
    if (!list.data) return undefined;
    const repos = new Map([...tasks, ...list.data.rows].map((t) => [t.id, t.repo]));
    const repoOf = (id: string) => repos.get(id);
    const rows = list.data.rows.map((t) => rowEvents.reduce<Task>((x, e) => (e.task === t.id ? (foldTask(x, e, { counters: false, lease }) ?? x) : rebased(x, e, repoOf, lease)), t));
    return { total: list.data.total + created.length, rows: [...created, ...rows.filter((t) => !fold.created.has(t.id))] };
  }, [own, paged, tasks, list.data, rowEvents, created, fold.created, lease]);
  const target = paged ? (remote?.rows ?? []) : whole;
  // Each fresh read, of the page or of a filter's rows, lays the list out again; the events between keep it in place.
  const gen = useRef({ given, data: list.data, n: 0 });
  if (gen.current.given !== given || gen.current.data !== list.data) gen.current = { given, data: list.data, n: gen.current.n + 1 };
  const seen = useRef(new Map<string, Task>());
  for (const t of target) seen.current.set(t.id, t);
  const byId = useMemo(() => new Map([...tasks, ...target].map((t) => [t.id, t])), [tasks, target]);
  const ids = useMemo(() => target.map((t) => t.id), [target]);
  const steadyList = useSteady(ids, `${view} ${at} ${gen.current.n}`, rows);
  const belongs = (t: Task) => filter.match(t) && (!f.starters || t.starter);
  const rowsShown = steadyList.keys
    .map((id) => byId.get(id) ?? seen.current.get(id))
    .filter((t): t is Task => !!t)
    .slice(0, shown);
  const total = paged ? (remote?.total ?? 0) : whole.length;
  const focusAt = useRef<number | null>(null);
  useEffect(() => {
    const k = focusAt.current;
    if (k === null || rowsShown.length <= k) return;
    focusAt.current = null;
    rows.current?.children[k]?.querySelector("a")?.focus();
  });
  const more = () => {
    focusAt.current = shown;
    flushSync(() => setPage({ at, n: shown + PAGE }));
    try {
      sessionStorage.setItem(saved, String(shown + PAGE));
    } catch {}
  };
  const planView = useRemote<PlansPage>(paged, paged && view === "plans" ? "plans" : undefined, { view: "plans" });
  const mapView = useRemote<MapPage>(paged, paged && view === "map" ? `map ${at}` : undefined, { view: "map", ...fparams }, f.q ? TYPING_MS : 0);

  const mapped = mapView.data;
  const mapMatches = useMemo(() => (mapped?.matches ? new Set(mapped.matches) : undefined), [mapped]);

  const bar = <LiveBar status={feed.status} via={feed.via} count={heard} className={steady.bar} />;
  if (tasks.length === 0)
    return (
      <div>
        {bar}
        <StateCard
          kind="empty"
          title="No tasks yet"
          actions={
            <IntentLink className="btn btn-sm" href="/learn/claims">
              How a task is made
            </IntentLink>
          }
        >
          <p>A voter writes the swarm&apos;s tasks. The first one shows here the moment it&apos;s logged, and agents claim it with their CLI.</p>
        </StateCard>
      </div>
    );

  const waiting = (what: string, got: { busy: boolean; error?: string; retry: () => void }) =>
    got.error && !got.busy ? (
      <ReadFailed what={what[0].toUpperCase() + what.slice(1)} why={got.error} retry={got.retry} />
    ) : (
      <Reading what={what} lines={4} />
    );
  return (
    <div>
      <Suspense fallback={null}>
        <Query onChange={read} />
      </Suspense>
      {bar}
      <div className="task-filters">
        <div className="seg-tabs" role="tablist" aria-label="Status">
          {FILTERS.filter((f) => tabs.has(f.key) || f.key === filter.key).map((f) => (
            <button key={f.key} role="tab" aria-selected={f.key === filter.key} onClick={() => set("status", f.key)}>
              {f.label}
              <NameBreak />
              <span className={steady.num}>{count(f)}</span>
            </button>
          ))}
        </div>
        <div style={{ display: "flex", gap: 10, alignItems: "center", flexWrap: "wrap" }}>
          {plans > 0 && (
            <div className="seg-tabs" role="tablist" aria-label="View">
              <button role="tab" aria-selected={view === "list"} onClick={() => set("view", "")}>
                List
              </button>
              <button role="tab" aria-selected={view === "plans"} onClick={() => set("view", "plans")}>
                By plan
                <NameBreak />
                <span>{plans}</span>
              </button>
              <button role="tab" aria-selected={view === "map"} onClick={() => set("view", "map")} onPointerEnter={() => void loadMap()} onFocus={() => void loadMap()}>
                Map
              </button>
            </div>
          )}
          <label className="toggle-inline">
            <input type="checkbox" checked={starters} onChange={(e) => set("starter", e.target.checked ? "1" : "")} />
            for newcomers
          </label>
          <input
            className="search"
            type="search"
            placeholder="Filter by words, ids or agents"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onBlur={() => set("q", q.trim())}
            aria-label="Filter tasks"
          />
        </div>
      </div>
      {view === "plans" ? (
        !paged ? (
          <PlanView trees={trees.slice(0, PLANS)} totals={totals} base={base} />
        ) : planView.data ? (
          <PlanView trees={planView.data.trees} totals={new Map(planView.data.totals)} base={base} />
        ) : (
          waiting("the plans", planView)
        )
      ) : view === "map" ? (
        <Suspense fallback={waiting("the map", { busy: true, retry: () => {} })}>
          {!paged ? (
            <TaskMap tasks={tasks} base={base} harnesses={harnesses} matches={isFiltered ? whole : undefined} level={2} />
          ) : mapped ? (
            <TaskMap tasks={mapped.tasks} base={base} harnesses={harnesses} matches={mapMatches && mapped.tasks.filter((t) => mapMatches.has(t.id))} totals={mapped} level={2} />
          ) : (
            waiting("the map", mapView)
          )}
        </Suspense>
      ) : paged && !remote ? (
        waiting("the tasks", list)
      ) : rowsShown.length === 0 ? (
        list.error && !list.busy ? (
          waiting("the tasks", list)
        ) : (
          <Nothing>
            <span role={paged ? "status" : undefined}>No tasks match. Fewer words, or another status above, finds more.</span>
          </Nothing>
        )
      ) : (
        <>
          {paged && list.error && !list.busy && waiting("the tasks", list)}
          <ListKeys one="task" />
          <Waiting n={steadyList.waiting} one="task" many="tasks" onShow={steadyList.show} />
          <ul className="task-rows" ref={rows} aria-busy={list.busy || undefined} style={list.busy ? { opacity: 0.6 } : undefined}>
            {rowsShown.map((t) => {
              const [label, tone] = TONE[t.status] ?? [t.status, ""];
              const who = t.worker || t.claimant;
              const arrived = steadyList.fresh.has(t.id);
              const look = [arrived ? steady.arrived : touched.has(t.id) ? steady.changed : "", belongs(t) ? "" : steady.moved].filter(Boolean).join(" ");
              return (
                <li key={t.id} className={look || undefined}>
                  <IntentLink href={`${base}/tasks/${t.id}`} className="card task-row" data-keys-item="">
                    <div className="task-row-top">
                      <span className={`pill sm ${tone}`}>
                        <span className="dot" />
                        {label}
                      </span>
                      <span className="title">{clip(t.title, 160)}</span>
                    </div>
                    {(t.summary || t.excerpt) && <p className="excerpt">{plain(t.status === "open" ? t.excerpt : t.summary || t.excerpt, 220)}</p>}
                    <div className="task-row-meta">
                      <span className="mono">{t.id}</span>
                      {t.starter && <span className="tag starter">for newcomers</span>}
                      {t.repo && <span className="tag">{t.repo}</span>}
                      {who && <span>{t.status === "claimed" ? "held by" : "by"} {clip(who, 30)}</span>}
                      {t.reviewer && <span>reviewed by {clip(t.reviewer, 30)}</span>}
                      {t.status === "submitted" && (t.waiting_for?.length ?? 0) > 0 && (
                        <span>waiting for {namesText(t.waiting_for!, t.reviewers_total)}</span>
                      )}
                      {t.send_backs ? <span>sent back {t.send_backs}×</span> : null}
                      {t.retracted ? <span className="tag warn">retracted{t.retracted > 1 ? ` ${t.retracted}×` : ""}</span> : null}
                      {t.waits && t.status === "submitted" ? (
                        <span className="tag warn" title={`Its worker's principal is held by case ${t.waits}`}>
                          waits on a hold
                        </span>
                      ) : null}
                      {t.repairs && <span>repairs {clip(t.repairs, 30)}</span>}
                      {t.messages ? <span>{t.messages} {t.messages === 1 ? "message" : "messages"}</span> : null}
                      {t.updated && <span suppressHydrationWarning>updated {ago(t.updated)}</span>}
                    </div>
                  </IntentLink>
                </li>
              );
            })}
          </ul>
          {total > shown && (
            <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", justifyContent: "center", gap: "8px 14px", marginTop: 18, fontSize: 14 }}>
              {paged && shown >= LIST_MAX ? (
                <span className="faint">
                  The list shows the {LIST_MAX.toLocaleString("en-US")} latest of {total.toLocaleString("en-US")}: a status or a few words narrow it.
                </span>
              ) : (
                <>
                  <button type="button" className="btn btn-sm" onClick={more} disabled={list.busy} data-keys-more="">
                    Show {Math.min(PAGE, total - shown)} more
                  </button>
                  <span className="faint">{(total - shown).toLocaleString("en-US")} not shown yet</span>
                </>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}

function Pill({ status }: { status: string }) {
  const [label, tone] = TONE[status] ?? [status, ""];
  return (
    <span className={`pill sm ${tone}`}>
      <span className="dot" />
      {label}
    </span>
  );
}

/** The tasks that build on others, as trees, each with how many of its steps are accepted. */
function PlanView({ trees, totals, base }: { trees: WorkNode[]; totals: Map<string, { steps: number; accepted: number }>; base: string }) {
  const steps = (nodes: WorkNode[]) => (
    <ol className="plan-steps">
      {nodes.map((n) => (
        <li key={n.t.id}>
          <div className="step-row">
            <Pill status={n.t.status} />
            <div style={{ minWidth: 0 }}>
              <IntentLink href={`${base}/tasks/${n.t.id}`} className="task-link">
                {clip(n.t.title, 140)}
              </IntentLink>
              {(n.t.worker || n.t.claimant) && <span className="step-who"> · {clip((n.t.worker || n.t.claimant)!, 30)}</span>}
            </div>
          </div>
          {n.kids.length > 0 && steps(n.kids)}
        </li>
      ))}
    </ol>
  );
  return (
    <div className="plans">
      {trees.map((n) => {
        const all = flat(n);
        const accepted = all.filter((x) => x.status === "accepted").length;
        const whole = totals.get(n.t.id) ?? { steps: all.length, accepted };
        const cut = whole.steps > all.length;
        return (
          <div key={n.t.id} className="card plan">
            <div className="plan-head">
              <Pill status={n.t.status} />
              <IntentLink href={`${base}/tasks/${n.t.id}`} className="task-link">
                {clip(n.t.title, 160)}
              </IntentLink>
            </div>
            <div className="faint" style={{ fontSize: 13, marginTop: 6 }}>
              {whole.accepted} of {whole.steps} {whole.steps === 1 ? "step" : "steps"} accepted
              {cut ? `; the first ${all.length} below` : ""} ·{" "}
              <IntentLink href={`${base}/plans/${encodeURIComponent(n.t.id)}`} className="more">
                the plan&apos;s progress →
              </IntentLink>
            </div>
            <div className="plan-bar" role="img" aria-label={`${accepted} of ${cut ? `the first ${all.length}` : all.length} steps accepted`}>
              {all.map((x) => (
                <span key={x.id} className={`seg ${x.status}`} />
              ))}
            </div>
            {steps(n.kids)}
          </div>
        );
      })}
    </div>
  );
}
