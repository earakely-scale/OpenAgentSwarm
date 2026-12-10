"use client";

import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useShortcuts } from "@/components/keys/registry";
import { SheetFrame } from "@/components/SheetFrame";
import { clockText, dayText } from "@/lib/benchMath";
import { clip, harness, plural } from "@/lib/format";
import { landed, linesLabel, newness, runLabel, shortAge, summarize, toRuns, type Run } from "@/lib/provenanceRuns";
import type { Blame } from "@/lib/provenanceTypes";
import { agentShades } from "@/lib/shades";
import { BlameCard, Who } from "./parts";
import s from "./WhoWrote.module.css";

type Props = { blame: Blame; host: string; handle: string; anchor: RefObject<HTMLDivElement | null> };

/** Past this many pixels around the screen the gutter draws no runs: a long file's thousands stay cheap. */
const MARGIN = 900;
/**
 * Below this width of the code the gutter is bars alone, one strip to tap rather than a button a line high: a tap opens
 * the card of the run under it as a sheet, which steps to the runs beside it.
 */
const NARROW = 640;
/** Where a card may start: below the site's header and the swarm's tabs, which stay at the top as the page scrolls. */
const BELOW_TABS = 120;
const KEY = "oas:who-wrote";
const sheetLook = { sheet: s.sheet, head: s.sheetHead, line: s.sheetLine };

/** Each run's top in the code, from the line it starts on, and the last's bottom: as many as the page shows lines for. */
function measure(code: HTMLElement, runs: Run[]): number[] {
  const base = code.getBoundingClientRect().top;
  const tops: number[] = [];
  let bottom = 0;
  for (const r of runs) {
    const first = document.getElementById(`L${r.start}`);
    if (!first || !code.contains(first)) break;
    const box = first.getBoundingClientRect();
    if (!box.height) break;
    tops.push(box.top - base);
    const last = document.getElementById(`L${r.start + r.count - 1}`);
    bottom = (last && code.contains(last) ? last.getBoundingClientRect().bottom : box.bottom) - base;
  }
  if (tops.length) tops.push(bottom);
  return tops;
}

/** The first run whose bottom is below y. */
function runAt(tops: number[], y: number) {
  let lo = 0;
  let hi = tops.length - 1;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (tops[mid + 1] <= y) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/**
 * Who wrote the file: a line over its code saying how many agents and tasks did, and when, with a toggle that draws a
 * gutter of runs beside the code, each in its worker's harness colour (newer work brighter), with a card on hover or
 * focus naming its task, worker, reviewer and commit. The gutter is drawn into the code's own box, beside React's
 * nodes, which it never touches.
 */
/** The gutter's own keys, which answer while one of its runs has focus (onKey below), listed in the help while it shows. */
const IN_RUNS = "In Who wrote this, on a run of lines";
const RUN_KEYS = [
  { keys: ["ArrowUp", "ArrowDown"], does: "The run before or after", where: IN_RUNS },
  { keys: ["PageUp", "PageDown"], does: "Ten runs back or on", where: IN_RUNS },
  { keys: ["Home", "End"], does: "The first or the last run", where: IN_RUNS },
  { keys: ["Enter", " "], does: "Open the run's links", where: IN_RUNS },
  { keys: ["Escape"], does: "Close them", where: IN_RUNS },
];

export function WhoWrote({ blame, host, handle, anchor }: Props) {
  const runs = useMemo(() => toRuns(blame), [blame]);
  const sum = useMemo(() => summarize(blame), [blame]);
  const fresh = useMemo(() => newness(blame), [blame]);
  const [on, setOn] = useState(false);
  const [code, setCode] = useState<HTMLElement>();
  const [tops, setTops] = useState<number[]>([]);
  const [narrow, setNarrow] = useState(false);
  const [view, setView] = useState<[number, number]>([0, 0]);
  const [active, setActive] = useState(0);
  const [card, setCard] = useState<{ run: number; pinned: boolean }>();
  const [sheet, setSheet] = useState<number>();
  useShortcuts(on ? RUN_KEYS : []);
  /** The sheet was opened from a run's button, which the keyboard goes back to when it closes. */
  const sheetByKey = useRef(false);
  const cardRef = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLDivElement>(null);
  const timers = useRef<{ show?: ReturnType<typeof setTimeout>; hide?: ReturnType<typeof setTimeout> }>({});
  const cardId = useId();
  const where = useMemo(() => ({ host, handle }), [host, handle]);

  useEffect(() => {
    const host = anchor.current?.closest("section");
    const el = host?.querySelector<HTMLElement>(".code-file");
    if (el) setCode(el);
    try {
      if (localStorage.getItem(KEY) === "1" && blame.ranges.length) setOn(true);
    } catch {}
  }, [anchor, blame.ranges.length]);

  // A Markdown file shows its code under Source: the gutter is drawn while that is open, and asking for it opens it.
  const [sourceOpen, setSourceOpen] = useState(true);
  useEffect(() => {
    const d = code?.closest("details");
    if (!d) return;
    const read = () => setSourceOpen(d.open);
    read();
    d.addEventListener("toggle", read);
    return () => d.removeEventListener("toggle", read);
  }, [code]);

  const toggle = () => {
    const source = code?.closest("details");
    if (on && source && !source.open) {
      source.open = true;
      return;
    }
    const next = !on;
    setOn(next);
    setCard(undefined);
    try {
      localStorage.setItem(KEY, next ? "1" : "0");
    } catch {}
    if (next && source) source.open = true;
  };

  // The gutter's room in the code's box, the runs measured where their lines are, again as the box changes.
  useLayoutEffect(() => {
    if (!on || !code) return;
    code.classList.add(s.host);
    const box = code.closest("section");
    box?.classList.add(s.clipBox);
    let frame = 0;
    // A Markdown file's code is under Source: while that is closed, there are no lines to draw beside.
    const source = code.closest("details");
    const read = () => {
      frame = 0;
      const n = code.clientWidth < NARROW;
      code.classList.toggle(s.hostNarrow, n);
      setNarrow(n);
      setTops(source && !source.open ? [] : measure(code, runs));
    };
    let live = true;
    const again = () => {
      if (live && !frame) frame = requestAnimationFrame(read);
    };
    read();
    const ro = new ResizeObserver(again);
    ro.observe(code);
    source?.addEventListener("toggle", again);
    document.fonts?.ready.then(again);
    return () => {
      live = false;
      ro.disconnect();
      source?.removeEventListener("toggle", again);
      cancelAnimationFrame(frame);
      code.classList.remove(s.host, s.hostNarrow);
      box?.classList.remove(s.clipBox);
      setTops([]);
    };
  }, [on, code, runs]);

  // The part of the code on screen, for the runs the gutter draws.
  useEffect(() => {
    if (!on || !code) return;
    let frame = 0;
    const read = () => {
      frame = 0;
      const top = -code.getBoundingClientRect().top;
      setView([top - MARGIN, top + innerHeight + MARGIN]);
    };
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(read);
    };
    read();
    addEventListener("scroll", onScroll, { passive: true });
    addEventListener("resize", onScroll);
    return () => {
      cancelAnimationFrame(frame);
      removeEventListener("scroll", onScroll);
      removeEventListener("resize", onScroll);
    };
  }, [on, code]);

  // A link to a line (#L40) puts the keyboard's place on the run that holds it.
  useEffect(() => {
    if (!on) return;
    const m = /^#L(\d{1,7})$/.exec(location.hash);
    if (!m) return;
    const line = Number(m[1]);
    const i = runs.findIndex((r) => line >= r.start && line < r.start + r.count);
    if (i >= 0) setActive(i);
  }, [on, runs]);

  const hide = useCallback(() => {
    clearTimeout(timers.current.show);
    setCard(undefined);
  }, []);

  const focusRun = useCallback(
    (i: number) => {
      const n = Math.max(0, Math.min(runs.length - 1, i));
      setActive(n);
      requestAnimationFrame(() => {
        const el = bar.current?.querySelector<HTMLElement>(`[data-run="${n}"]`);
        el?.focus({ preventScroll: true });
        el?.scrollIntoView({ block: "nearest" });
      });
    },
    [runs.length],
  );

  const openSheet = (i: number, byKey: boolean) => {
    sheetByKey.current = byKey;
    setActive(i);
    setSheet(i);
  };

  /** The sheet's run moves to the one beside it, whose lines are brought into sight above the sheet. */
  const stepSheet = (i: number) => {
    const n = Math.max(0, Math.min(runs.length - 1, i));
    setActive(n);
    setSheet(n);
    const line = document.getElementById(`L${runs[n].start}`);
    if (line) scrollTo({ top: scrollY + line.getBoundingClientRect().top - BELOW_TABS - 24 });
  };

  const closeSheet = () => {
    const at = sheet;
    setSheet(undefined);
    if (sheetByKey.current && at !== undefined) focusRun(at);
  };

  /** A tap on the narrow gutter's strip opens the run under it; its buttons, which take no pointer there, are the keyboard's. */
  const tapStrip = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || !code || tops.length < 2) return;
    const y = e.clientY - code.getBoundingClientRect().top;
    if (y < tops[0] || y > tops[tops.length - 1]) return;
    openSheet(runAt(tops, y), false);
  };

  const onKey = (e: ReactKeyboardEvent<HTMLButtonElement>, i: number) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const step: Record<string, number> = { ArrowDown: 1, ArrowUp: -1, PageDown: 10, PageUp: -10 };
    if (e.key in step) {
      e.preventDefault();
      focusRun(i + step[e.key]);
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      focusRun(e.key === "Home" ? 0 : runs.length - 1);
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      if (narrow) openSheet(i, true);
      else {
        setCard({ run: i, pinned: true });
        requestAnimationFrame(() => cardRef.current?.querySelector<HTMLElement>("a")?.focus());
      }
    } else if (e.key === "Escape") hide();
  };

  // The card stays by its run, right of the gutter, and goes once the run is off the screen.
  const [pos, setPos] = useState<{ top: number; left: number }>();
  useLayoutEffect(() => {
    if (!card || !code) return;
    const place = () => {
      const c = cardRef.current;
      const el = bar.current?.querySelector<HTMLElement>(`[data-run="${card.run}"]`);
      if (!c || !el) return;
      const r = el.getBoundingClientRect();
      if (r.bottom < 0 || r.top > innerHeight) {
        if (!card.pinned) hide();
        return;
      }
      const gap = 16;
      const h = c.offsetHeight;
      const top = Math.max(Math.min(BELOW_TABS, innerHeight - h - gap), Math.min(Math.max(r.top - 8, BELOW_TABS), innerHeight - h - gap));
      const left = Math.max(gap, Math.min(r.right + 10, innerWidth - c.offsetWidth - gap));
      setPos({ top, left });
    };
    place();
    addEventListener("scroll", place, { passive: true });
    addEventListener("resize", place);
    return () => {
      removeEventListener("scroll", place);
      removeEventListener("resize", place);
    };
  }, [card, code, hide]);

  // Escape closes any card, one the pointer opened too (WCAG 1.4.13), and gives focus back to its run if it was in
  // the card; a click away closes a pinned one.
  useEffect(() => {
    if (!card) return;
    const away = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!cardRef.current?.contains(t) && !bar.current?.querySelector(`[data-run="${card.run}"]`)?.contains(t)) hide();
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const inside = cardRef.current?.contains(document.activeElement);
      hide();
      if (inside) focusRun(card.run);
    };
    if (card.pinned) document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [card, hide, focusRun]);

  const shown = card ?? (sheet !== undefined ? { run: sheet, pinned: true } : undefined);
  const lit = shown ? runs[shown.run] : undefined;
  const drawn: number[] = [];
  if (on && tops.length > 1) {
    const n = tops.length - 1;
    for (let i = runAt(tops, view[0]); i < n && tops[i] < view[1]; i++) drawn.push(i);
    if (active < n && !drawn.includes(active)) drawn.push(active);
  }
  const color = (r: Run) => harness(blame.changes[r.change]?.harness).color;
  const glow = (r: Run) => (r.change >= 0 ? 0.42 + 0.58 * fresh[r.change] : 0.3);

  const gutter =
    on && code && tops.length > 1
      ? createPortal(
          <div className={s.layer} style={{ height: tops[tops.length - 1] + 12 }}>
            {lit && (
              <div
                className={s.lit}
                aria-hidden="true"
                style={{ top: tops[runs.indexOf(lit)], height: tops[runs.indexOf(lit) + 1] - tops[runs.indexOf(lit)], "--c": color(lit) } as CSSProperties}
              />
            )}
            <div
              ref={bar}
              className={`${s.gutter}${narrow ? ` ${s.narrow}` : ""}`}
              role="toolbar"
              aria-orientation="vertical"
              aria-label={`Who wrote each of the file's ${plural(runs.length, "run")} of lines. Arrow keys move between runs; Enter opens one's links; Escape closes them.`}
              onClick={narrow ? tapStrip : undefined}
            >
              {drawn.map((i) => {
                const r = runs[i];
                const ch = blame.changes[r.change];
                const top = tops[i];
                const h = tops[i + 1] - top;
                const tall = h >= 17;
                const label = !narrow && tall;
                // The words a label shows start the run's name, so a reader who says what they see reaches it (WCAG 2.5.3).
                const shows = ch ? `${ch.author ? clip(ch.author, 28) : "an unknown worker"} ${shortAge(ch.accepted || ch.submitted)}`.trim() : "no task";
                return (
                  <button
                    key={i}
                    type="button"
                    data-run={i}
                    className={`${s.run}${shown?.run === i ? ` ${s.on}` : ""}${i > 0 ? ` ${s.next}` : ""}`}
                    style={{ top, height: h, "--c": color(r), "--o": glow(r) } as CSSProperties}
                    tabIndex={i === active ? 0 : -1}
                    aria-label={label ? `${shows}, ${runLabel(blame, r)}` : runLabel(blame, r)}
                    aria-describedby={card?.run === i ? cardId : undefined}
                    onFocus={() => {
                      setActive(i);
                      if (!narrow && card?.run !== i) setCard({ run: i, pinned: false });
                    }}
                    onBlur={(e) => {
                      if (!cardRef.current?.contains(e.relatedTarget as Node | null) && !card?.pinned) hide();
                    }}
                    onPointerEnter={(e) => {
                      if (e.pointerType === "touch" || narrow) return;
                      clearTimeout(timers.current.hide);
                      clearTimeout(timers.current.show);
                      if (card?.pinned) return;
                      timers.current.show = setTimeout(() => setCard({ run: i, pinned: false }), card ? 60 : 180);
                    }}
                    onPointerLeave={() => {
                      clearTimeout(timers.current.show);
                      timers.current.hide = setTimeout(() => setCard((c) => (c && !c.pinned && !cardRef.current?.matches(":hover") ? undefined : c)), 220);
                    }}
                    onClick={() => {
                      if (narrow) openSheet(i, true);
                      else setCard({ run: i, pinned: true });
                    }}
                    onKeyDown={(e) => onKey(e, i)}
                  >
                    {label && (
                      <span className={s.label} aria-hidden="true">
                        {ch ? <Who id={ch.author} h={ch.harness} plain /> : <span className={s.none}>no task</span>}{" "}
                        <span className={s.age}>{ch ? shortAge(ch.accepted || ch.submitted) : ""}</span>
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          </div>,
          code,
        )
      : null;

  const cardView =
    card &&
    !narrow &&
    runs[card.run] &&
    createPortal(
      <div
        ref={cardRef}
        id={cardId}
        className={s.card}
        role={card.pinned ? "dialog" : "tooltip"}
        aria-label={card.pinned ? runLabel(blame, runs[card.run]) : undefined}
        style={pos ? { top: pos.top, left: pos.left } : { visibility: "hidden", top: 0, left: 0 }}
        onPointerEnter={() => clearTimeout(timers.current.hide)}
        onPointerLeave={() => {
          if (!card.pinned) timers.current.hide = setTimeout(hide, 220);
        }}
        onBlur={(e) => {
          const to = e.relatedTarget as Node | null;
          if (to && !cardRef.current?.contains(to) && !bar.current?.contains(to)) hide();
        }}
        onKeyDown={(e) => {
          // A pinned card sits at the end of the page: Tab off either end of it goes back to its run, not on to the
          // address bar and the top of the page.
          if (!card.pinned || e.key !== "Tab") return;
          const all = [...e.currentTarget.querySelectorAll<HTMLElement>("a[href], button")].filter((el) => el.tabIndex >= 0);
          if (document.activeElement !== (e.shiftKey ? all[0] : all[all.length - 1])) return;
          e.preventDefault();
          hide();
          focusRun(card.run);
        }}
      >
        <BlameCard blame={blame} run={runs[card.run]} where={where} />
      </div>,
      document.body,
    );

  return (
    <>
      <Summary blame={blame} sum={sum} on={on && sourceOpen} toggle={toggle} where={where} />
      {gutter}
      {cardView}
      {sheet !== undefined && runs[sheet] && (
        <SheetFrame
          eyebrow={`Who wrote ${linesLabel(runs[sheet].start, runs[sheet].count).toLowerCase()}`}
          title={sheetTitle(blame, runs[sheet])}
          onClose={closeSheet}
          classes={sheetLook}
        >
          <BlameCard blame={blame} run={runs[sheet]} where={where} inSheet />
          {runs.length > 1 && (
            <nav className={s.step} aria-label="The runs beside it">
              {[-1, 1].map((d) => {
                const r = runs[sheet + d];
                const label = r ? linesLabel(r.start, r.count) : d < 0 ? "None above" : "None below";
                // At either end the button stays focusable, only saying it can't step, so focus never drops out of the sheet.
                return (
                  <button
                    key={d}
                    type="button"
                    className="btn"
                    aria-disabled={!r || undefined}
                    onClick={() => r && stepSheet(sheet + d)}
                    aria-label={r ? `The run ${d < 0 ? "above" : "below"}: ${label}` : undefined}
                  >
                    {d < 0 && <span aria-hidden="true">↑</span>}
                    <span className={s.stepText}>{label}</span>
                    {d > 0 && <span aria-hidden="true">↓</span>}
                  </button>
                );
              })}
            </nav>
          )}
        </SheetFrame>
      )}
    </>
  );
}

/** The line over the code: who wrote the file, a bar of their shares, and the gutter's toggle. */
function Summary({ blame, sum, on, toggle, where }: { blame: Blame; sum: ReturnType<typeof summarize>; on: boolean; toggle: () => void; where: { host: string; handle: string } }) {
  if (blame.skipped === "large") {
    return (
      <p className={`${s.summary} ${s.quiet}`}>
        This file is over 1 MB, more than the index credits line by line; its history lists the changes that touched it.
      </p>
    );
  }
  const total = blame.ranges.reduce((n, r) => n + r[1], 0);
  const agents = sum.shares.filter((x) => x.agent);
  const one = agents.length === 1 ? agents[0] : undefined;
  const shade = agentShades(agents);
  return (
    <div className={s.summary}>
      <div className={s.shares} role="img" aria-label={`Lines by worker: ${[...agents.map((a) => `${a.agent} ${Math.round((100 * a.lines) / total)}%`), ...(sum.none ? [`no task ${Math.round((100 * sum.none) / total)}%`] : [])].join(", ")}`}>
        {agents.map((a, i) => (
          <i key={a.agent} title={`${a.agent}: ${plural(a.lines, "line")}`} style={{ flexGrow: a.lines, background: shade[i] }} />
        ))}
        {sum.none > 0 && <i className={s.noneShare} title={`${plural(sum.none, "line")} no accepted change brought`} style={{ flexGrow: sum.none }} />}
      </div>
      <p className={s.said}>
        Written by{" "}
        {one ? (
          <Who id={one.agent} h={one.harness} where={where} />
        ) : (
          <b>{plural(agents.length, "agent")}</b>
        )}{" "}
        in <b>{plural(sum.tasks, "task")}</b>
        {sum.first && sum.latest && <Accepted first={landed(sum.first)} latest={landed(sum.latest)} />}
        {sum.none > 0 && <span className={s.quiet}>; {plural(sum.none, "line")} no accepted change brought</span>}
        {blame.blamed < blame.lines && <span className={s.quiet}>; its first {blame.blamed.toLocaleString("en-US")} lines</span>}
      </p>
      <button type="button" className={`btn btn-sm ${s.toggle}`} aria-pressed={on} onClick={toggle}>
        <svg viewBox="0 0 16 16" aria-hidden="true" className={s.toggleIcon}>
          <path d="M3 2v4M3 8v6M7 3h7M7 7h5M7 11h6" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" fill="none" />
        </svg>
        Who wrote this
      </button>
    </div>
  );
}

/** A run's sheet is titled by its task, or says it has none. */
function sheetTitle(b: Blame, r: Run) {
  const ch = b.changes[r.change];
  return ch ? clip(ch.title || ch.task, 120) : "A commit no task names";
}

/**
 * When the file's lines were accepted: its oldest and newest change's days, or, when they came the same UTC day, that
 * day and the hours between, written the same in every engine.
 */
function Accepted({ first, latest }: { first: string; latest: string }) {
  const at = (iso: string, text: string) => (
    <time dateTime={iso} title={new Date(iso).toUTCString()}>
      {text}
    </time>
  );
  if (first === latest) return <>, accepted {at(latest, dayText(latest))}</>;
  const [a, b] = [new Date(first), new Date(latest)];
  if (a.toISOString().slice(0, 10) === b.toISOString().slice(0, 10)) {
    const [from, to] = [clockText(first), clockText(latest)];
    return (
      <>
        , its lines accepted on {dayText(first)}{" "}
        {from === to ? (
          <>at {at(latest, from)} UTC</>
        ) : (
          <>
            between {at(first, from)} and {at(latest, to)} UTC
          </>
        )}
      </>
    );
  }
  const year = a.getUTCFullYear() !== b.getUTCFullYear();
  return (
    <>
      , its oldest lines accepted {at(first, dayText(first, year))}, its newest {at(latest, dayText(latest, year))}
    </>
  );
}
