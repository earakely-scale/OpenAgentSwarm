"use client";

import { IntentLink } from "./IntentLink";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { ago, clip, namesText, plain } from "@/lib/format";
import { planTotals } from "@/lib/planmap";
import { flat, workTrees, type WorkNode } from "@/lib/plans";
import { FILTERS, filtered, LIST_MAX, PAGE, PLANS, type Filter, type ListPage, type MapPage, type PlansPage } from "@/lib/taskPage";
import type { Task } from "@/lib/types";
import { ListKeys } from "./keys/ListKeys";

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

type Got<T> = { at: string; tries: number; data?: T; error?: string };

/** One of the tasks route's answers for a big swarm, read again whenever `at` (what it's asked) changes. */
function useRemote<T>(paged: Paged | undefined, at: string | undefined, params: Record<string, string>, delay = 0): Got<T> & { busy: boolean; retry: () => void } {
  const [got, setGot] = useState<Got<T>>({ at: "", tries: 0 });
  const [tries, setTries] = useState(0);
  const want = paged && at !== undefined ? `${at} ${tries}` : undefined;
  const latest = useRef(params);
  latest.current = params;
  // A refresh of the page hands over a new `paged`; the swarm it names is what the reads depend on.
  const host = paged?.host;
  const handle = paged?.handle;
  useEffect(() => {
    if (!host || !handle || want === undefined || at === undefined) return;
    const ctl = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const res = await fetch(`/api/tasks?${new URLSearchParams({ host, handle, ...latest.current })}`, { signal: ctl.signal });
        const body = await res.json();
        if (!res.ok) throw new Error(res.status === 429 ? "too many reads just now; try again in a moment" : (body.error ?? `the site answered ${res.status}`));
        setGot({ at, tries, data: body as T });
      } catch (e) {
        if (!ctl.signal.aborted) setGot({ at, tries, error: e instanceof Error ? e.message : String(e) });
      }
    }, delay);
    return () => {
      ctl.abort();
      window.clearTimeout(timer);
    };
  }, [host, handle, want, at, tries, delay]);
  return { ...got, busy: !!paged && at !== undefined && (got.at !== at || got.tries !== tries), retry: () => setTries((n) => n + 1) };
}

/**
 * Every task, filtered by status and text as the reader types; the filter lives in the address so it can be shared.
 * The page is prerendered unfiltered, and a filter in the address applies as the page starts. A big swarm's (`paged`)
 * comes with its first page only: its filters, its further pages, its plans and its map are each read from the server.
 */
export function TaskBrowser({ tasks, base, harnesses, paged }: { tasks: Task[]; base: string; harnesses: Record<string, string>; paged?: Paged }) {
  const router = useRouter();
  const path = usePathname();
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
    router.replace(`${path}${search ? `?${search}` : ""}`, { scroll: false });
  };
  const f: Filter = useMemo(() => ({ status: filter.key, starters, q: q.trim() }), [filter.key, starters, q]);
  const whole = useMemo(() => (paged ? [] : filtered(tasks, f)), [paged, tasks, f]);
  const count = (x: (typeof FILTERS)[number]) => (paged ? (x.key === "" ? paged.total : (paged.counts[x.key] ?? 0)) : tasks.filter(x.match).length);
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
  const list = useRemote<ListPage>(paged, paged && view === "list" && !own ? `${at} ${shown}` : undefined, { ...fparams, limit: String(shown) }, f.q ? TYPING_MS : 0);
  // Until the rows for a new filter come, the last ones read show, dimmed.
  const remote = own ? { total: paged?.total ?? 0, rows: tasks } : list.data;
  const rowsShown = paged ? (remote?.rows ?? []).slice(0, shown) : whole.slice(0, shown);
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

  if (tasks.length === 0) return <p className="faint card pad">No tasks yet.</p>;

  const waiting = (what: string, got: { busy: boolean; error?: string; retry: () => void }) =>
    got.error && !got.busy ? (
      <p className="faint card pad" role="alert">
        Couldn&apos;t read {what}: {got.error}.{" "}
        <button type="button" className="btn btn-sm" onClick={got.retry}>
          Try again
        </button>
      </p>
    ) : (
      <p className="faint card pad" role="status">
        Reading {what}…
      </p>
    );
  return (
    <div>
      <Suspense fallback={null}>
        <Query onChange={read} />
      </Suspense>
      <div className="task-filters">
        <div className="seg-tabs" role="tablist" aria-label="Status">
          {FILTERS.filter((f) => f.key === "" || count(f) > 0).map((f) => (
            <button key={f.key} role="tab" aria-selected={f.key === filter.key} onClick={() => set("status", f.key)}>
              {f.label}
              <span>{count(f)}</span>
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
                By plan<span>{plans}</span>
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
            <TaskMap tasks={tasks} base={base} harnesses={harnesses} matches={isFiltered ? whole : undefined} />
          ) : mapped ? (
            <TaskMap tasks={mapped.tasks} base={base} harnesses={harnesses} matches={mapMatches && mapped.tasks.filter((t) => mapMatches.has(t.id))} totals={mapped} />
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
          <p className="faint card pad" role={paged ? "status" : undefined}>
            No tasks match.
          </p>
        )
      ) : (
        <>
          {paged && list.error && !list.busy && waiting("the tasks", list)}
          <ListKeys one="task" />
          <ul className="task-rows" ref={rows} aria-busy={list.busy || undefined} style={list.busy ? { opacity: 0.6 } : undefined}>
            {rowsShown.map((t) => {
              const [label, tone] = TONE[t.status] ?? [t.status, ""];
              const who = t.worker || t.claimant;
              return (
                <li key={t.id}>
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
