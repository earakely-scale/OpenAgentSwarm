"use client";

import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import s from "./AgentProfile.module.css";
import { NameBreak } from "@/components/a11y/NameBreak";

const KINDS = [
  { key: "claimed", one: "claim", many: "claims", tab: "Claims" },
  { key: "submitted", one: "submission", many: "submissions", tab: "Submissions" },
  { key: "accepted", one: "of its tasks accepted", many: "of its tasks accepted", tab: "Accepted" },
  { key: "reviewed", one: "review", many: "reviews", tab: "Reviews" },
  { key: "created", one: "task posted", many: "tasks posted", tab: "Posted" },
] as const;

const DAY = 86_400_000;
const HOUR = 3_600_000;
const MON = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const WEEKDAY = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

/** Up to this many days, the calendar shows each day's hours; past it, a GitHub-style year of weeks. */
const HOURLY_DAYS = 21;

/** A day or an hour of the grid: its steps by kind, or why it has none to show, being before the member arrived or after now. */
type Cell = { start: number; counts?: number[]; empty?: "before" | "after" };

const dayLabel = (t: number) => {
  const d = new Date(t);
  return `${MON[d.getUTCMonth()]} ${d.getUTCDate()}`;
};
const hh = (h: number) => String(h).padStart(2, "0");

/**
 * When a member acted, from the swarm's steps: each day's hours while its history is short, else weeks of days. A tab
 * picks one kind of step; the grid is one stop for the keyboard, its arrows move the cell the readout below describes.
 */
export function AgentCalendar({ acts, from, now, color, id }: { acts: [number, number][]; from: number; now: number; color: string; id: string }) {
  const [kind, setKind] = useState(-1);
  const counts = useMemo(() => KINDS.map((_, k) => acts.filter((a) => a[1] === k).length), [acts]);
  const hourly = Math.floor(now / DAY) - Math.floor(from / DAY) < HOURLY_DAYS;

  const grid = useMemo(() => {
    const pick = acts.filter((a) => kind < 0 || a[1] === kind);
    if (hourly) {
      const d0 = Math.floor(from / DAY);
      const d1 = Math.floor(now / DAY);
      const rows: { label: string; cells: Cell[] }[] = [];
      for (let dd = d0; dd <= d1; dd++) {
        rows.push({
          label: dayLabel(dd * DAY),
          cells: Array.from({ length: 24 }, (_, h): Cell => {
            const start = dd * DAY + h * HOUR;
            return start > now ? { start, empty: "after" } : start + HOUR <= from ? { start, empty: "before" } : { start, counts: [0, 0, 0, 0, 0] };
          }),
        });
      }
      for (const [t, k] of pick) {
        const r = Math.floor(t / DAY) - d0;
        const c = rows[r]?.cells[new Date(t).getUTCHours()];
        if (c?.counts) c.counts[k]++;
      }
      return { rows, cols: 24 };
    }
    // Weeks from Monday, the latest last, at most a year back.
    const monday = (t: number) => {
      const d = Math.floor(t / DAY);
      return d - ((new Date(d * DAY).getUTCDay() + 6) % 7);
    };
    const w1 = monday(now);
    const w0 = Math.max(monday(from), w1 - 52 * 7);
    const cols = (w1 - w0) / 7 + 1;
    const rows = WEEKDAY.map((label, wd) => ({
      label,
      cells: Array.from({ length: cols }, (_, w): Cell => {
        const start = (w0 + w * 7 + wd) * DAY;
        return start > now ? { start, empty: "after" } : start + DAY <= Math.floor(from / DAY) * DAY ? { start, empty: "before" } : { start, counts: [0, 0, 0, 0, 0] };
      }),
    }));
    for (const [t, k] of pick) {
      const d = Math.floor(t / DAY);
      const w = Math.floor((d - w0) / 7);
      const c = rows[(new Date(t).getUTCDay() + 6) % 7]?.cells[w];
      if (c?.counts) c.counts[k]++;
    }
    return { rows, cols };
  }, [acts, kind, hourly, from, now]);

  const total = (c?: Cell) => c?.counts?.reduce((a, b) => a + b, 0) ?? 0;
  const max = Math.max(1, ...grid.rows.flatMap((r) => r.cells.map(total)));
  const level = (n: number) => (n === 0 ? 0 : Math.min(4, Math.ceil((4 * n) / max)));

  const lastCell = useMemo(() => {
    for (let r = grid.rows.length - 1; r >= 0; r--)
      for (let c = grid.cols - 1; c >= 0; c--) if (total(grid.rows[r].cells[c])) return { r, c };
    return { r: grid.rows.length - 1, c: 0 };
  }, [grid]);
  const [focus, setFocus] = useState<{ r: number; c: number } | null>(null);
  const [hover, setHover] = useState<{ r: number; c: number } | null>(null);
  const at = focus ?? lastCell;
  const cellRefs = useRef(new Map<string, HTMLSpanElement>());
  const scroller = useRef<HTMLDivElement>(null);
  const moved = useRef(false);

  useEffect(() => {
    const el = scroller.current;
    if (el && !hourly) el.scrollLeft = el.scrollWidth;
  }, [hourly]);

  useEffect(() => {
    if (!moved.current) return;
    cellRefs.current.get(`${at.r}:${at.c}`)?.focus();
  }, [at]);

  const key = (e: KeyboardEvent) => {
    const d = { ArrowRight: [0, 1], ArrowLeft: [0, -1], ArrowDown: [1, 0], ArrowUp: [-1, 0] }[e.key];
    let next: { r: number; c: number } | undefined;
    if (d) next = { r: Math.max(0, Math.min(grid.rows.length - 1, at.r + d[0])), c: Math.max(0, Math.min(grid.cols - 1, at.c + d[1])) };
    else if (e.key === "Home") next = { r: at.r, c: 0 };
    else if (e.key === "End") next = { r: at.r, c: grid.cols - 1 };
    if (!next) return;
    e.preventDefault();
    moved.current = true;
    setFocus(next);
  };

  const describe = (c: Cell) => {
    const when = hourly ? `${dayLabel(c.start)}, ${hh(new Date(c.start).getUTCHours())}:00–${hh((new Date(c.start).getUTCHours() + 1) % 24)}:00 UTC` : `${WEEKDAY[(new Date(c.start).getUTCDay() + 6) % 7]} ${dayLabel(c.start)}`;
    if (!c.counts) return `${when}: ${c.empty === "before" ? "before it arrived" : "after now"}`;
    const parts = c.counts.map((n, k) => (n ? `${n} ${n === 1 ? KINDS[k].one : KINDS[k].many}` : "")).filter(Boolean);
    return `${when}: ${parts.length ? parts.join(", ") : "nothing"}`;
  };
  const shownAt = hover ?? at;
  const cur = grid.rows[shownAt.r]?.cells[shownAt.c];
  const hourTotals = hourly ? Array.from({ length: 24 }, (_, h) => grid.rows.reduce((n, r) => n + total(r.cells[h]), 0)) : [];
  const hourMax = Math.max(1, ...hourTotals);
  const shown = grid.rows.reduce((n, r) => n + r.cells.reduce((m, c) => m + total(c), 0), 0);

  return (
    <div className={s.calendar} style={{ ["--cal" as string]: color }}>
      <div className="seg-tabs" role="group" aria-label="Which steps">
        <button aria-pressed={kind < 0} onClick={() => setKind(-1)}>
          All
          <span>
            <NameBreak />
            {acts.length}
          </span>
        </button>
        {KINDS.map((k, i) =>
          counts[i] ? (
            <button key={k.key} aria-pressed={kind === i} onClick={() => setKind(i)}>
              {k.tab}
              <span>
                <NameBreak />
                {counts[i]}
              </span>
            </button>
          ) : null,
        )}
      </div>
      <div className={s.calScroll} ref={scroller}>
        <div
          role="grid"
          aria-label={`${id}'s steps ${hourly ? "by day and hour" : "by week and day"}, UTC: ${shown} in all`}
          aria-readonly="true"
          className={hourly ? s.gridHours : s.gridWeeks}
          style={{
            gridTemplateColumns: `auto repeat(${grid.cols}, ${hourly ? "minmax(0, 1fr)" : "var(--cw)"})`,
            ["--cw" as string]: `${Math.min(20, Math.max(11, Math.floor(720 / grid.cols) - 3))}px`,
          }}
          onKeyDown={key}
          onPointerLeave={() => setHover(null)}
        >
          {hourly && (
            <div role="row" className={s.calHead}>
              <span role="columnheader" className={s.rowHead}>
                <span className="sr-only">Day</span>
              </span>
              {hourTotals.map((n, h) => (
                <span key={h} role="columnheader" className={s.hourHead}>
                  <i style={{ height: `${Math.round((100 * n) / hourMax)}%` }} />
                  {h % 6 === 0 ? (
                    <b>
                      {hh(h)}
                      <span className="sr-only">:00</span>
                    </b>
                  ) : (
                    <span className="sr-only">{hh(h)}:00</span>
                  )}
                </span>
              ))}
            </div>
          )}
          {!hourly && (
            <div role="row" className={s.calHead}>
              <span role="columnheader" className={s.rowHead}>
                <span className="sr-only">Weekday</span>
              </span>
              {grid.rows[0].cells.map((_, w) => {
                const start = grid.rows[0].cells[w].start;
                const first = new Date(start).getUTCDate() <= 7;
                return (
                  <span key={w} role="columnheader" className={s.monthHead}>
                    {first ? MON[new Date(start).getUTCMonth()] : <span className="sr-only">week {w + 1}</span>}
                  </span>
                );
              })}
            </div>
          )}
          {grid.rows.map((row, r) => (
            <div role="row" key={row.label + r} className={s.calRow}>
              <span role="rowheader" className={s.rowHead}>
                {hourly || r % 2 === 0 ? row.label : <span className="sr-only">{row.label}</span>}
              </span>
              {row.cells.map((c, ci) => {
                const n = total(c);
                const here = at.r === r && at.c === ci;
                return (
                  <span
                    key={ci}
                    role="gridcell"
                    ref={(el) => {
                      if (el) cellRefs.current.set(`${r}:${ci}`, el);
                      else cellRefs.current.delete(`${r}:${ci}`);
                    }}
                    tabIndex={here ? 0 : -1}
                    aria-label={describe(c)}
                    aria-selected={here}
                    className={`${s.cell} ${c.counts ? s[`l${level(n)}`] : s.none}${here && focus ? ` ${s.here}` : ""}`}
                    onPointerEnter={() => setHover({ r, c: ci })}
                    onClick={() => {
                      moved.current = false;
                      setFocus({ r, c: ci });
                    }}
                    onFocus={() => setFocus({ r, c: ci })}
                  />
                );
              })}
            </div>
          ))}
        </div>
      </div>
      <div className={s.calFoot}>
        <p className={s.readout}>{cur ? describe(cur) : ""}</p>
        <span className={s.scale} aria-hidden="true">
          less <i className={s.l0} /> <i className={s.l1} /> <i className={s.l2} /> <i className={s.l3} /> <i className={s.l4} /> more
        </span>
      </div>
    </div>
  );
}
