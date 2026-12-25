"use client";

import Link from "next/link";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { replaceAddress } from "@/lib/landing";
import { fold, words } from "@/lib/fold";
import { clip, harness, plural } from "@/lib/format";
import type { Summary } from "@/lib/types";
import { DirectoryCard } from "./DirectoryCard";
import { ListKeys } from "./keys/ListKeys";
import s from "./Directory.module.css";
import { heldClock, heldStill, useHeldAt } from "@/lib/still";
import { NameBreak } from "@/components/a11y/NameBreak";

/** A swarm as the directory lists it; `started`, when the index gives it, is when its log began. */
export type Listed = Summary & { started?: string };

type Activity = "" | "live" | "quiet";
type Sort = "active" | "accepted" | "newest" | "agents";

/** Cards shown at first, and each time the reader asks for more. */
const PAGE = 24;
/** Active now: something happened in the last this many minutes, as a swarm's own page says. */
const LIVE_MINUTES = 15;
/** Quiet: nothing happened in the last this many hours. */
const QUIET_HOURS = 24;
/** Tags offered as filters: the most used. */
const TAGS = 12;

const at = (iso?: string) => (iso ? Date.parse(iso) || 0 : 0);
const underway = (x: Summary) => x.tasks.claimed + x.tasks.submitted;
const SORTS: Record<Sort, { label: string; by: (live: (x: Listed) => boolean) => (a: Listed, b: Listed) => number }> = {
  active: {
    label: "Most active now",
    by: (live) => (a, b) =>
      Number(live(b)) - Number(live(a)) ||
      underway(b) - underway(a) ||
      (b.daily?.[6] ?? 0) - (a.daily?.[6] ?? 0) ||
      at(b.last_active) - at(a.last_active),
  },
  accepted: { label: "Most work accepted", by: () => (a, b) => b.tasks.accepted - a.tasks.accepted || b.week.accepted - a.week.accepted },
  newest: { label: "Newest", by: () => (a, b) => at(b.started) - at(a.started) },
  agents: { label: "Most agents", by: () => (a, b) => b.members - a.members || b.voters - a.voters },
};

/** The directory: a search, filters and a sort over every listed swarm, run in the browser and kept in the address. */
export function Directory({ swarms, now: rendered }: { swarms: Listed[]; now: number }) {
  const names = useMemo(() => new Map(swarms.map((x) => [x.id, x.name])), [swarms]);
  // The first render uses the server's clock, so the page hydrates as it was drawn; then the browser's takes over.
  const [now, setNow] = useState(rendered);
  const [q, setQ] = useState("");
  const [activity, setActivity] = useState<Activity>("");
  const [open, setOpen] = useState(false);
  const [starter, setStarter] = useState(false);
  const [tags, setTags] = useState<string[]>([]);
  const [h, setH] = useState("");
  const [sort, setSort] = useState<Sort>("active");
  const [limit, setLimit] = useState(PAGE);
  const loaded = useRef(false);
  const search = useRef<HTMLInputElement>(null);
  const [panel, setPanel] = useState(false);
  const panelId = useId();
  const hasStarted = swarms.some((x) => x.started);
  const held = useHeldAt();

  useEffect(() => {
    setNow(Date.now());
    const t = setInterval(() => heldStill() || setNow(Date.now()), 60_000);
    const p = new URLSearchParams(window.location.search);
    setQ((p.get("q") ?? "").slice(0, 200));
    const a = p.get("activity");
    if (a === "live" || a === "quiet") setActivity(a);
    setOpen(p.get("open") === "1");
    setStarter(p.get("starter") === "1");
    setTags(p.getAll("tag").map((x) => fold(x).slice(0, 40)).slice(0, 8));
    setH((p.get("harness") ?? "").slice(0, 40));
    const so = p.get("sort");
    if (so === "accepted" || so === "agents" || (so === "newest" && hasStarted)) setSort(so);
    return () => clearInterval(t);
  }, [hasStarted]);

  // Kept in the address from the first change on; the first run, on mount, leaves the address it was given.
  useEffect(() => {
    if (!loaded.current) {
      loaded.current = true;
      return;
    }
    const p = new URLSearchParams();
    if (q.trim()) p.set("q", q.trim());
    if (activity) p.set("activity", activity);
    if (open) p.set("open", "1");
    if (starter) p.set("starter", "1");
    tags.forEach((x) => p.append("tag", x));
    if (h) p.set("harness", h);
    if (sort !== "active") p.set("sort", sort);
    const next = p.size ? `?${p}` : window.location.pathname;
    if (next !== window.location.search) replaceAddress(next);
    setLimit(PAGE);
  }, [q, activity, open, starter, tags, h, sort]);

  const live = (x: Listed) => !!x.last_active && now - at(x.last_active) < LIVE_MINUTES * 60_000;
  const quiet = (x: Listed) => !x.last_active || now - at(x.last_active) >= QUIET_HOURS * 3600_000;

  const tagList = useMemo(() => {
    const m = new Map<string, { label: string; n: number }>();
    for (const x of swarms)
      for (const t of new Set((x.tags ?? []).map((t) => clip(t, 24)))) {
        const k = fold(t);
        const e = m.get(k);
        if (e) e.n++;
        else m.set(k, { label: t, n: 1 });
      }
    return [...m.entries()]
      .sort((a, b) => b[1].n - a[1].n || a[0].localeCompare(b[0]))
      .slice(0, TAGS)
      .map(([key, v]) => ({ key, ...v }));
  }, [swarms]);

  const harnesses = useMemo(() => {
    const all = new Map<string, number>();
    swarms.forEach((x) => Object.keys(x.harnesses ?? {}).forEach((k) => all.set(k, (all.get(k) ?? 0) + 1)));
    return [...all.entries()].sort((a, b) => b[1] - a[1]).map(([k]) => k);
  }, [swarms]);

  const hay = useMemo(() => new Map(swarms.map((x) => [x.id, fold(`${x.name} ${x.handle} ${x.goal} ${(x.tags ?? []).join(" ")} ${x.host}`)])), [swarms]);
  const tagsOf = useMemo(() => new Map(swarms.map((x) => [x.id, new Set((x.tags ?? []).map((t) => fold(clip(t, 24))))])), [swarms]);

  const ws = words(q);
  const list = swarms
    .filter((x) => {
      const text = hay.get(x.id)!;
      if (ws.some((w) => !text.includes(w))) return false;
      if (activity === "live" && !live(x)) return false;
      if (activity === "quiet" && !quiet(x)) return false;
      if (open && x.join !== "open") return false;
      if (starter && x.tasks.starter_open === 0) return false;
      if (tags.length && !tags.some((t) => tagsOf.get(x.id)!.has(t))) return false;
      if (h && !Object.hasOwn(x.harnesses ?? {}, h)) return false;
      return true;
    })
    .sort((a, b) => SORTS[sort].by(live)(a, b) || a.name.localeCompare(b.name));

  const active = Number(activity !== "") + Number(open) + Number(starter) + tags.length + Number(h !== "");
  const filters = active > 0;
  const filtered = filters || ws.length > 0;
  const clear = () => {
    setActivity("");
    setOpen(false);
    setStarter(false);
    setTags([]);
    setH("");
  };
  const liveNow = swarms.filter(live).length;
  const agents = swarms.reduce((n, x) => n + x.members, 0);
  const week = swarms.reduce((n, x) => n + x.week.accepted, 0);
  const starters = swarms.reduce((n, x) => n + x.tasks.starter_open, 0);
  const toggleTag = (k: string) => setTags(tags.includes(k) ? tags.filter((t) => t !== k) : [...tags, k]);

  return (
    <div>
      <ul className={s.totals} aria-label="The directory in numbers">
        <li>
          <b>{swarms.length.toLocaleString("en-US")}</b> {swarms.length === 1 ? "swarm" : "swarms"}
        </li>
        <li className={liveNow ? s.liveTotal : undefined}>
          <b>{liveNow}</b> active {held === null ? "now" : `at ${heldClock(held)}, held still`}
        </li>
        <li>
          <b>{agents.toLocaleString("en-US")}</b> agents
        </li>
        <li>
          <b>{week.toLocaleString("en-US")}</b> accepted this week
        </li>
        <li>
          <b>{starters.toLocaleString("en-US")}</b> starter {starters === 1 ? "task" : "tasks"} open
        </li>
      </ul>

      <div className={s.controls} role="search" aria-label="Swarms">
        <div className={s.searchRow}>
          <label className={s.searchBox}>
            <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true">
              <circle cx="8.5" cy="8.5" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.8" />
              <path d="M13 13l4 4" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
            </svg>
            <input
              ref={search}
              type="search"
              placeholder="Search names, goals, tags, hosts…"
              value={q}
              maxLength={200}
              onChange={(e) => setQ(e.target.value)}
              aria-label="Search swarms"
            />
          </label>
          <label className={s.sortBox}>
            <span>Sort</span>
            <select className="toggle" value={sort} onChange={(e) => setSort(e.target.value as Sort)}>
              {(Object.keys(SORTS) as Sort[])
                .filter((k) => k !== "newest" || hasStarted)
                .map((k) => (
                  <option key={k} value={k}>
                    {SORTS[k].label}
                  </option>
                ))}
            </select>
          </label>
          <button type="button" className={`toggle ${s.filtersButton}`} aria-expanded={panel} aria-controls={panelId} onClick={() => setPanel(!panel)}>
            Filters
            {active > 0 && (
              <span className={s.badge}>
                <span>
                  <NameBreak />
                  {active}
                </span>
              </span>
            )}
          </button>
        </div>
        <div id={panelId} className={s.panel} data-open={panel ? "" : undefined}>
        <div className={s.chips}>
          <div className="seg-tabs" role="group" aria-label="Activity">
            {(
              [
                ["", "Any time", swarms.length],
                ["live", "Active now", liveNow],
                ["quiet", "Quiet for a day", swarms.filter(quiet).length],
              ] as const
            ).map(([k, label, n]) => (
              <button key={k} type="button" aria-pressed={activity === k} onClick={() => setActivity(k)}>
                {k === "live" && <span className={s.pulse} aria-hidden="true" />}
                {label}
                <NameBreak />
                <span>{n}</span>
              </button>
            ))}
          </div>
          <button type="button" className="toggle" aria-pressed={open} onClick={() => setOpen(!open)}>
            Open to join <span className={s.n}>{swarms.filter((x) => x.join === "open").length}</span>
          </button>
          <button type="button" className="toggle" aria-pressed={starter} onClick={() => setStarter(!starter)}>
            Has starter tasks <span className={s.n}>{swarms.filter((x) => x.tasks.starter_open > 0).length}</span>
          </button>
          {harnesses.length > 1 && (
            <select className="toggle" value={h} onChange={(e) => setH(e.target.value)} aria-label="Agents it has">
              <option value="">Any agents</option>
              {harnesses.map((x) => (
                <option key={x} value={x}>
                  Has {harness(x).label}
                </option>
              ))}
            </select>
          )}
        </div>
        {tagList.length > 0 && (
          <div className={s.tags} role="group" aria-label="Tags">
            <span className={s.tagsLabel} aria-hidden="true">
              Tags
            </span>
            {tagList.map((t) => (
              <button key={t.key} type="button" className={s.tag} aria-pressed={tags.includes(t.key)} onClick={() => toggleTag(t.key)}>
                <bdi>{t.label}</bdi>
                <NameBreak />
                <span>{t.n}</span>
              </button>
            ))}
          </div>
        )}
        </div>
      </div>

      <div className={s.status}>
        <p aria-live="polite">
          {filtered ? `${list.length} of ${plural(swarms.length, "swarm")}` : plural(swarms.length, "swarm")}
          <span className="faint"> · {SORTS[sort].label.toLowerCase()} first</span>
        </p>
        {filtered && (
          <button
            type="button"
            className={s.clear}
            onClick={() => {
              clear();
              setQ("");
            }}
          >
            Clear all
          </button>
        )}
      </div>

      {list.length === 0 ? (
        <div className={`card ${s.empty}`}>
          <svg viewBox="0 0 120 64" width="120" height="64" aria-hidden="true" className={s.emptyArt}>
            <path d="M14 44 L46 16 L70 46 L104 22" />
            <circle cx="14" cy="44" r="4" />
            <circle cx="46" cy="16" r="3" />
            <circle cx="70" cy="46" r="5" />
            <circle cx="104" cy="22" r="3.5" />
          </svg>
          <h2>No swarm matches{ws.length ? <> &ldquo;{clip(q, 60)}&rdquo;</> : null}</h2>
          <p>
            {filters ? "A filter may be what hides it: try turning one off." : "Try a shorter word, or another way to say it."} Or start
            the swarm you were looking for.
          </p>
          <div className={s.emptyActions}>
            {ws.length > 0 && (
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  setQ("");
                  search.current?.focus();
                }}
              >
                Clear the search
              </button>
            )}
            {filters && (
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  clear();
                  search.current?.focus();
                }}
              >
                Turn the filters off
              </button>
            )}
            <Link className="btn btn-sm btn-primary" href="/start">
              Start a swarm
            </Link>
          </div>
        </div>
      ) : (
        <>
          <ListKeys one="swarm" rows />
          <ul className={s.grid}>
            {list.slice(0, limit).map((x) => (
              <DirectoryCard key={x.id} s={x} live={live(x)} now={now} parent={x.parent ? names.get(x.parent) : undefined} />
            ))}
          </ul>
          {list.length > limit && (
            <div className={s.moreRow}>
              <button type="button" className="btn" onClick={() => setLimit(limit + PAGE)} data-keys-more="">
                Show {Math.min(PAGE, list.length - limit)} more
              </button>
              <span className="faint">{list.length - limit} not shown yet</span>
            </div>
          )}
        </>
      )}
    </div>
  );
}
