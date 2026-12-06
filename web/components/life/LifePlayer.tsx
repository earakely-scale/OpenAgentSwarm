"use client";

import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { useShortcuts } from "@/components/keys/registry";
import { tokenStyle } from "@/lib/codeColour";
import { clip, harness, initials, plural } from "@/lib/format";
import { inlineDiff, type Ranges } from "@/lib/inline";
import {
  carry,
  ELDER,
  fromBlame,
  lineDiff,
  ownRegions,
  rowsOf,
  sharesOf,
  UNKNOWN,
  writerOf,
  type Elder,
  type LifeProps,
  type LifeStep,
  type LineDiff,
  type Row,
} from "@/lib/life";
import { lifeAnchor, lifeHash } from "@/lib/lifeLink";
import { askProv } from "@/lib/provenanceAsk";
import { summarize } from "@/lib/provenanceRuns";
import { agentHref, commitHref, taskHref, type Blame, type BriefBlame } from "@/lib/provenanceTypes";
import type { FileLines } from "@/lib/reviewTypes";
import { agentShades } from "@/lib/shades";
import s from "./Life.module.css";

/** A file's text at a step, none and `gone` where the step deleted it. */
type Lines = FileLines & { gone?: boolean };
type Text = Lines | { error: string };
type Props = LifeProps & { id: string; start: number; autoplay: boolean; focus: boolean; onClose: () => void };
/** Who wrote each line of a step: all that can be known (`full`), and read from the index's blame at it (`blamed`). */
type Origins = { o: Int32Array; full: boolean; blamed: boolean };

/** How long a step stays on screen while the life plays, at 1×. */
const DWELL = 2600;
const SPEEDS = [1, 2, 4];
/** How long, in ms, the player waits on a step before it reads it, so a scrubber passing over steps reads none of them. */
const REST = 140;
/** Below the site's header and the swarm's tabs, which stay at the top as the page scrolls. */
const BELOW_TABS = 132;
/** The rows of a step drawn coming in one after another; the rest come in with the last of them. */
const STAGGER = 36;

const isText = (t: Text | undefined): t is Lines => !!t && !("error" in t);

/** A file's text at each commit this page read, and the reads under way: a step read once is read once. */
const texts = new Map<string, Promise<Text>>();
let running = 0;
const waiting: (() => void)[] = [];

/** At most two of the page's reads of a file at a commit at once, the rest waiting their turn. */
async function inTurn<T>(read: () => Promise<T>): Promise<T> {
  if (running >= 2) await new Promise<void>((go) => waiting.push(go));
  running++;
  try {
    return await read();
  } finally {
    running--;
    waiting.shift()?.();
  }
}

/**
 * The file at a commit, from the site's own reader: asked again after the wait it gives while busy, three times at most.
 * The index has no file at a commit its history lists only where that commit deleted it, which `git log -- path` lists
 * among the changes of a file written again since.
 */
function readText(swarm: string, repo: string, path: string, ref: string): Promise<Text> {
  const q = new URLSearchParams({ swarm, repo, ref, path });
  const url = `/api/blob?${q}`;
  const had = texts.get(url);
  if (had) return had;
  const p = inTurn(async (): Promise<Text> => {
    for (let tries = 0; ; tries++) {
      const res = await fetch(url);
      if (res.status === 429 && tries < 3) {
        const wait = Math.min(10, Number(res.headers.get("retry-after")) || 2);
        await new Promise((r) => setTimeout(r, wait * 1000));
        continue;
      }
      if (!res.ok) return { error: res.status === 429 ? "too many reads just now" : `the site answered ${res.status}` };
      const j = (await res.json()) as FileLines | { error?: unknown };
      if ("error" in j && j.error === "not found") return { lines: [], palette: [], gone: true };
      return "error" in j && typeof j.error === "string" ? { error: j.error } : (j as FileLines);
    }
  }).catch((): Text => ({ error: "the site couldn't be reached" }));
  texts.set(url, p);
  // A read that failed may be tried again.
  p.then((t) => {
    if (!isText(t)) texts.delete(url);
  });
  return p;
}

/**
 * Who wrote each line at a commit, by the index's blame: none when it can't say, "old" for an index from before it.
 * Asked as Who wrote this asks it, so the answer either kept is the other's too, or `brief`, without the commits'
 * messages, which the player doesn't show and which are most of the answer for a file of many writers.
 */
async function readBlame<T extends BriefBlame>(host: string, handle: string, repo: string, path: string, ref: string, brief: boolean): Promise<T | null | "old"> {
  const q = new URLSearchParams({ op: "blame", in: `${host}/${handle}`, repo, path, ref });
  if (brief) q.set("brief", "1");
  try {
    const a = await askProv<T>(q);
    if (a.state === "old") return "old";
    if (a.state !== "ok" || a.data.ref !== ref || a.data.path !== path || !Array.isArray(a.data.ranges) || a.data.skipped) return null;
    return a.data;
  } catch {
    return null;
  }
}

const REDUCE = "(prefers-reduced-motion: reduce)";

/** Whether the reader asks for less motion: read as the player first draws, which only the browser does, and as it changes. */
function useReducedMotion() {
  const [on, setOn] = useState(() => matchMedia(REDUCE).matches);
  useEffect(() => {
    const mq = matchMedia(REDUCE);
    const read = () => setOn(mq.matches);
    mq.addEventListener("change", read);
    return () => mq.removeEventListener("change", read);
  }, []);
  return on;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
/** A moment in UTC as every engine writes it alike: "2 Dec", and with `full` "2 Dec 2026, 02:21 UTC". */
const day = (iso?: string, full = false) => {
  const t = iso ? new Date(iso) : undefined;
  if (!t || Number.isNaN(t.getTime())) return "";
  const d = `${t.getUTCDate()} ${MONTHS[t.getUTCMonth()]}`;
  return full ? `${d} ${t.getUTCFullYear()}, ${String(t.getUTCHours()).padStart(2, "0")}:${String(t.getUTCMinutes()).padStart(2, "0")} UTC` : d;
};
const when = (iso?: string) => day(iso, true);

/** How long from one moment to a later one, in a few words. */
function span(from?: string, to?: string) {
  const ms = Date.parse(to ?? "") - Date.parse(from ?? "");
  if (!(ms >= 0)) return "";
  const m = Math.round(ms / 60_000);
  if (m < 60) return plural(m, "minute");
  const h = Math.round(m / 60);
  if (h < 48) return plural(h, "hour");
  return plural(Math.round(h / 24), "day");
}

/**
 * A line's text in its language's colours, the words it changed against its pair marked, its indent a span of its own
 * that a dropped line's strike leaves out.
 */
function paint(text: string, tok: number[] | 0 | undefined, palette: string[], marks: [number, number][] | undefined, mark: string, lead: string): ReactNode {
  if (!text) return " ";
  const indent = /^\s*/.exec(text)![0].length;
  const runs = tok ? tok.slice() : [];
  const covered = runs.reduce((n, v, i) => (i % 2 ? n : n + v), 0);
  if (covered < text.length) runs.push(text.length - covered, -1);
  const out: ReactNode[] = [];
  let pos = 0;
  let h = 0;
  for (let i = 0; i < runs.length && pos < text.length; i += 2) {
    const end = Math.min(text.length, pos + runs[i]);
    const c = runs[i + 1];
    const style = c >= 0 ? tokenStyle(palette[c]) : undefined;
    while (pos < end) {
      while (marks && h < marks.length && marks[h][1] <= pos) h++;
      const on = !!marks && h < marks.length && marks[h][0] <= pos;
      const cut = !marks || h >= marks.length ? end : on ? Math.min(end, marks[h][1]) : Math.min(end, marks[h][0]);
      const stop = pos < indent ? Math.min(cut, indent) : cut;
      out.push(
        <span key={pos} style={style} className={pos < indent ? lead : on ? mark : undefined}>
          {text.slice(pos, stop)}
        </span>,
      );
      pos = stop;
    }
  }
  return out;
}

/** An agent as a mark in its colour and its name, linked to its page. */
function Agent({ id, colour, where }: { id?: string; colour?: string; where: { host: string; handle: string } }) {
  if (!id) return <span className={s.nobody}>an unknown worker</span>;
  return (
    <IntentLink href={agentHref(where, id)} className={s.agent}>
      <span className={s.mark} style={{ background: colour ?? harness().color }} aria-hidden="true">
        {initials(id)}
      </span>
      <bdi className={s.agentName}>{clip(id, 28)}</bdi>
    </IntentLink>
  );
}

/**
 * The player: a file's every change oldest first, drawn as its growth (a column of its lines per step, in the colours
 * of who wrote them, the scrubber over it), the step's change with its task, worker, reviewer and time, and its code as
 * the step left it, what the step added, rewrote and dropped coming in as the life plays. It reads a step's text, the
 * one before it and the one after as it comes to rest on it, and the index's blame at it, so who wrote each line is the
 * same however the reader got there; while it plays, the next step's blame too. Its agents' colours are Who wrote this's
 * for the commit the page shows, read as that reads them.
 */
export function LifePlayer({ host, handle, swarm, repo, path, steps, cut, lines: headLines, commit: ref, at: pinned, id, start, autoplay, focus, onClose }: Props) {
  const n = steps.length;
  const where = useMemo(() => ({ host, handle }), [host, handle]);
  const name = path.split("/").pop() ?? path;
  const reduced = useReducedMotion();
  // Its keys answer in its own handler, while focus is in it; the help lists them. j and k go as in the site's lists, j
  // to the next.
  const IN = "In the file's life";
  useShortcuts([
    ...(n > 1
      ? [
          { keys: ["ArrowLeft", "k"], does: "The change before", where: IN },
          { keys: ["ArrowRight", "j"], does: "The change after", where: IN },
          { keys: ["Home", "End"], does: "The first or the latest change", where: IN },
          { keys: [" "], does: "Play or pause", where: IN },
        ]
      : []),
    { keys: ["Escape"], does: "Close it and show the file", where: IN },
  ]);
  const [at, setAt] = useState(start);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [got, setGot] = useState<ReadonlyMap<number, Text>>(new Map());
  // The page's own blame, which Who wrote this draws: the step it shows (a head page's latest) has the same.
  const shown = useMemo(() => {
    const own = steps.findIndex((x) => x.sha === ref);
    return own >= 0 ? own : pinned === undefined ? n - 1 : -1;
  }, [steps, ref, pinned, n]);
  const [refBlame, setRefBlame] = useState<Blame | null | "old">();
  const [blames, setBlames] = useState<ReadonlyMap<number, BriefBlame | null>>(new Map());
  const [noBlame, setNoBlame] = useState(false);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [moved, setMoved] = useState(autoplay);
  const [said, setSaid] = useState("");
  const [hover, setHover] = useState<number>();
  /** The step whose link was copied a moment ago. */
  const [copied, setCopied] = useState<number>();
  const root = useRef<HTMLDivElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const asked = useRef({ texts: new Set<number>(), blames: new Set<number>() });
  const diffs = useRef(new Map<number, LineDiff>());

  // Who wrote this has most likely read it already, and the player takes the answer it kept.
  useEffect(() => {
    readBlame<Blame>(host, handle, repo, path, ref, false).then((b) => {
      setRefBlame(b);
      if (b === "old") return setNoBlame(true);
      if (!b || shown < 0 || asked.current.blames.has(shown)) return;
      asked.current.blames.add(shown);
      setBlames((m) => new Map(m).set(shown, b));
    });
  }, [host, handle, repo, path, ref, shown]);

  // Open, the player takes the file's card but for its head, which it brings up under the tabs when it starts low on
  // the screen; the file's code, its summary and its notes wait, and come back as it closes, the address's step gone.
  useEffect(() => {
    const el = root.current;
    const section = el?.closest("section");
    if (!el || !section) return;
    const kept = [...section.children].filter((c): c is HTMLElement => c instanceof HTMLElement && !c.contains(el) && !c.classList.contains("file-head") && c.style.display !== "none");
    for (const c of kept) c.style.display = "none";
    const top = section.getBoundingClientRect().top;
    if (top < BELOW_TABS - 8 || top > innerHeight * 0.3) scrollTo({ top: scrollY + top - BELOW_TABS, behavior: matchMedia(REDUCE).matches ? "auto" : "smooth" });
    return () => {
      for (const c of kept) c.style.display = "";
      try {
        if (lifeHash(location.hash)) history.replaceState(history.state, "", location.pathname + location.search);
      } catch {}
    };
  }, []);

  useEffect(() => {
    if (autoplay && n > 1 && !matchMedia(REDUCE).matches) setPlaying(true);
    if (focus) root.current?.querySelector<HTMLElement>("[data-first]")?.focus({ preventScroll: true });
  }, [autoplay, focus, n]);

  const want = useCallback(
    (i: number) => {
      if (i < 0 || i >= n || asked.current.texts.has(i)) return;
      asked.current.texts.add(i);
      readText(swarm, repo, path, steps[i].sha).then((t) => {
        if (!isText(t)) asked.current.texts.delete(i);
        setGot((m) => new Map(m).set(i, t));
      });
    },
    [n, swarm, repo, path, steps],
  );

  /** The index's blame at step i, once, in turn with the texts. */
  const wantBlame = useCallback(
    (i: number) => {
      if (noBlame || i < 0 || i >= n || asked.current.blames.has(i)) return;
      asked.current.blames.add(i);
      inTurn(() => readBlame<BriefBlame>(host, handle, repo, path, steps[i].sha, steps[i].sha !== ref)).then((b) => {
        if (b === "old") return setNoBlame(true);
        setBlames((m) => new Map(m).set(i, b));
      });
    },
    [noBlame, n, host, handle, repo, path, steps, ref],
  );

  // The step shown, the one before it and the one after, and its blame; while it plays, the next one's blame too. A
  // scrubber dragged across the steps reads where it comes to rest, not every step it passes.
  useEffect(() => {
    const t = setTimeout(() => {
      want(at);
      want(at - 1);
      want(at + 1);
      wantBlame(at);
      if (playing) wantBlame(at + 1);
    }, REST);
    return () => clearTimeout(t);
  }, [at, playing, want, wantBlame]);

  const lines = useCallback((i: number) => {
    const t = got.get(i);
    return isText(t) ? t : undefined;
  }, [got]);

  const diffAt = useCallback(
    (i: number): LineDiff | undefined => {
      const had = diffs.current.get(i);
      if (had) return had;
      const a = lines(i - 1);
      const b = lines(i);
      if (!a || !b) return undefined;
      const d = lineDiff(a.lines, b.lines);
      diffs.current.set(i, d);
      return d;
    },
    [lines],
  );

  // Who wrote each line of every step read: by blame where the player has it, else carried from the step before.
  const model = useMemo(() => {
    const elders: Elder[] = [];
    const index = new Map<string, number>();
    const bySha = new Map(steps.map((x, i) => [x.sha, i]));
    const origins = new Map<number, Origins | null>();
    const get = (i: number): Origins | undefined => {
      if (origins.has(i)) return origins.get(i) ?? undefined;
      const t = lines(i);
      let r: Origins | undefined;
      const b = blames.get(i);
      if (t && b && (b.lines === t.lines.length || t.truncated)) r = { o: fromBlame(b, t.lines.length, bySha, elders, index), full: true, blamed: true };
      else if (t && i === 0) r = { o: new Int32Array(t.lines.length).fill(cut ? UNKNOWN : 0), full: !cut, blamed: false };
      else if (t) {
        const d = diffAt(i);
        const before = lines(i - 1);
        const prev = d ? get(i - 1) : undefined;
        if (d && before) r = { o: carry(prev?.o ?? new Int32Array(before.lines.length).fill(UNKNOWN), d.regions, t.lines.length, i), full: !!prev?.full, blamed: false };
      }
      origins.set(i, r ?? null);
      return r;
    };
    for (let i = 0; i < n; i++) get(i);
    return { elders, origins: (i: number) => origins.get(i) ?? undefined };
  }, [steps, n, blames, lines, diffAt, cut]);

  // What blame says of a commit the history doesn't credit (one inside a change): its change's task, worker and reviewer.
  const credits = useMemo(() => {
    const by = new Map<string, BriefBlame["changes"][number]>();
    for (const b of blames.values()) for (const c of b?.commits ?? []) if (c.change !== undefined && b?.changes[c.change]) by.set(c.sha, b.changes[c.change]);
    return steps.map((x): LifeStep => {
      const ch = by.get(x.sha);
      if (!ch) return x;
      return {
        ...x,
        task: x.task ?? ch.task,
        title: x.title ?? ch.title,
        author: x.author ?? ch.author,
        harness: x.harness ?? ch.harness,
        reviewer: x.reviewer ?? ch.reviewer,
        reviewerHarness: x.reviewerHarness ?? ch.reviewer_harness,
        accepted: x.accepted ?? ch.accepted,
      };
    });
  }, [steps, blames]);

  // Who wrote this's agents in its order (most lines at the page's commit first), then the rest as they first wrote it.
  const colours = useMemo(() => {
    const seen = new Set<string>();
    const agents = [
      ...(refBlame && refBlame !== "old" ? summarize(refBlame).shares : []),
      ...credits.map((c) => ({ agent: c.author ?? "", harness: c.harness })),
      ...model.elders.map((e) => ({ agent: e.author ?? "", harness: e.harness })),
    ].filter((a) => a.agent && !seen.has(a.agent) && !!seen.add(a.agent));
    const shades = agentShades(agents);
    return new Map(agents.map((a, i) => [a.agent, shades[i]]));
  }, [refBlame, credits, model.elders]);
  const colourOf = useCallback((o: number) => {
    const w = writerOf(o, credits, model.elders);
    return w.agent ? colours.get(w.agent) : undefined;
  }, [credits, model.elders, colours]);

  // The growth: each step's lines, by who wrote them where the player knows.
  const growth = useMemo(
    () =>
      steps.map((_, i) => {
        const t = lines(i);
        const o = model.origins(i);
        return { lines: t?.lines.length, shares: o ? sharesOf(o.o, credits, model.elders) : undefined };
      }),
    [steps, lines, model, credits],
  );
  const tallest = Math.max(1, headLines, ...growth.map((g) => g.lines ?? 0));
  const order = useMemo(() => [...colours.keys()], [colours]);

  // The step's view: its rows, what it changed, and whether it can be drawn yet.
  const view = useMemo(() => {
    const t = lines(at);
    const before = at > 0 ? lines(at - 1) : undefined;
    if (!t || (at > 0 && !before)) {
      const failed = (i: number) => {
        const x = got.get(i);
        return x && !isText(x) ? x.error : undefined;
      };
      const own = failed(at);
      const prior = at > 0 ? failed(at - 1) : undefined;
      return { ready: false as const, fail: own ? { error: own, before: false } : prior ? { error: prior, before: true } : undefined };
    }
    const o = model.origins(at);
    const d = at === 0 ? undefined : diffAt(at);
    const regions = at === 0 ? ownRegions(o?.o ?? new Int32Array(t.lines.length), 0) : (d?.regions ?? []);
    const rows = rowsOf(regions, t.lines.length, open, at === 0);
    const added = regions.reduce((k, r) => k + r.b1 - r.b0, 0);
    const removed = at === 0 ? 0 : regions.reduce((k, r) => k + r.a1 - r.a0, 0);
    const elders = at === 0 && o ? new Set([...o.o].filter((x) => x <= ELDER)) : new Set<number>();
    const from = [...elders].map((x) => model.elders[ELDER - x]?.path).find(Boolean);
    return { ready: true as const, t, before, o, prev: at > 0 ? model.origins(at - 1) : undefined, rows, added, removed, exact: d?.exact ?? true, older: at === 0 ? t.lines.length - added : 0, from };
  }, [at, got, lines, model, diffAt, open]);

  // The lines a step dropped are drawn in their writers' colours, which the blame at the step before says.
  useEffect(() => {
    if (!view.ready || !view.removed || view.prev?.blamed) return;
    const t = setTimeout(() => wantBlame(at - 1), REST);
    return () => clearTimeout(t);
  }, [view, at, wantBlame]);

  // Where neither the steps read nor the index's blame says who wrote the lines a step kept, the steps before it are
  // read one at a time, from the nearest back, and its colours fill in.
  useEffect(() => {
    const o = model.origins(at);
    if (!view.ready || !o || o.full || !(noBlame || blames.get(at) === null)) return;
    let j = at - 2;
    while (j >= 0 && asked.current.texts.has(j)) j--;
    if (j < 0) return;
    const t = setTimeout(() => want(j), 450);
    return () => clearTimeout(t);
  }, [at, view.ready, model, noBlame, blames, want, got]);

  const go = useCallback(
    (i: number, how: "user" | "play" = "user") => {
      const next = Math.max(0, Math.min(n - 1, i));
      if (how === "user") setPlaying(false);
      setMoved(how === "play" || !reduced);
      setOpen(new Set());
      setAt(next);
    },
    [n, reduced],
  );

  // The address names the step, so a link to it opens here: once the step stays, as Safari refuses an address changed
  // a hundred times in a few seconds.
  useEffect(() => {
    const t = setTimeout(() => {
      try {
        history.replaceState(history.state, "", location.pathname + location.search + lifeAnchor(steps[at].sha));
      } catch {}
    }, REST * 2);
    return () => clearTimeout(t);
  }, [at, steps]);

  // While it plays, a step that is drawn stays a while, then the next comes; at the last, it stops.
  useEffect(() => {
    if (!playing || !view.ready) return;
    if (at >= n - 1) {
      setPlaying(false);
      return;
    }
    const t = setTimeout(() => go(at + 1, "play"), DWELL / speed);
    return () => clearTimeout(t);
  }, [playing, view.ready, at, n, speed, go]);

  // The first change of a step brought into the code's view once it's known: at the first step of a cut history, only
  // once the step's blame says which of the lines it wrote.
  const firstChange = useMemo(() => {
    const r = view.ready ? view.rows.find((x) => x.k === "add" || x.k === "del") : undefined;
    return r ? `${r.k}${r.k === "del" ? r.o : r.n}` : "";
  }, [view]);
  useEffect(() => {
    const box = pane.current;
    const first = box?.querySelector<HTMLElement>("[data-ch]");
    if (!box || !first) return;
    const top = first.offsetTop - box.offsetTop;
    if (top < box.scrollTop || top > box.scrollTop + box.clientHeight - 40) box.scrollTo({ top: Math.max(0, top - box.clientHeight * 0.25), behavior: reduced ? "auto" : "smooth" });
  }, [at, firstChange, reduced]);

  const credit = credits[at];
  // What a screen reader hears of a step it moved to by hand; nothing while the life plays on its own.
  useEffect(() => {
    if (playing || !view.ready) return;
    const what = clip(credit.title || credit.subject, 120);
    const did = view.t.gone
      ? `It deleted ${name}${view.removed ? `, ${plural(view.removed, "line")}` : ""}.`
      : `${plural(view.added, "line")} added${at > 0 ? `, ${plural(view.removed, "line")} removed` : ""}.`;
    setSaid(`Step ${at + 1} of ${n}: ${what}${credit.author ? `, by ${credit.author}` : ""}. ${did}`);
  }, [at, playing, view.ready, credit, n, view, name]);

  const toggle = () => {
    if (playing) return setPlaying(false);
    if (at >= n - 1) go(0, "play");
    setPlaying(true);
  };

  const onKey = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const t = e.target as HTMLElement;
    const range = t instanceof HTMLInputElement && t.type === "range";
    const control = !range && !!t.closest("button, a");
    const key = e.key;
    let done = true;
    if (key === "Escape") onClose();
    else if ((key === "ArrowLeft" && !range) || key === "k") go(at - 1);
    else if ((key === "ArrowRight" && !range) || key === "j") go(at + 1);
    else if ((key === "Home" || key === "End") && !range) go(key === "Home" ? 0 : n - 1);
    else if (key === " " && !control) {
      if (n > 1) toggle();
    } else done = false;
    if (done) e.preventDefault();
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(location.origin + location.pathname + location.search + lifeAnchor(steps[at].sha));
      setCopied(at);
      setTimeout(() => setCopied(undefined), 1600);
    } catch {
      setCopied(undefined);
    }
  };

  const agents = new Set(credits.map((c) => c.author).filter(Boolean)).size;
  const life = span(steps[0].accepted ?? steps[0].time, steps[n - 1].accepted ?? steps[n - 1].time);
  const label = (i: number) => {
    const c = credits[i];
    return `Step ${i + 1} of ${n}: ${clip(c.title || c.subject, 80)}${c.author ? `, by ${clip(c.author, 40)}` : ""}${day(c.accepted ?? c.time) ? `, ${day(c.accepted ?? c.time)}` : ""}`;
  };
  const col = (i: number) => `calc(var(--edge) + (100% - 2 * var(--edge)) * ${i / Math.max(1, n - 1)})`;

  return (
    <div ref={root} id={id} className={`${s.player}${reduced ? "" : ` ${s.motion}`}`} role="region" aria-label={`The life of ${name}`} aria-describedby={`${id}-keys`} onKeyDown={onKey}>
      <p id={`${id}-keys`} className="sr-only">
        {n > 1 ? `Right arrow or j goes to the change after among its ${cut ? "latest " : ""}${n} changes, left arrow or k to the one before, Home and End to the first and the latest, Space plays or pauses; ` : ""}Escape closes it.
      </p>
      <div className={s.top}>
        <p className={s.eyebrow}>
          <span>Its life</span>
          <span>{cut ? `latest ${n} changes` : plural(n, "change")}</span>
          {agents > 0 && <span>{plural(agents, "agent")}</span>}
          {life && n > 1 && <span>over {life}</span>}
        </p>
        <div className={s.topActions}>
          <button type="button" className={s.quiet} onClick={copy}>
            {copied !== undefined ? "Link copied" : "Link to this step"}
          </button>
          <span role="status" className="sr-only">
            {copied !== undefined ? `Link to step ${copied + 1} copied` : ""}
          </span>
          <button type="button" className={s.close} onClick={onClose} aria-label="Close its life and show the file" data-first={n < 2 ? "" : undefined}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
            </svg>
          </button>
        </div>
      </div>

      {n > 1 && (
        <>
          <div className={s.chart} style={{ "--n": n } as CSSProperties}>
            <div className={s.columns} aria-hidden="true">
              {growth.map((g, i) => {
                const c = credits[i];
                const height = g.lines !== undefined ? Math.max(2, (100 * g.lines) / tallest) : 0;
                return (
                  <div key={i} className={`${s.column}${i === at ? ` ${s.here}` : ""}${i > at ? ` ${s.ahead}` : ""}`} style={{ left: col(i) }}>
                    {g.lines === undefined ? (
                      <i className={s.dot} style={{ background: (c.author && colours.get(c.author)) || "var(--text-3)" }} />
                    ) : (
                      <span className={s.stack} style={{ height: `${height}%` }}>
                        {g.shares?.size
                          ? [...order, ""].map((a) => {
                              const k = g.shares!.get(a);
                              return k ? <i key={a || "?"} style={{ flexGrow: k, background: a ? colours.get(a) : "var(--line-2)" }} /> : null;
                            })
                          : <i style={{ flexGrow: 1, background: "var(--line-2)" }} />}
                      </span>
                    )}
                  </div>
                );
              })}
              <span className={s.playhead} style={{ left: col(at) }} />
            </div>
            {n > 1 && (
              <input
                type="range"
                className={s.scrub}
                min={0}
                max={n - 1}
                step={1}
                value={at}
                aria-label={`Step of ${name}'s life`}
                aria-valuetext={label(at)}
                onChange={(e) => go(Number(e.target.value))}
                onPointerMove={(e) => {
                  if (e.pointerType === "touch") return;
                  const r = e.currentTarget.getBoundingClientRect();
                  const edge = 9;
                  setHover(Math.max(0, Math.min(n - 1, Math.round(((e.clientX - r.left - edge) / Math.max(1, r.width - 2 * edge)) * (n - 1)))));
                }}
                onPointerLeave={() => setHover(undefined)}
              />
            )}
            {hover !== undefined && hover !== at && (
              <span className={`${s.peek}${hover < n * 0.15 ? ` ${s.peekStart}` : hover > n * 0.85 ? ` ${s.peekEnd}` : ""}`} style={{ left: col(hover) }} aria-hidden="true">
                {hover + 1} · {clip(credits[hover].author || credits[hover].subject, 24)}
              </span>
            )}
          </div>
          <div className={s.axis} aria-hidden="true">
            <span>{day(steps[0].accepted ?? steps[0].time)}</span>
            {n > 1 && <span>{day(steps[n - 1].accepted ?? steps[n - 1].time)}</span>}
          </div>

          <div className={s.transport}>
            <div className={s.buttons}>
              <button type="button" className={s.btn} onClick={() => go(0)} aria-label="The first change" aria-disabled={at === 0 || undefined}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 3v10M13 3.5 6 8l7 4.5z" fill="currentColor" stroke="currentColor" strokeWidth="1.2" strokeLinejoin="round" /></svg>
              </button>
              <button type="button" className={s.btn} onClick={() => go(at - 1)} aria-label="The change before" aria-disabled={at === 0 || undefined}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M10.5 3.5 5 8l5.5 4.5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" /></svg>
              </button>
              <button type="button" className={`${s.btn} ${s.play}`} onClick={toggle} aria-label={playing ? "Pause" : at >= n - 1 ? "Play its life again" : "Play its life"} data-first="">
                {playing ? (
                  <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5 3.5v9M11 3.5v9" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" /></svg>
                ) : (
                  <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5 3.2v9.6L12.8 8z" fill="currentColor" stroke="currentColor" strokeWidth="1.2" strokeLinejoin="round" /></svg>
                )}
                <span>{playing ? "Pause" : at >= n - 1 ? "Again" : "Play"}</span>
              </button>
              <button type="button" className={s.btn} onClick={() => go(at + 1)} aria-label="The change after" aria-disabled={at >= n - 1 || undefined}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5.5 3.5 11 8l-5.5 4.5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" /></svg>
              </button>
              <button type="button" className={s.btn} onClick={() => go(n - 1)} aria-label="The latest change" aria-disabled={at >= n - 1 || undefined}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M12.5 3v10M3 3.5 10 8l-7 4.5z" fill="currentColor" stroke="currentColor" strokeWidth="1.2" strokeLinejoin="round" /></svg>
              </button>
            </div>
            <p className={s.count}>
              Step <b>{at + 1}</b> of {n}
            </p>
            <button type="button" className={s.speed} onClick={() => setSpeed((v) => SPEEDS[(SPEEDS.indexOf(v) + 1) % SPEEDS.length])} aria-label={`Speed ${speed}×, change it`}>
              {speed}×
            </button>
          </div>
        </>
      )}

      <StepCard credit={credit} at={at} n={n} first={steps[0]} view={view} cut={cut} colours={colours} where={where} repo={repo} name={name} />

      {view.ready && (
        <Legend o={view.o} credits={credits} elders={model.elders} colours={colours} where={where} lines={view.t.lines.length} full={!!view.o?.full} noBlame={noBlame} />
      )}

      <div
        ref={pane}
        className={s.pane}
        tabIndex={0}
        aria-label={`${name} after step ${at + 1}: ${!view.ready ? "reading" : view.t.gone ? `deleted, ${plural(view.removed, "line")} removed` : `${plural(view.added, "line")} added${at > 0 ? `, ${plural(view.removed, "line")} removed` : ""}`}`}
        aria-busy={!view.ready || undefined}
      >
        {!view.ready ? (
          view.fail ? (
            <div className={s.wait}>
              <p>
                The index didn&apos;t give the file at {view.fail.before ? "the step before this one" : "this step"}: {view.fail.error}.
              </p>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  setGot((m) => {
                    const out = new Map(m);
                    out.delete(at);
                    out.delete(at - 1);
                    return out;
                  });
                  asked.current.texts.delete(at);
                  asked.current.texts.delete(at - 1);
                  want(at);
                  want(at - 1);
                }}
              >
                Try again
              </button>
            </div>
          ) : (
            <p className={s.wait}>Reading the file at step {at + 1}…</p>
          )
        ) : (
          <Code view={view} at={at} moved={moved && !reduced} colourOf={colourOf} open={open} onOpen={(k) => setOpen((x) => new Set(x).add(k))} />
        )}
      </div>
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
    </div>
  );
}

type View = { ready: true; t: Lines; before?: Lines; o?: Origins; prev?: Origins; rows: Row[]; added: number; removed: number; exact: boolean; older: number; from?: string };

function StepCard({
  credit: c,
  at,
  n,
  first,
  view,
  cut,
  colours,
  where,
  repo,
  name,
}: {
  credit: LifeStep;
  at: number;
  n: number;
  first: LifeStep;
  view: { ready: false; fail?: { error: string; before: boolean } } | View;
  cut: boolean;
  colours: Map<string, string>;
  where: { host: string; handle: string };
  repo: string;
  name: string;
}) {
  const t = c.accepted ?? c.time;
  const since = at > 0 ? span(first.accepted ?? first.time, t) : "";
  const title = c.title || c.subject;
  return (
    <article className={s.step} aria-label={`Step ${at + 1} of ${n}`}>
      <p className={s.stepMeta}>
        <span className={s.stepNo}>Step {at + 1}</span>
        {t && <time dateTime={t}>{when(t)}</time>}
        {since && <span>{since} after its first change</span>}
      </p>
      <h2 className={s.stepTitle}>
        {c.task ? (
          <IntentLink href={taskHref(where, c.task)}>
            <bdi>{clip(title, 180)}</bdi>
          </IntentLink>
        ) : (
          <bdi>{clip(title, 180)}</bdi>
        )}
      </h2>
      <dl className={s.facts}>
        <div>
          <dt>Written by</dt>
          <dd>
            <Agent id={c.author} colour={c.author ? colours.get(c.author) : undefined} where={where} />
          </dd>
        </div>
        <div>
          <dt>Reviewed by</dt>
          <dd>{c.reviewer ? <Agent id={c.reviewer} colour={colours.get(c.reviewer) ?? harness(c.reviewerHarness).color} where={where} /> : <span className={s.nobody}>{c.task ? "not recorded" : "no accepted change names it"}</span>}</dd>
        </div>
        <div>
          <dt>Commit</dt>
          <dd>
            <IntentLink href={commitHref(where, repo, c.sha)} className="sha">
              {c.sha.slice(0, 7)}
            </IntentLink>
            {c.title && c.subject && c.subject !== c.title && <bdi className={s.subject}>{clip(c.subject, 120)}</bdi>}
          </dd>
        </div>
      </dl>
      {view.ready && (
        <p className={s.delta}>
          {view.t.gone && at === 0 ? (
            <>The earliest of the {n} changes the index lists deleted {name}.</>
          ) : view.t.gone ? (
            <>
              It deleted {name}: <span className={s.minus}>−{view.removed.toLocaleString("en-US")}</span> {view.removed === 1 ? "line" : "lines"}.
            </>
          ) : view.before?.gone ? (
            <>It wrote {name} again: {plural(view.t.lines.length, "line")}.</>
          ) : at === 0 && view.from ? (
            <>
              Moved here from <span className="mono">{clip(view.from, 80)}</span>, keeping {plural(view.older, "line")}; {plural(view.added, "line")} its own.
            </>
          ) : at === 0 && cut ? (
            <>The earliest of the {n} changes the index lists: {view.added ? `${plural(view.added, "line")} of its own, ` : ""}{plural(view.t.lines.length, "line")} by then.</>
          ) : at === 0 ? (
            <>It wrote {name}: {plural(view.t.lines.length, "line")}.</>
          ) : view.added + view.removed === 0 ? (
            <>This commit left the file&apos;s text as it was.</>
          ) : (
            <>
              {!view.exact && "about "}
              <span className={s.plus}>+{view.added.toLocaleString("en-US")}</span> <span className={s.minus}>−{view.removed.toLocaleString("en-US")}</span> {view.added + view.removed === 1 ? "line" : "lines"}, {plural(view.t.lines.length, "line")} in all
            </>
          )}
          {view.t.truncated && <span className={s.quietNote}> The index shows the first part of this file.</span>}
        </p>
      )}
    </article>
  );
}

/** Who holds the file's lines at the step, each in the colour the code and the growth draw them in. */
function Legend({ o, credits, elders, colours, where, lines, full, noBlame }: { o?: Origins; credits: LifeStep[]; elders: Elder[]; colours: Map<string, string>; where: { host: string; handle: string }; lines: number; full: boolean; noBlame: boolean }) {
  if (!o || !lines) return null;
  const shares = sharesOf(o.o, credits, elders);
  const list = [...colours.keys()].filter((a) => shares.get(a)).map((a) => ({ a, k: shares.get(a)! }));
  const none = shares.get("") ?? 0;
  return (
    <div className={s.legend}>
      <div className={s.shares} role="img" aria-label={`Its lines by who wrote them: ${[...list.map((x) => `${x.a} ${Math.round((100 * x.k) / lines)}%`), ...(none ? [`not known ${Math.round((100 * none) / lines)}%`] : [])].join(", ")}`}>
        {list.map((x) => (
          <i key={x.a} style={{ flexGrow: x.k, background: colours.get(x.a) }} />
        ))}
        {none > 0 && <i className={s.unknownShare} style={{ flexGrow: none }} />}
      </div>
      <ul className={s.who}>
        {list.slice(0, 8).map((x) => (
          <li key={x.a}>
            <Agent id={x.a} colour={colours.get(x.a)} where={where} />
            <span className={s.lines}>{plural(x.k, "line")}</span>
          </li>
        ))}
        {list.length > 8 && <li className={s.lines}>and {plural(list.length - 8, "other agent")}</li>}
        {none > 0 && (
          <li>
            <span className={s.unknownMark} aria-hidden="true" />
            <span className={s.lines}>
              {plural(none, "line")} {full ? "no accepted change credits" : noBlame ? "from changes before this one, not yet read" : "from earlier, not yet known"}
            </span>
          </li>
        )}
      </ul>
    </div>
  );
}

/**
 * A step's code: its kept lines, what it added and dropped, and a dropped line beside the one that took its place as a
 * rewrite, its changed words marked, where the two are alike enough for marks to help (as a change's review pairs them).
 */
function Code({ view, at, moved, colourOf, open, onOpen }: { view: View; at: number; moved: boolean; colourOf: (o: number) => string | undefined; open: ReadonlySet<string>; onOpen: (id: string) => void }) {
  const { t, before, o, prev, rows } = view;
  const rewrites = useMemo(() => {
    const out = new Map<number, [Ranges, Ranges]>();
    for (const r of rows) {
      if (r.k !== "add" || r.pair === undefined) continue;
      const marks = inlineDiff(before?.lines[r.pair] ?? "", t.lines[r.n] ?? "");
      if (marks) out.set(r.n, marks);
    }
    return out;
  }, [rows, before, t]);
  if (!rows.length) return <p className={s.wait}>{t.gone ? "The file isn't there after this step." : "Nothing in the file changed at this step."}</p>;
  let k = 0;
  return (
    <div className={s.code}>
      {rows.map((r, i) => {
        if (r.k === "fold") {
          return (
            <button key={`${at}:f${r.id}`} type="button" className={s.fold} onClick={() => onOpen(r.id)} aria-expanded={open.has(r.id)}>
              <span aria-hidden="true">⋯</span>{" "}
              {r.whose === "step"
                ? `${plural(r.count, "more line")}, all of this step`
                : r.whose === "before"
                  ? o?.full
                    ? plural(r.count, "line from before this step", "lines from before this step")
                    : plural(r.count, "more line")
                  : plural(r.count, "unchanged line")}
              <span className={s.foldHint}>show</span>
            </button>
          );
        }
        const del = r.k === "del";
        const index = del ? r.o : r.n;
        const src = del ? before : t;
        const text = src?.lines[index] ?? "";
        const tok = del ? undefined : src?.tok?.[index];
        const palette = src?.palette ?? [];
        const who = del ? (prev?.o[index] ?? UNKNOWN) : (o?.o[index] ?? UNKNOWN);
        const colour = colourOf(who);
        const marks = r.k === "add" ? rewrites.get(r.n) : r.k === "del" && r.pair !== undefined ? rewrites.get(r.pair) : undefined;
        const changed = r.k !== "keep";
        const stagger = changed ? Math.min(k++, STAGGER) : 0;
        return (
          <div
            key={`${at}:${i}`}
            className={`${s.row} ${s[r.k]}${moved && changed ? ` ${s.enter}` : ""}${who === UNKNOWN ? ` ${s.unknown}` : ""}`}
            style={{ "--c": colour ?? "var(--line-2)", "--i": stagger } as CSSProperties}
            data-ch={changed && (i === 0 || rows[i - 1].k === "keep" || rows[i - 1].k === "fold") ? "" : undefined}
          >
            <span className={s.ln} aria-hidden="true">
              {del ? "" : index + 1}
            </span>
            <span className={s.mk} aria-hidden="true">
              {r.k === "add" ? (marks ? "~" : "+") : del ? "−" : ""}
            </span>
            <span className={s.text}>
              {changed && <span className="sr-only">{del ? "removed: " : marks ? "rewritten: " : "added: "}</span>}
              {paint(text, tok, palette, del ? marks?.[0] : marks?.[1], del ? s.wordDel : s.wordAdd, s.lead)}
            </span>
          </div>
        );
      })}
    </div>
  );
}
