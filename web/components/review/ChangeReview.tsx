"use client";

import { usePathname, useSearchParams } from "next/navigation";
import { lazy, Suspense, useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type MouseEvent as Click, type ReactNode } from "react";
import { useShortcuts } from "@/components/keys/registry";
import { openHelp } from "@/components/keys/settings";
import { plural } from "@/lib/format";
import type { ChangeSource, FileLines, RangeOption, ReviewChange, ReviewFile } from "@/lib/reviewTypes";
import { CAP, FileDiff } from "./FileDiff";
import { FileTree } from "./FileTree";
import s from "./Review.module.css";

/** The sheets a phone opens the files and the rail in, loaded as one is reached for: a desk never opens them. */
const loadSheet = () => import("../Sheet");
const Sheet = lazy(() => loadSheet().then((m) => ({ default: m.Sheet })));

const HEX = /^[0-9a-f]{7,64}$/;
const VIEW = "oas:review:view";
const VIEWED = "oas:review:viewed:";
/** Lines of the first files drawn at once, on the server too; the rest are drawn as they near the screen. */
const EAGER_LINES = 400;
/** Rows one step of a new layout redraws, so a switch of layout never holds the page for long on a slow phone; a file
 * not drawn yet counts as a few. */
const STEP_ROWS = 160;
const UNDRAWN = 8;

/** `tree` undefined leaves the tree to the screen: shown where there's room for it. */
type View = { split: boolean; wrap: boolean; tree?: boolean };
/** How a file's lines are laid out: side by side or not, wrapped or not, and whether its box scrolls sideways. */
type Layout = { split: boolean; wrap: boolean; scrolls: boolean };
type Read = { key: string; change?: ReviewChange; error?: string };
const NONE = new Set<string>();
const STILL = new Map<string, Layout>();
const layoutOf = (v: View, narrow: boolean): Layout => {
  const split = v.split && !narrow;
  return { split, wrap: v.wrap, scrolls: !split && !v.wrap && !narrow };
};
const same = (a: Layout, b: Layout) => a.split === b.split && a.wrap === b.wrap && a.scrolls === b.scrolls;

function load<T>(key: string): T | undefined {
  try {
    const v = localStorage.getItem(key);
    return v ? (JSON.parse(v) as T) : undefined;
  } catch {
    return undefined;
  }
}

function save(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v));
  } catch {}
}

/** A change in full from the site's own route, or what went wrong. */
async function readChange(src: ChangeSource): Promise<ReviewChange | string> {
  const q = new URLSearchParams({ swarm: src.swarm });
  if (src.task) q.set("task", src.task);
  else {
    q.set("repo", src.repo);
    q.set("to", src.to);
    if (src.from) q.set("from", src.from);
  }
  try {
    const j = await (await fetch(`/api/diff?${q}`)).json();
    return typeof j?.error === "string" ? j.error : (j as ReviewChange);
  } catch {
    return "the site couldn't be reached";
  }
}

/** Why a range can't be shown, as the reader needs to hear it. */
function why(error: string) {
  if (error === "not found")
    return "The index keeps no copy of one of these commits: it keeps the repository's reviewed code and the submission waiting for review, not the code of earlier attempts.";
  return `The index couldn't give this change: ${error}.`;
}

/** The address's range, read in the browser: the page itself is cached for every address and never reads it. */
function QueryReader({ onQuery }: { onQuery: (q: string) => void }) {
  const q = useSearchParams();
  const from = q.get("from") ?? "";
  const to = q.get("to") ?? "";
  useEffect(() => onQuery(to ? `${from}..${to}` : ""), [from, to, onQuery]);
  return null;
}

const NARROW = "(max-width: 719px)";
const media = (q: string) => [
  (cb: () => void) => {
    const m = window.matchMedia(q);
    m.addEventListener("change", cb);
    return () => m.removeEventListener("change", cb);
  },
  () => window.matchMedia(q).matches,
] as const;
const [onNarrow, narrowNow] = media(NARROW);
/** Where the tree shows until the reader picks; the stylesheet's own breakpoint for it. */
const [onRoomy, roomyNow] = media("(min-width: 1440px)");

const reduced = () => typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
const rangeKey = (from: string | undefined, to: string) => `${from ?? ""}..${to}`;

type Props = {
  initial: ReviewChange;
  source: ChangeSource;
  /** Other ranges of the history the reader may pick; `?from=&to=` names one. */
  ranges?: RangeOption[];
  defaultLabel: string;
  /** The code pages' address for the repository, which a file's link extends with the ref and its path. */
  browse?: string;
  /** The change's head is in the repository, so its files can be read there. */
  browsable?: boolean;
  /** What the reader's marks of files viewed are kept under, with the change's own key. */
  store: string;
  rail?: ReactNode;
  railLabel?: string;
  railTone?: "accepted" | "bad" | "waiting";
};

/**
 * A change read as a code host's pull request: a file tree, the diff file by file (unified or split, coloured, with
 * the words that changed marked and the unchanged lines between hunks a press away), and beside it the review.
 */
export function ChangeReview({ initial, source, ranges = [], defaultLabel, browse, browsable, store, rail, railLabel = "Review", railTone }: Props) {
  const uid = useId();
  const path = usePathname();
  const [base, setBase] = useState(initial);
  if (base.key !== initial.key) setBase(initial);
  const src = useMemo(() => source, [source.swarm, source.repo, source.from, source.to, source.task]);

  const root = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<View>({ split: false, wrap: false });
  const narrow = useSyncExternalStore(onNarrow, narrowNow, () => false);
  const roomy = useSyncExternalStore(onRoomy, roomyNow, () => false);
  const tree = view.tree ?? roomy;
  const target = useMemo(() => layoutOf(view, narrow), [view, narrow]);

  /**
   * A new layout reaches the files on screen at once and the others a few at a time after, nearest first: the files
   * still waiting keep the layout they're drawn in.
   */
  const [lag, setLag] = useState(STILL);
  const queue = useRef<{ id: string; rows: number }[]>([]);
  const relayout = (next: Layout) => {
    const el = root.current;
    if (!el) return;
    const vh = window.innerHeight;
    const drawn = [...el.querySelectorAll<HTMLElement>("[data-file]")]
      .map((sec) => {
        const r = sec.getBoundingClientRect();
        return { id: sec.id, rows: Math.max(UNDRAWN, sec.getElementsByTagName("tr").length), off: r.bottom < 0 ? -r.bottom : r.top > vh ? r.top - vh : 0 };
      })
      .filter((x) => !same(lag.get(x.id) ?? target, next))
      .sort((a, b) => a.off - b.off);
    let budget = STEP_ROWS;
    let now = 0;
    while (now < drawn.length && (drawn[now].off === 0 || drawn[now].rows <= budget)) budget -= drawn[now++].rows;
    queue.current = drawn.slice(now);
    setLag(queue.current.length ? new Map(queue.current.map((x) => [x.id, lag.get(x.id) ?? target])) : STILL);
  };
  useEffect(() => {
    if (!lag.size) return;
    const t = setTimeout(() => {
      const m = new Map(lag);
      let budget = STEP_ROWS;
      let taken = 0;
      while (queue.current.length && (!taken || queue.current[0].rows <= budget)) {
        const x = queue.current.shift()!;
        if (m.delete(x.id)) {
          budget -= x.rows;
          taken++;
        }
      }
      setLag(queue.current.length && m.size ? m : STILL);
    }, 0);
    return () => clearTimeout(t);
  }, [lag]);

  const choose = (next: View) => {
    relayout(layoutOf(next, narrow));
    setView(next);
  };
  useEffect(() => {
    const v = load<Partial<View>>(VIEW);
    if (v && typeof v === "object") choose({ split: v.split === true, wrap: v.wrap === true, tree: typeof v.tree === "boolean" ? v.tree : undefined });
  }, []);
  const setOne = (k: keyof View, on: boolean) => {
    const next = { ...view, [k]: on };
    save(VIEW, next);
    choose(next);
  };

  const [full, setFull] = useState<Read>();
  const asked = useRef("");
  const need = useCallback(() => {
    if (asked.current === base.key) return;
    asked.current = base.key;
    const key = base.key;
    setFull({ key });
    readChange(src).then((r) => setFull(typeof r === "string" ? { key, error: r } : { key, change: r }));
  }, [base.key, src]);

  const [query, setQuery] = useState("");
  const want = useMemo(() => {
    const [from, to] = query.split("..");
    if (!to || !HEX.test(to) || (from && !HEX.test(from))) return undefined;
    if (to === base.to && (from || "") === (base.from ?? "")) return undefined;
    return { from: from || undefined, to };
  }, [query, base.from, base.to]);
  const wantKey = want ? rangeKey(want.from, want.to) : "";
  const reads = useRef(new Map<string, ReviewChange>());
  const [cmp, setCmp] = useState<Read>();
  useEffect(() => {
    if (!want) return;
    const key = rangeKey(want.from, want.to);
    const had = reads.current.get(key);
    if (had) {
      setCmp({ key, change: had });
      return;
    }
    let live = true;
    setCmp({ key });
    readChange({ swarm: src.swarm, repo: src.repo, from: want.from, to: want.to }).then((r) => {
      if (typeof r !== "string") reads.current.set(key, r);
      if (live) setCmp(typeof r === "string" ? { key, error: r } : { key, change: r });
    });
    return () => {
      live = false;
    };
  }, [wantKey]);

  const cmpRead = want && cmp?.key === wantKey ? cmp : want ? { key: wantKey } : undefined;
  const shown: ReviewChange | undefined = want ? cmpRead?.change : full?.key === base.key && full.change ? full.change : base;

  const vkey = shown ? `${VIEWED}${store}:${shown.key}` : "";
  const [viewed, setViewed] = useState<{ key: string; paths: Set<string> }>({ key: "", paths: NONE });
  useEffect(() => {
    if (!vkey) return;
    const v = load<unknown>(vkey);
    setViewed({ key: vkey, paths: new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []) });
  }, [vkey]);
  const seen = viewed.key === vkey ? viewed.paths : NONE;
  const [folds, setFolds] = useState<{ key: string; m: Map<string, boolean> }>({ key: "", m: new Map() });
  const foldMap = folds.key === vkey ? folds.m : undefined;

  const bar = useRef<HTMLDivElement>(null);
  /** Where the screen's sticky headers end: the site's, the swarm's tabs and, on a wide screen, the review's bar. */
  const stick = useCallback(() => {
    const tabs = document.querySelector<HTMLElement>(".swarm-tabs-bar");
    const head = document.querySelector<HTMLElement>(".site-head");
    let y = tabs ? (parseFloat(getComputedStyle(tabs).top) || 0) + tabs.offsetHeight : (head?.offsetHeight ?? 0);
    if (bar.current && getComputedStyle(bar.current).position === "sticky") y += bar.current.offsetHeight;
    return y;
  }, []);

  const anchored = useRef(false);
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const measure = () => {
      const tabs = document.querySelector<HTMLElement>(".swarm-tabs-bar");
      const top = tabs ? (parseFloat(getComputedStyle(tabs).top) || 0) + tabs.offsetHeight : 60;
      el.style.setProperty("--rv-top", `${Math.round(top)}px`);
      el.style.setProperty("--rv-stick", `${Math.round(stick())}px`);
      const h = el.querySelector<HTMLElement>("[data-file] > header");
      if (h) el.style.setProperty("--rv-head", `${h.offsetHeight}px`);
    };
    measure();
    // The browser went to the address's file before the sticky headers were measured, so it lies under them.
    if (!anchored.current) {
      anchored.current = true;
      const id = window.location.hash.slice(1);
      const sec = id ? document.getElementById(id) : null;
      if (sec && el.contains(sec) && sec.matches("[data-file]")) sec.scrollIntoView({ block: "start" });
    }
    const ro = new ResizeObserver(measure);
    if (bar.current) ro.observe(bar.current);
    const tabs = document.querySelector(".swarm-tabs-bar");
    if (tabs) ro.observe(tabs);
    return () => ro.disconnect();
  }, [stick, shown]);

  /**
   * The end of the layout pushes the columns beside the files up under the sticky bars, so what Tab brings into view
   * there can land under them: the page scrolls back until it clears them. The columns scroll on their own, so a scroll
   * margin would move them too, on every press.
   */
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    let raf = 0;
    const on = (e: FocusEvent) => {
      const t = e.target;
      if (!(t instanceof HTMLElement) || !t.closest(`.${s.rail}, .${s.treeCol}`)) return;
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        const under = stick() + 12 - t.getBoundingClientRect().top;
        if (under > 0 && t.matches(":focus-visible")) window.scrollBy(0, -under);
      });
    };
    el.addEventListener("focusin", on);
    return () => {
      el.removeEventListener("focusin", on);
      cancelAnimationFrame(raf);
    };
  }, [stick]);

  const [current, setCurrent] = useState<string>();
  useEffect(() => {
    let raf = 0;
    const update = () => {
      raf = 0;
      const el = root.current;
      if (!el) return;
      const line = stick() + 8;
      let cur: string | undefined;
      for (const sec of el.querySelectorAll<HTMLElement>("[data-file]")) {
        if (sec.getBoundingClientRect().top <= line) cur = sec.id;
        else break;
      }
      setCurrent(cur ?? el.querySelector<HTMLElement>("[data-file]")?.id);
    };
    const on = () => {
      if (!raf) raf = requestAnimationFrame(update);
    };
    update();
    window.addEventListener("scroll", on, { passive: true });
    window.addEventListener("resize", on);
    return () => {
      window.removeEventListener("scroll", on);
      window.removeEventListener("resize", on);
      cancelAnimationFrame(raf);
    };
  }, [shown, stick]);

  /** Moves to the next or previous file, or hunk, past the line the sticky headers end at. */
  const go = useCallback(
    (kind: "file" | "hunk", dir: 1 | -1) => {
      const el = root.current;
      if (!el) return;
      const head = kind === "hunk" ? (el.querySelector<HTMLElement>("[data-file] > header")?.offsetHeight ?? 0) : 0;
      const line = stick() + head;
      const all = [...el.querySelectorAll<HTMLElement>(kind === "file" ? "[data-file]" : "[data-hunk], [data-stub]")];
      const t = dir > 0 ? all.find((x) => x.getBoundingClientRect().top > line + 2) : all.reverse().find((x) => x.getBoundingClientRect().top < line - 2);
      if (!t) return;
      t.scrollIntoView({ block: "start" });
      const sec = t.closest<HTMLElement>("[data-file]");
      if (kind === "file" || !sec?.contains(document.activeElement)) sec?.querySelector<HTMLElement>("h3")?.focus({ preventScroll: true });
    },
    [stick],
  );

  const onViewed = useCallback(
    (f: ReviewFile, on: boolean) => {
      setViewed((cur) => {
        const paths = new Set(cur.paths);
        if (on) paths.add(f.path);
        else paths.delete(f.path);
        save(cur.key, [...paths]);
        return { key: cur.key, paths };
      });
      setFolds((cur) => {
        const m = new Map(cur.key === vkey ? cur.m : undefined);
        m.delete(f.id);
        return { key: vkey, m };
      });
      if (on)
        requestAnimationFrame(() => {
          const el = document.getElementById(f.id);
          if (el && el.getBoundingClientRect().top < stick()) el.scrollIntoView({ block: "start" });
        });
    },
    [vkey, stick],
  );
  const onFold = useCallback(
    (f: ReviewFile, fold: boolean) => {
      setFolds((cur) => {
        const m = new Map(cur.key === vkey ? cur.m : undefined);
        m.set(f.id, fold);
        return { key: vkey, m };
      });
      if (fold)
        requestAnimationFrame(() => {
          const el = document.getElementById(f.id);
          if (el && el.getBoundingClientRect().top < stick()) el.scrollIntoView({ block: "start" });
        });
    },
    [vkey, stick],
  );

  const [treeSheet, setTreeSheet] = useState(false);
  const [railSheet, setRailSheet] = useState(false);
  // Below 1000px the dock comes up once the files reach the top half of the screen, so the change's head has the first
  // screen to itself.
  const [docked, setDocked] = useState(false);
  useEffect(() => {
    const files = document.getElementById(`${uid}-files`);
    if (!files) return;
    const io = new IntersectionObserver(([e]) => setDocked(e.isIntersecting), { rootMargin: "0px 0px -50% 0px" });
    io.observe(files);
    return () => io.disconnect();
  }, [uid]);

  const pick = useCallback((f: ReviewFile) => {
    setTreeSheet(false);
    requestAnimationFrame(() => {
      const el = document.getElementById(f.id);
      if (!el) return;
      el.scrollIntoView({ block: "start", behavior: reduced() ? "auto" : "smooth" });
      el.querySelector<HTMLElement>("h3")?.focus({ preventScroll: true });
      window.history.replaceState(null, "", `${window.location.pathname}${window.location.search}#${f.id}`);
    });
  }, []);

  const skip = (e: Click) => {
    e.preventDefault();
    const h = root.current?.querySelector<HTMLElement>("[data-file] h3");
    if (!h) return;
    h.closest("[data-file]")?.scrollIntoView({ block: "start" });
    h.focus({ preventScroll: true });
  };

  const goRange = useCallback(
    (from: string | undefined, to: string | undefined) => {
      const q = new URLSearchParams();
      if (to) {
        if (from) q.set("from", from);
        q.set("to", to);
      }
      const qs = q.toString();
      window.history.pushState(null, "", qs ? `${path}?${qs}` : path);
      setRailSheet(false);
      const el = root.current;
      const line = stick() - (bar.current && getComputedStyle(bar.current).position === "sticky" ? bar.current.offsetHeight : 0);
      if (el && el.getBoundingClientRect().top < line) window.scrollTo({ top: Math.max(0, window.scrollY + el.getBoundingClientRect().top - line - 8) });
    },
    [path, stick],
  );

  useEffect(() => {
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element | null)?.closest?.<HTMLAnchorElement>("a[data-range]");
      if (!a) return;
      const u = new URL(a.href);
      if (u.pathname !== window.location.pathname) return;
      e.preventDefault();
      goRange(u.searchParams.get("from") ?? undefined, u.searchParams.get("to") ?? undefined);
    };
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, [goRange]);

  const files = shown?.files ?? [];
  // The review's keys answer while it, or nothing, has focus.
  const ours = () => {
    const at = document.activeElement;
    return !at || at === document.body || !!root.current?.contains(at);
  };
  const viewNow = () => {
    const f = files.find((x) => x.id === current);
    if (f) onViewed(f, !seen.has(f.path));
  };
  useShortcuts([
    { keys: ["j"], does: "Next file", run: () => ours() && go("file", 1), repeats: true },
    { keys: ["k"], does: "Previous file", run: () => ours() && go("file", -1), repeats: true },
    { keys: ["n"], does: "Next hunk", run: () => ours() && go("hunk", 1), repeats: true },
    { keys: ["p"], does: "Previous hunk", run: () => ours() && go("hunk", -1), repeats: true },
    { keys: ["v"], does: "Mark the file viewed, or not", run: () => ours() && viewNow() },
  ]);

  const readLines = useCallback(
    async (f: ReviewFile, side: "old" | "new"): Promise<FileLines | string> => {
      const ref = side === "old" ? shown?.from : shown?.to;
      if (!ref) return "the change has no base to read it from";
      const q = new URLSearchParams({ swarm: src.swarm, repo: src.repo, ref, path: side === "old" ? (f.from ?? f.path) : f.path });
      try {
        const j = await (await fetch(`/api/blob?${q}`)).json();
        return typeof j?.error === "string" ? `the index couldn't give the file (${j.error})` : (j as FileLines);
      } catch {
        return "the site couldn't be reached";
      }
    },
    [shown?.from, shown?.to, src.swarm, src.repo],
  );

  const eager = useMemo(() => {
    const out = new Set<string>();
    let n = 0;
    for (const f of files) {
      if (n >= EAGER_LINES && out.size) break;
      out.add(f.id);
      n += f.hunks ? Math.min(f.size, CAP) : 2;
    }
    return out;
  }, [files]);

  const options = [{ label: defaultLabel, value: "", from: undefined as string | undefined, to: undefined as string | undefined, note: undefined as string | undefined }, ...ranges.map((r) => ({ ...r, value: rangeKey(r.from, r.to) }))];
  const option = options.find((o) => o.value === wantKey);
  const n = files.length;
  const seenCount = files.filter((f) => seen.has(f.path)).length;
  const now = files.find((f) => f.id === current) ?? files[0];
  const fileUrl = (f: ReviewFile) =>
    browse && browsable && !want && shown ? `${browse}/${encodeURIComponent(shown.to)}/${f.path.split("/").map(encodeURIComponent).join("/")}` : undefined;
  const missing = files.filter((f) => f.missing).length;
  const tone = railTone === "accepted" ? s.toneOk : railTone === "bad" ? s.toneBad : railTone === "waiting" ? s.toneWait : "";

  const body = !shown ? (
    <div className={s.loading} role="status">
      {cmpRead?.error ? why(cmpRead.error) : "Reading the change from the index…"}
    </div>
  ) : files.length === 0 ? (
    <p className={s.loading}>No file changed.</p>
  ) : (
    <>
      {files.map((f) => {
        const l = lag.get(f.id) ?? target;
        return (
          <FileDiff
            key={`${shown.key}:${f.id}`}
            f={f}
            palette={shown.palette}
            split={l.split}
            wrap={l.wrap}
            scrolls={l.scrolls}
            viewed={seen.has(f.path)}
            folded={foldMap?.get(f.id)}
            eager={eager.has(f.id)}
            waiting={!!f.later && full?.key === base.key && !full.change && !full.error}
            failed={f.later && full?.key === base.key ? full.error : undefined}
            expandable={!!shown.from}
            browse={fileUrl(f)}
            onViewed={onViewed}
            onFold={onFold}
            onNeed={need}
            readLines={readLines}
          />
        );
      })}
      {(shown.truncated || missing > 0) && (
        <p className={s.endNote}>
          {missing > 0
            ? `${plural(missing, "file")} of this change ${missing === 1 ? "isn't" : "aren't"} in the patch the index sent: it reads at most 400 KB of a change, so their lines aren't shown.`
            : "The index reads at most 400 KB of a change: the patch ends before the change does."}
        </p>
      )}
    </>
  );

  return (
    <div
      ref={root}
      className={`${s.root}${files.length > 0 ? (view.tree ? ` ${s.withTree}` : view.tree === undefined ? ` ${s.treeAuto}` : "") : ""}${rail ? ` ${s.withRail}` : ""}`}
      data-comparing={want ? "" : undefined}
    >
      <Suspense fallback={null}>
        <QueryReader onQuery={setQuery} />
      </Suspense>
      <div ref={bar} className={s.bar}>
        <div className={s.barLeft}>
          <button type="button" className={`${s.tool} ${s.treeTool}`} aria-pressed={tree} onClick={() => setOne("tree", !tree)}>
            <span aria-hidden="true">☰</span> Files
          </button>
          <button type="button" className={`${s.tool} ${s.treeSheetTool}`} onClick={() => setTreeSheet(true)}>
            Files <b>{n}</b>
          </button>
          {options.length > 1 && (
            <label className={s.range}>
              <span className="sr-only">Show</span>
              <select
                value={option ? option.value : "other"}
                onChange={(e) => {
                  const o = options.find((x) => x.value === e.target.value);
                  if (o) goRange(o.from, o.to);
                }}
              >
                {options.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
                {!option && <option value="other">Two other commits</option>}
              </select>
            </label>
          )}
          {shown && (
            <span className={s.sum}>
              {plural(n, "file")} <span className="add">+{shown.added.toLocaleString("en-US")}</span> <span className="del">−{shown.removed.toLocaleString("en-US")}</span>
            </span>
          )}
        </div>
        <div className={s.barRight}>
          {n > 0 && (
            <span className={s.progress}>
              <span className={s.meter} aria-hidden="true">
                <i style={{ width: `${Math.round((seenCount / n) * 100)}%` }} />
              </span>
              {seenCount}/{n} viewed
            </span>
          )}
          <div className={s.seg} role="group" aria-label="How lines are laid out">
            <button type="button" aria-pressed={!view.split} onClick={() => setOne("split", false)}>
              Unified
            </button>
            <button type="button" aria-pressed={view.split} onClick={() => setOne("split", true)}>
              Split
            </button>
          </div>
          {!view.split && (
            <label className={s.check}>
              <input type="checkbox" checked={view.wrap} onChange={(e) => setOne("wrap", e.target.checked)} /> Wrap
            </label>
          )}
          <button type="button" className={`${s.tool} ${s.keysTool}`} aria-haspopup="dialog" onClick={openHelp}>
            Keys
          </button>
        </div>
      </div>

      {want && (
        <div className={s.banner} role="status">
          <span>
            <b>{option?.label ?? "Two commits compared"}</b>{" "}
            <span className={`mono ${s.faint}`}>
              {want.from ? want.from.slice(0, 7) : "nothing"}…{want.to.slice(0, 7)}
            </span>
          </span>
          {option?.note && <span className={s.faint}>{option.note}</span>}
          <a href={path} data-range="" className={s.back}>
            ← {defaultLabel}
          </a>
        </div>
      )}

      <div className={s.layout}>
        {files.length > 0 && (
          <nav className={s.treeCol} aria-label="Changed files">
            <a href={`#${uid}-files`} className={s.skip} onClick={skip}>
              Skip to the diff
            </a>
            <FileTree files={files} current={current} viewed={seen} onPick={pick} />
          </nav>
        )}
        <div id={`${uid}-files`} className={s.files}>
          <h2 className="sr-only">Files</h2>
          {body}
        </div>
        {rail && !railSheet && (
          <aside className={s.rail} aria-label={railLabel}>
            {rail}
          </aside>
        )}
      </div>

      <div className={`${s.dock}${docked ? "" : ` ${s.dockAway}`}`}>
        <button type="button" className={s.dockBtn} onPointerDown={() => void loadSheet()} onClick={() => setTreeSheet(true)} disabled={!n}>
          Files <b>{n}</b>
        </button>
        <div className={s.dockNav}>
          <button type="button" className={s.dockArrow} onClick={() => go("file", -1)} aria-label="The file before">
            ‹
          </button>
          <span className={s.dockNow}>{now ? now.path.slice(now.path.lastIndexOf("/") + 1) : ""}</span>
          <button type="button" className={s.dockArrow} onClick={() => go("file", 1)} aria-label="The next file">
            ›
          </button>
        </div>
        {rail && (
          <button type="button" className={s.dockBtn} onPointerDown={() => void loadSheet()} onClick={() => setRailSheet(true)}>
            <span className={`${s.dot} ${tone}`} aria-hidden="true" />
            {railLabel}
          </button>
        )}
      </div>

      <Suspense>
        {treeSheet && (
          <Sheet eyebrow={plural(n, "file")} title="Changed files" onClose={() => setTreeSheet(false)}>
            <FileTree files={files} current={current} viewed={seen} onPick={pick} />
          </Sheet>
        )}
        {railSheet && rail && (
          <Sheet title={railLabel} onClose={() => setRailSheet(false)} wide>
            <div className={s.railSheet}>{rail}</div>
          </Sheet>
        )}
      </Suspense>
    </div>
  );
}
