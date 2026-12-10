"use client";

import { lazy, Suspense, useCallback, useEffect, useReducer, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { hostApi, logPath, savedKey } from "@/lib/logPaths";
import type { Job, JobEvent } from "@/lib/verify/job";
import type { Issue, Saved, SealResult, Verdict } from "@/lib/verify/run";
import type { Tamper } from "@/lib/verify/tamper";
import { fmt, mb, secs, when } from "./format";
import s from "./VerifyPanel.module.css";

const loadVerdict = () => import("./Verdict");
/** React's lazy rather than next/dynamic: a verdict exists only after a run, and next/dynamic's runtime would load
 * with every page that shows the panel. */
const VerdictView = lazy(loadVerdict);

type Props = {
  host: string;
  handle: string;
  swarm: string;
  /** The log's size as the index last saw it, for the grid shown before a run. */
  entries: number;
  /** The swarm policy's witness keys as the index replayed them, when it says; else the genesis's are used. */
  witnessKeys?: string[];
  quorum?: number;
  witnessNames?: string[];
  /** The name the host signs its checkpoints with, as the index last saw them signed. */
  hostName?: string;
  /** The entry the tamper demo flips a byte of. */
  demoEntry?: number;
  /** Link to the log explorer, from a page that isn't it. */
  logLink?: boolean;
};

type TileState = "pending" | "loading" | "ok" | "bad" | "before";
type Tile = { level: number; n: number; w: number; state: TileState };

type State = {
  status: "idle" | "running" | "done";
  tamper?: Tamper;
  /** What the tamper demo did change, once it has: nothing, for a checkpoint with nothing of that kind to change. */
  changed?: Tamper;
  size: number;
  from: number;
  origin?: string;
  root?: string;
  tiles: Tile[];
  done: number;
  total: number;
  bytes: number;
  last?: { index: number; kind: string; author: string };
  rootOk?: boolean;
  /** The root the entries make, once they're all in. */
  computed?: string;
  seals: SealResult[];
  consistency?: { ok: boolean; from: number; at: number };
  issues: Issue[];
  verdict?: Verdict;
  started: number;
  crash?: string;
};

const TILE = 256;

function previewTiles(size: number): Tile[] {
  const out: Tile[] = [];
  for (let n = 0; n * TILE < size; n++) out.push({ level: 0, n, w: Math.min(TILE, size - n * TILE), state: "pending" });
  return out;
}

const initial = (entries: number): State => ({ status: "idle", size: entries, from: 0, tiles: previewTiles(entries), done: 0, total: 0, bytes: 0, seals: [], issues: [], started: 0 });

type Action = { type: "start"; tamper?: Tamper } | { type: "events"; events: JobEvent[] } | { type: "reset"; entries: number };

function reduce(st: State, a: Action): State {
  if (a.type === "reset") return initial(a.entries);
  if (a.type === "start") return { ...initial(st.size), status: "running", tamper: a.tamper, started: Date.now() };
  let next = { ...st };
  for (const e of a.events) {
    switch (e.t) {
      case "checkpoint":
        next = {
          ...next,
          size: e.size,
          from: e.from,
          origin: e.origin,
          root: e.root,
          total: e.size - e.from,
          tiles: [
            ...previewTiles(e.size).map((t) => (e.tiles.some((x) => x.level === 0 && x.n === t.n) ? t : { ...t, state: "before" as const })),
            ...e.tiles.filter((t) => t.level > 0).map((t) => ({ ...t, state: "pending" as const })),
          ],
        };
        break;
      case "tile":
        next.tiles = next.tiles.map((t) => (t.level === e.level && t.n === e.n ? { ...t, w: e.w, state: e.state } : t));
        break;
      case "entries":
        next = { ...next, done: e.done, bytes: e.bytes, last: e.last ?? next.last };
        break;
      case "root":
        next = { ...next, rootOk: e.ok, computed: e.root };
        break;
      case "seal":
        next.seals = [...next.seals, e.seal];
        break;
      case "consistency":
        next.consistency = { ok: e.ok, from: e.from, at: e.at };
        break;
      case "issue":
        next.issues = [...next.issues, e.issue];
        break;
      case "done":
        next = { ...next, status: "done", verdict: e.verdict, issues: e.verdict.issues };
        break;
      case "tampered":
        next.changed = e.changed;
        break;
      case "crash":
        next = { ...next, status: "done", crash: e.error };
        break;
    }
  }
  return next;
}

/** Where a run that stopped part way keeps what it got through, beside what a finished one verified. */
const partialKey = (swarm: string) => `${savedKey(swarm)}:partial`;

function loadSaved(swarm: string, partial = false): Saved | undefined {
  try {
    const v = JSON.parse(localStorage.getItem(partial ? partialKey(swarm) : savedKey(swarm)) ?? "null");
    return v && v.v === 1 && v.swarm === swarm && !!v.partial === partial ? (v as Saved) : undefined;
  } catch {
    return undefined;
  }
}

function keep(saved: Saved) {
  try {
    localStorage.setItem(saved.partial ? partialKey(saved.swarm) : savedKey(saved.swarm), JSON.stringify(saved));
  } catch {}
}

function forget(swarm: string, partial = false) {
  try {
    localStorage.removeItem(partial ? partialKey(swarm) : savedKey(swarm));
  } catch {}
}

/** Where a stopped run got to, when that's past what a finished one verified: the next run goes on from there. */
const goesOn = (saved?: Saved, partial?: Saved) => (partial && partial.size > (saved?.size ?? 0) ? partial : undefined);

/**
 * "Verify this swarm": the browser checks the whole log itself, in a worker, from the swarm id alone, and draws the
 * check as it goes: each tile of 256 entries filling in, the tiles above them, the root against the host's signed
 * checkpoint, and each signature on it. What it verified stays in this browser, so the next visit checks only what's
 * new and that the log still extends it. The tamper demo changes one byte, or the witness's seal, in memory first.
 */
export function VerifyPanel({ host, handle, swarm, entries, witnessKeys, quorum, witnessNames, hostName, demoEntry, logLink }: Props) {
  const [st, dispatch] = useReducer(reduce, entries, initial);
  const [saved, setSaved] = useState<Saved | undefined>();
  const [partial, setPartial] = useState<Saved | undefined>();
  const [demo, setDemo] = useState<"flip" | "witness">("flip");
  const queue = useRef<JobEvent[]>([]);
  const frame = useRef(0);
  const worker = useRef<Worker | null>(null);
  /** A check is under way: its buttons stay focusable, so a keyboard keeps its place, but start nothing more. */
  const busy = useRef(false);
  /** The running check is the tamper demo's: it checked nothing real, so it leaves what this browser kept alone. */
  const demoRun = useRef(false);
  const [said, setSaid] = useState("");

  useEffect(() => {
    setSaved(loadSaved(swarm));
    setPartial(loadSaved(swarm, true));
  }, [swarm]);
  useEffect(() => () => worker.current?.terminate(), []);

  const flush = useCallback(() => {
    frame.current = 0;
    const events = queue.current;
    queue.current = [];
    if (events.length) dispatch({ type: "events", events });
  }, []);

  const onEvent = useCallback(
    (e: JobEvent) => {
      if (e.t === "progress") {
        keep(e.saved);
        return;
      }
      queue.current.push(e);
      if (e.t === "done" || e.t === "crash") busy.current = false;
      if (e.t === "done") {
        if (e.verdict.saved) {
          keep(e.verdict.saved);
          setSaved(e.verdict.saved);
        }
        // A finished run, or one that found the log wrong, leaves nothing to go on from; one that couldn't finish does.
        if (!demoRun.current) {
          if (!e.verdict.incomplete) forget(swarm, true);
          setPartial(e.verdict.incomplete ? loadSaved(swarm, true) : undefined);
        }
        flush();
      } else if (!frame.current) frame.current = requestAnimationFrame(flush);
    },
    [flush, swarm],
  );

  const start = useCallback(
    (tamper?: Tamper, fresh = false) => {
      if (busy.current) return;
      busy.current = true;
      demoRun.current = !!tamper;
      loadVerdict();
      worker.current?.terminate();
      if (fresh) {
        forget(swarm);
        forget(swarm, true);
        setSaved(undefined);
        setPartial(undefined);
      }
      const kept = !fresh && !tamper;
      const prior = kept ? loadSaved(swarm) : undefined;
      const resume = kept ? goesOn(prior, loadSaved(swarm, true)) : undefined;
      const job: Job = { base: hostApi({ host, handle }), swarm, witnesses: witnessKeys, quorum, prior, resume, tamper };
      dispatch({ type: "start", tamper });
      try {
        const w = new Worker(new URL("../../lib/verify/worker.ts", import.meta.url), { type: "module" });
        w.onmessage = (ev) => onEvent(ev.data);
        w.onerror = () => onEvent({ t: "crash", error: "the verifier's worker stopped" });
        w.postMessage(job);
        worker.current = w;
      } catch {
        import("@/lib/verify/job").then((m) => m.runJob(job, onEvent)).catch((e) => onEvent({ t: "crash", error: String(e) }));
      }
    },
    [host, handle, swarm, witnessKeys, quorum, onEvent],
  );
  const goOn = goesOn(saved, partial);

  // Screen readers hear where the check is at most every couple of seconds, and then its verdict once, which the
  // progress gives way to so that no count is left behind contradicting it.
  const lastSaid = useRef(0);
  useEffect(() => {
    if (st.status !== "running") {
      lastSaid.current = 0;
      setSaid("");
    } else if (st.total > 0 && Date.now() - lastSaid.current > 2500) {
      lastSaid.current = Date.now();
      setSaid(`Checked ${fmt(st.done)} of ${fmt(st.total)} entries`);
    }
  }, [st.status, st.done, st.total]);

  const v = st.verdict;
  const running = st.status === "running";
  const elapsed = v ? v.ms : running ? Date.now() - st.started : 0;
  const witnesses = st.seals.filter((x) => x.role === "witness");
  const hostSeal = st.seals.find((x) => x.role === "host");
  const expected = witnessNames?.length ? witnessNames : witnessKeys?.map((k) => k.split("+")[0]) ?? [];
  const hasWitness = expected.length > 0 || witnesses.length > 0;
  // Once a check has read the host's checkpoint, the demo's entry is one it covers: the check reads no other.
  const wanted = demoEntry ?? Math.max(0, entries - 1);
  const demoAt = st.origin && st.size > 0 ? Math.min(wanted, st.size - 1) : wanted;

  return (
    <section className={`card ${s.panel}`} aria-labelledby="verify-title">
      <div className={s.head}>
        <div className={s.lede}>
          <h2 id="verify-title" className={s.title}>
            Verify it yourself
          </h2>
          <p className="muted">
            Your browser checks this swarm&apos;s whole log from its id alone: every entry&apos;s author signature, the tree its
            entries make against the root the host signed, and the witnesses&apos; seals on it. Nothing here asks you to take
            this site&apos;s word for the log.
          </p>
          {logLink && (
            <p className={s.prior}>
              <IntentLink href={logPath({ host, handle })} className={s.logLink}>
                Browse every entry in the log
              </IntentLink>
              : each one&apos;s signed message, its author and its place in the tree.
            </p>
          )}
          {goOn && st.status === "idle" ? (
            <p className={s.prior}>
              This browser checked {fmt(goOn.size)} of this log&apos;s entries on {when(goOn.at)} before that check stopped. It
              goes on from there, and checks every entry against the root the host signed once it has them all
              {saved ? `, and the host's proof that its log still extends the ${fmt(saved.size)} this browser verified on ${when(saved.at)}` : ""}.
            </p>
          ) : (
            saved &&
            st.status === "idle" && (
              <p className={s.prior}>
                This browser verified {fmt(saved.size)} entries here on {when(saved.at)}. It checks only what&apos;s new, and the
                host&apos;s proof that its log still extends what you verified.
              </p>
            )
          )}
        </div>
        <div className={s.actions}>
          <button type="button" className={`btn btn-primary${running ? ` ${s.busy}` : ""}`} onClick={() => start()} aria-disabled={running}>
            {running ? "Verifying…" : goOn ? "Go on verifying" : saved ? "Verify what's new" : "Verify this swarm"}
          </button>
          {(saved || goOn) && !running && (
            <button type="button" className={s.link} onClick={() => start(undefined, true)}>
              Verify from scratch
            </button>
          )}
        </div>
      </div>

      <div className={s.stage} aria-hidden="true">
        <div className={s.top}>
          <Node label="the entries' root" state={st.rootOk === undefined ? (running ? "loading" : "pending") : st.rootOk ? "ok" : "bad"} value={st.computed?.slice(0, 10)} />
          <span className={s.arrow} />
          <div className={`${s.cp} ${st.rootOk === false ? s.bad : st.rootOk ? s.ok : ""}`}>
            <span className={s.cpLabel}>checkpoint</span>
            <span className={s.cpSize}>{st.origin ? fmt(st.size) : entries ? `~${fmt(entries)}` : "—"}</span>
            <span className={s.cpSub}>entries the host signed{st.root ? `, root ${st.root.slice(0, 8)}…` : ""}</span>
          </div>
          <span className={s.arrow} />
          <div className={s.seals}>
            <Seal name={hostSeal?.name ?? hostName ?? host} role="host" seal={hostSeal} running={running} />
            {(witnesses.length ? witnesses.map((w) => w.name) : expected).map((name, i) => (
              <Seal key={`${name}-${i}`} name={name} role="witness" seal={witnesses.find((w) => w.name === name)} running={running} />
            ))}
          </div>
        </div>
        <Tree tiles={st.tiles} demoTile={st.changed?.kind === "flip" ? Math.floor(st.changed.entry / TILE) : undefined} />
        <p className={s.legend}>
          {st.tiles.filter((t) => t.level === 0).length === 1 ? "One tile" : `${fmt(st.tiles.filter((t) => t.level === 0).length)} tiles`} of up to 256 entries
          each, the host&apos;s own hashes of the log{st.tiles.some((t) => t.level > 0) ? "; the bar above holds the hashes of whole tiles" : ""}. Each lights as its
          entries, signatures and hashes check out{st.tiles.some((t) => t.state === "before") ? "; the dim ones this browser verified on an earlier visit" : ""}.
        </p>
        <div className={s.ticker}>
          <span>
            <b>{fmt(st.done)}</b>
            {st.total ? ` of ${fmt(st.total)}` : ""} entries checked
          </span>
          {st.status !== "idle" && (
            <>
              <span>{mb(st.bytes)}</span>
              <span>{secs(elapsed)}</span>
            </>
          )}
          {st.last && (
            <span className={s.lastEntry}>
              #{fmt(st.last.index)} {st.last.kind} · {st.last.author.slice(0, 40)}
            </span>
          )}
        </div>
      </div>

      <div className="sr-only" aria-live="polite">
        {said}
      </div>
      <div role="status">
        {(v || st.crash) && (
          <Suspense>
            <VerdictView v={v} crash={st.crash} tamper={st.tamper} changed={st.changed} host={host} handle={handle} />
          </Suspense>
        )}
      </div>

      <details className={s.demo}>
        <summary>Tamper demo: watch the check catch a change</summary>
        <p className="muted">
          This changes what your browser received, in its memory only, then runs the same check. The host and the log are
          untouched.
        </p>
        <fieldset className={s.choices}>
          <legend className="sr-only">What to change</legend>
          <label>
            <input type="radio" name="tamper" checked={demo === "flip"} onChange={() => setDemo("flip")} /> Flip one byte in entry #
            {fmt(demoAt)}
          </label>
          {hasWitness && (
            <label>
              <input type="radio" name="tamper" checked={demo === "witness"} onChange={() => setDemo("witness")} /> Forge the
              witness&apos;s seal on the checkpoint
            </label>
          )}
        </fieldset>
        <button
          type="button"
          className={`btn${running ? ` ${s.busy}` : ""}`}
          aria-disabled={running}
          onClick={() => start(demo === "flip" || !hasWitness ? { kind: "flip", entry: demoAt } : { kind: "witness" })}
        >
          Run the tampered check
        </button>
      </details>
    </section>
  );
}

function Node({ label, state, value }: { label: string; state: TileState; value?: string }) {
  return (
    <div className={`${s.node} ${s[state] ?? ""}`}>
      <span className={s.dot} />
      <span className={s.cpLabel}>{label}</span>
      <code className={s.hash}>{value ? `${value}…` : "········"}</code>
    </div>
  );
}

function Seal({ name, role, seal, running }: { name: string; role: "host" | "witness"; seal?: SealResult; running: boolean }) {
  const state = seal ? (seal.ok ? "ok" : seal.present ? "bad" : "missing") : running ? "loading" : "pending";
  return (
    <div className={`${s.seal} ${s[state] ?? ""}`}>
      <svg viewBox="0 0 40 40" className={s.sealIcon}>
        <circle cx="20" cy="20" r="17" />
        {state === "ok" && <path d="M12.5 20.5l5 5 10-11" />}
        {state === "bad" && <path d="M14 14l12 12M26 14l-12 12" />}
      </svg>
      <span className={s.sealName}>{name.slice(0, 32)}</span>
      <span className={s.sealRole}>
        {role === "host" ? "the host" : "a witness"}
        {seal?.time ? ` · ${when(seal.time * 1000)}` : ""}
      </span>
    </div>
  );
}

/** The tiles, 256 entries each, in rows, and the tiles above them as bars over the stretch of the log each covers. */
function Tree({ tiles, demoTile }: { tiles: Tile[]; demoTile?: number }) {
  const base = tiles.filter((t) => t.level === 0);
  const upper = tiles.filter((t) => t.level > 0);
  const cols = Math.max(1, Math.min(base.length, 32));
  const rows = Math.max(1, Math.ceil(base.length / cols));
  const W = 1000;
  const gap = 6;
  const cell = (W - gap * (cols - 1)) / cols;
  const ch = Math.min(cell, 34);
  const levels = [...new Set(upper.map((t) => t.level))].sort((a, b) => b - a);
  const barH = 10;
  const top = 26 + levels.length * (barH + 14);
  const H = top + rows * (ch + gap);
  /** A log of one tile draws it under the stem, wide enough to see however few entries it holds. */
  const alone = base.length === 1 ? Math.max((cell * base[0].w) / TILE, 3 * ch) : 0;
  const xOf = (n: number) => (alone ? (W - alone) / 2 : (n % cols) * (cell + gap));
  const yOf = (n: number) => top + Math.floor(n / cols) * (ch + gap);
  /** A tile above the base, as its share of its level's row: each holds the hashes of up to 256 tiles below it. */
  const span = (t: Tile) => {
    const row = upper.filter((u) => u.level === t.level);
    const total = row.reduce((n, u) => n + u.w, 0);
    const before = row.filter((u) => u.n < t.n).reduce((n, u) => n + u.w, 0);
    return [(before / total) * W + (before ? gap / 2 : 0), ((before + t.w) / total) * W - (before + t.w < total ? gap / 2 : 0)];
  };
  return (
    <svg className={s.tree} viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="xMidYMin meet">
      <line x1={W / 2} y1={0} x2={W / 2} y2={levels.length ? 26 : top - 8} className={s.stem} />
      {levels.map((lv, k) =>
        upper
          .filter((t) => t.level === lv)
          .map((t) => {
            const [x1, x2] = span(t);
            const y = 26 + k * (barH + 14);
            return (
              <g key={`u${t.level}-${t.n}`}>
                <line x1={(x1 + x2) / 2} y1={y} x2={W / 2} y2={y - 14 > 0 ? y - 14 : 0} className={s.stem} />
                <rect x={x1} y={y} width={x2 - x1} height={barH} rx={3} className={`${s.cell} ${s[t.state] ?? ""}`} />
              </g>
            );
          }),
      )}
      {base.map((t) => (
        <rect
          key={t.n}
          x={xOf(t.n)}
          y={yOf(t.n)}
          width={alone || (cell * t.w) / TILE}
          height={ch}
          rx={Math.min(5, ch / 4)}
          className={`${s.cell} ${s[t.state] ?? ""}${t.n === demoTile ? ` ${s.demoTile}` : ""}`}
        />
      ))}
    </svg>
  );
}
