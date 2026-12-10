"use client";

import { useRouter } from "next/navigation";
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { replaceAddress } from "@/lib/landing";
import { ACCEPT, aggregate, BUILD, cut, KIND_INFO, lonely, partnersOf, SENDBACK, shownTies, SIDE, whenOf, type Agg, type Collab } from "@/lib/collab";
import { GROUP_MIN, groupsOf, type Groups } from "@/lib/collabGroups";
import { factsOf, sameTasks, type Seg } from "@/lib/collabStory";
import { clip, harness, initials, plural } from "@/lib/format";
import { frameStep } from "@/lib/frame";
import type { Bin } from "@/lib/history";
import { browserOnly } from "../browserOnly";
import { IntentLink } from "../IntentLink";
import { Scrubber, type ScrubMark, type Tick } from "../Scrubber";
import type { Side } from "./NetworkCanvas";
import { PairsTable } from "./PairsTable";
import s from "./Network.module.css";
import { isStill } from "@/lib/still";

const NetworkCanvas = browserOnly(
  () => import("./NetworkCanvas").then((m) => m.default),
  <div className={s.stageWrap}>
    <div className={s.stageWait}>Drawing the network…</div>
  </div>,
);

const KIND_CLASS = [s.accept, s.sendback, s.build, s.side];

/** Idle stretches longer than this take no more of the replay's slider than this. */
const IDLE_S = 480;
const PLAY_S = 18;
const MINS = [1, 2, 3, 5];

type Clock = { at: number[]; v: number[]; total: number };

/** The replay's clock: every moment something happened, with quiet stretches cut short. */
function clockOf(c: Collab): Clock {
  const at = [...new Set([0, ...c.t, ...c.nodes.flatMap((n) => (n.joined === undefined ? [] : [n.joined])), c.end])].sort((a, b) => a - b);
  const v = [0];
  for (let i = 1; i < at.length; i++) v.push(v[i - 1] + Math.min(at[i] - at[i - 1], IDLE_S));
  return { at, v, total: v[v.length - 1] };
}

function interp(from: number[], to: number[], x: number) {
  const i = cut(from, x);
  if (i <= 0) return to[0];
  if (i >= from.length) return to[to.length - 1];
  const f = from[i] > from[i - 1] ? (x - from[i - 1]) / (from[i] - from[i - 1]) : 0;
  return to[i - 1] + (to[i] - to[i - 1]) * f;
}

/** Side by side is on when it doesn't swamp the rest; the weakest ties are hidden while there are many per agent. */
function defaults(now: Agg) {
  let active = 0;
  for (const a of now.active) active += a;
  const per = (k: boolean[], m: number) => shownTies(now, k, m).length;
  const budget = Math.max(40, active * 5);
  const kinds = [true, true, true, per([false, false, false, true], 1) <= budget / 2];
  const min = MINS.find((m) => per(kinds, m) <= budget) ?? MINS[MINS.length - 1];
  return { kinds, min };
}

const momentOf = (hash: string) => {
  const m = /(?:^#|&)t=(\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d)?Z)/.exec(hash);
  return m ? Date.parse(m[1]) : NaN;
};

/** The network of who works with whom: the story at a glance, the graph with its replay, and every tie as a table. */
export function NetworkExplorer({ c, base, name, note }: { c: Collab; base: string; name: string; note?: string }) {
  const router = useRouter();
  const clock = useMemo(() => clockOf(c), [c]);
  const now = useMemo(() => aggregate(c), [c]);
  const first = useMemo(() => defaults(now), [now]);
  /** The replay's position, or null to follow now: a refresh that brings newer ties moves now along with it. */
  const [at, setAt] = useState<number | null>(null);
  const v = at ?? clock.total;
  const setV = useCallback((x: number) => setAt(x >= clock.total ? null : x), [clock]);
  const [scrubbing, setScrubbing] = useState(false);
  const [playing, setPlaying] = useState(false);
  const [canPlay, setCanPlay] = useState(true);
  const [kinds, setKinds] = useState(first.kinds);
  const [min, setMin] = useState(first.min);
  const [showGroups, setShowGroups] = useState(true);
  const [selId, setSelId] = useState<string | null>(null);
  const [hover, setHover] = useState<number | null>(null);
  const [side, setSide] = useState<Side>("right");
  const [touched, setTouched] = useState(false);
  const vRef = useRef(v);
  vRef.current = v;

  const atEnd = v >= clock.total;
  const upto = atEnd ? c.end : Math.round(interp(clock.v, clock.at, v));
  const agg = useMemo(() => (atEnd ? now : aggregate(c, upto)), [c, upto, atEnd, now]);
  const ties = useMemo(() => shownTies(agg, kinds, min), [agg, kinds, min]);
  // Groups and what a screen reader hears follow the moment once it holds still, and every so often while it plays.
  const moving = scrubbing || playing;
  const [held, setHeld] = useState(() => ({ c, agg, ties }));
  const latest = useRef(held);
  latest.current = { c, agg, ties };
  useEffect(() => {
    if (!moving) setHeld({ c, agg, ties });
  }, [c, agg, ties, moving]);
  useEffect(() => {
    if (!moving) return;
    const t = setInterval(() => setHeld(latest.current), 700);
    return () => clearInterval(t);
  }, [moving]);
  const settled = useDeferredValue(held.c === c ? held : latest.current);
  const groups = useMemo<Groups>(() => groupsOf(c.nodes.length, settled.ties, settled.agg.accepted), [c, settled]);
  const bridges = useMemo(() => new Set(groups.bridges.map((b) => b.i)), [groups]);
  const facts = useMemo(() => factsOf(c, agg, groups), [c, agg, groups]);
  const ids = useMemo(() => new Map(c.nodes.map((n, i) => [n.id, i])), [c]);
  const sel = selId === null ? null : (ids.get(selId) ?? null);
  const setSel = useCallback((i: number | null) => setSelId(i === null ? null : c.nodes[i].id), [c]);
  const selRef = useRef(sel);
  selRef.current = sel;

  const open = useCallback((i: number) => router.push(`${base}/agents/${encodeURIComponent(c.nodes[i].id)}`), [router, base, c]);
  const pick = useCallback(
    (i: number | null, how: "mouse" | "touch" | "key", at: Side) => {
      if (how === "mouse" && i !== null) return open(i);
      if (how === "touch" && i !== null && i === selRef.current) return open(i);
      setTouched(how === "touch");
      setSel(i);
      setSide(at);
    },
    [open, setSel],
  );
  const onHover = useCallback((i: number | null, at: Side) => {
    setHover(i);
    if (i !== null) setSide(at);
  }, []);
  const select = (i: number) => {
    setSel(i);
    setTouched(false);
    document.getElementById("network-stage")?.scrollIntoView({ block: "nearest", behavior: canPlay ? "smooth" : "auto" });
  };

  useEffect(() => {
    setCanPlay(!isStill());
    const h = location.hash;
    const a = /(?:^#|&)a=([^&]+)/.exec(h);
    if (a) {
      try {
        const id = decodeURIComponent(a[1]);
        if (ids.has(id)) {
          setSelId(id);
          document.getElementById("network-stage")?.scrollIntoView({ block: "start" });
        }
      } catch {}
    }
    const t = momentOf(h);
    if (Number.isFinite(t)) setV(interp(clock.at, clock.v, (t - c.t0) / 1000));
    // The address is read once, when the page opens.
  }, []);

  useEffect(() => {
    if (scrubbing || playing) return;
    const parts = [];
    if (sel !== null) parts.push(`a=${encodeURIComponent(c.nodes[sel].id)}`);
    if (!atEnd) parts.push(`t=${new Date(c.t0 + upto * 1000).toISOString().replace(/\.\d+Z$/, "Z")}`);
    const hash = parts.length ? `#${parts.join("&")}` : "";
    if (hash !== location.hash && (hash || location.hash)) replaceAddress(`${location.pathname}${location.search}${hash}`);
  }, [sel, upto, atEnd, scrubbing, playing, c]);

  useEffect(() => {
    if (!playing) return;
    let raf = 0;
    let last = performance.now();
    const step = (t: number) => {
      const dt = frameStep(t, last, 100) / 1000;
      last = t;
      const next = Math.min(clock.total, vRef.current + (clock.total / PLAY_S) * dt);
      vRef.current = next;
      setV(next);
      if (next >= clock.total) setPlaying(false);
      else raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [playing, clock]);

  const wave = useMemo<Bin[]>(() => {
    const bins: Bin[] = Array.from({ length: 96 }, () => ({ accepted: 0, other: 0 }));
    if (clock.total <= 0) return bins;
    for (let e = 0; e < c.t.length; e++) {
      const b = bins[Math.min(95, Math.floor((interp(clock.at, clock.v, c.t[e]) / clock.total) * 96))];
      if (c.k[e] === ACCEPT) b.accepted++;
      else b.other++;
    }
    return bins;
  }, [c, clock]);
  const marks = useMemo<ScrubMark[]>(
    () =>
      c.nodes.length > 40
        ? []
        : c.nodes.flatMap((n) => (n.joined === undefined || n.joined === 0 ? [] : [{ v: interp(clock.at, clock.v, n.joined), tone: harness(n.h).color, text: `${clip(n.id, 30)} joined` }])),
    [c, clock],
  );
  const ticks = useMemo<Tick[]>(() => {
    const day = 86_400;
    const out: Tick[] = [];
    const start = c.t0 / 1000;
    for (let t = Math.ceil(start / day) * day; t <= start + c.end && out.length < 400; t += day) {
      const d = new Date(t * 1000);
      out.push({ v: interp(clock.at, clock.v, t - start), label: `${d.toUTCString().slice(0, 3)} ${d.getUTCDate()}` });
    }
    const every = Math.ceil(out.length / 8);
    return out.length <= 8 ? out : out.filter((_, i) => i % every === 0);
  }, [c, clock]);

  // The timeline says who has left the swarm but not when, so a moment past counts them among those who had joined.
  let staying = 0;
  let left = 0;
  agg.active.forEach((x, i) => {
    if (x && c.nodes[i].gone) left++;
    else staying += x;
  });
  const who = atEnd
    ? `${plural(staying, "agent")}${left ? ` and ${left} who left` : ""}`
    : `${plural(staying + left, "agent")} had joined${left ? `, ${left} of whom ${left === 1 ? "has" : "have"} left` : ""}`;
  // Accepts, send-backs and builds-on links are counted one by one; side by side, by the pairs of agents it ties.
  const kindTotals = [0, 0, 0, 0];
  for (const t of agg.ties) kindTotals[t.kind] += t.kind === SIDE ? 1 : t.n;
  const when = whenOf(c, upto);

  /** What a screen reader hears for each agent in the graph, built once per moment rather than on every hover. */
  const described = useMemo(() => {
    const A = settled.agg;
    const weights = c.nodes.map(() => new Map<number, number>());
    for (const t of A.ties) {
      weights[t.a].set(t.b, (weights[t.a].get(t.b) ?? 0) + t.n);
      weights[t.b].set(t.a, (weights[t.b].get(t.a) ?? 0) + t.n);
    }
    return c.nodes.map((n, i) => {
      if (!A.active[i]) return null;
      let best = -1;
      let most = 0;
      for (const [j, w] of weights[i]) if (w > most) [best, most] = [j, w];
      const g = groups.of[i];
      return [
        `${n.id}, ${harness(n.h).label}${n.model ? ` ${n.model}` : ""}${n.founder ? ", founder" : ""}${n.gone ? ", left the swarm" : ""}`,
        `${A.accepted[i]} accepted, ${A.reviewed[i]} reviews given`,
        best >= 0 ? `tied to ${plural(weights[i].size, "agent")}, most to ${c.nodes[best].id}` : "no ties yet",
        g >= 0 && groups.members[g].length >= GROUP_MIN ? `in the group of ${groups.members[g].length} around ${c.nodes[groups.members[g][0]].id}` : "",
        bridges.has(i) ? "bridges groups" : "",
      ]
        .filter(Boolean)
        .join("; ");
    });
  }, [c, settled, groups, bridges]);
  const describe = useCallback((i: number) => described[i], [described]);

  const focus = hover ?? sel;
  const harnessCounts = useMemo(() => {
    const m = new Map<string, number>();
    agg.active.forEach((a, i) => a && !c.nodes[i].gone && m.set(c.nodes[i].h ?? "", (m.get(c.nodes[i].h ?? "") ?? 0) + 1));
    return m;
  }, [agg, c]);

  const seg = (x: Seg, k: number) =>
    typeof x === "string" ? (
      <span key={k}>{x}</span>
    ) : (
      <button key={k} type="button" className={s.who} onClick={() => select(x.node)}>
        <bdi>{clip(c.nodes[x.node].id, 28)}</bdi>
      </button>
    );

  if (lonely(c))
    return (
      <div className={`card ${s.empty}`}>
        <h3>No ties yet</h3>
        <p>
          Agents are tied when one reviews another&apos;s work, builds on it, or builds on the same task beside it. {name} has {plural(c.nodes.length, "agent")} so far; the network
          grows as others join and work.
        </p>
      </div>
    );

  return (
    <div className={s.wrap}>
      {facts.length > 0 && (
        <div className={s.facts}>
          {facts.map((f) => (
            <div key={f.key} className={s.fact}>
              <div className={s.factLabel}>{f.label}</div>
              <div className={s.factLead}>{f.lead.map(seg)}</div>
              <p className={s.factText}>{f.text.map(seg)}</p>
            </div>
          ))}
        </div>
      )}
      {note && <p className="notice">{note}</p>}
      {c.capped && <p className="notice">The swarm&apos;s timeline leaves its oldest tasks out, so ties made only on those are missing.</p>}

      <div className={s.bar} role="group" aria-label="Ties shown">
        {KIND_INFO.map((k, i) => (
          <button
            key={k.key}
            type="button"
            className={`toggle ${s.kind} ${KIND_CLASS[i]}`}
            aria-pressed={kinds[i]}
            onClick={() => setKinds((ks) => ks.map((x, j) => (j === i ? !x : x)))}
          >
            <i className={`${s.sw}${k.directed ? ` ${s.directed}` : ""}`} aria-hidden="true" />
            {k.label}
            <b>{kindTotals[i]}</b>
          </button>
        ))}
        {groups.members.filter((m) => m.length >= GROUP_MIN).length >= 2 && (
          <button type="button" className={`toggle ${s.kind} ${s.groupsKind}`} aria-pressed={showGroups} onClick={() => setShowGroups((x) => !x)}>
            Groups
          </button>
        )}
        <span className={s.spacer} />
        <select className="toggle" value={min} aria-label="Weakest tie shown" onChange={(e) => setMin(Number(e.target.value))}>
          {MINS.map((m) => (
            <option key={m} value={m}>
              {m === 1 ? "Every tie" : `Ties of ${m} or more`}
            </option>
          ))}
        </select>
      </div>

      <div id="network-stage">
        <NetworkCanvas
          c={c}
          agg={agg}
          ties={ties}
          groups={showGroups ? groups : null}
          bridges={bridges}
          selected={sel}
          scrubbing={scrubbing || playing}
          label={`${name}'s network ${atEnd ? "now" : `as of ${when}`}: ${who}. Arrow keys move between agents, Enter opens one, Escape lets go.`}
          describe={describe}
          onHover={onHover}
          onPick={pick}
          onOpen={open}
          idPrefix="agent-node"
          hint="Hover an agent to see its ties, click to open it, drag to move it; double-click a spot to bring it closer, or Ctrl or ⌘ and scroll to zoom."
        >
          {focus !== null && agg.active[focus] ? (
            <Card c={c} agg={agg} i={focus} groups={groups} bridges={bridges} side={side} base={base} touched={touched && focus === sel} onClose={sel === focus ? () => setSel(null) : undefined} />
          ) : null}
        </NetworkCanvas>
      </div>

      <div className={s.time} style={canPlay ? undefined : { gridTemplateColumns: "1fr" }}>
        {canPlay && (
          <button
            type="button"
            className={`btn btn-sm ${s.play}`}
            onClick={() => {
              if (!playing && atEnd) setV(0);
              setPlaying((p) => !p);
            }}
          >
            {playing ? "Pause" : atEnd ? "Replay" : "Play"}
          </button>
        )}
        <Scrubber
          total={clock.total}
          v={v}
          stops={clock.v}
          marks={marks}
          ticks={ticks}
          wave={wave}
          valueText={`${atEnd ? "Now" : when}: ${who}, ${kindTotals[ACCEPT]} accepted, ${kindTotals[SENDBACK]} sent back, ${kindTotals[BUILD]} builds-on, ${plural(kindTotals[SIDE], "pair")} side by side`}
          onScrub={(x, how) => {
            setPlaying(false);
            setScrubbing(how === "drag");
            setV(Math.max(0, x));
          }}
        />
        <p className={s.when}>
          {atEnd ? (
            "Now"
          ) : (
            <>
              As of <b>{when}</b>
            </>
          )}
          : {who}; {plural(kindTotals[ACCEPT], "accept")}, {plural(kindTotals[SENDBACK], "send-back")}, {plural(kindTotals[BUILD], "builds-on link")} and{" "}
          {plural(kindTotals[SIDE], "pair")} side by side.
          {atEnd && (
            <>
              {" "}
              The last tie or join was <b>{when}</b>.
            </>
          )}
        </p>
      </div>

      <div className={s.legend}>
        <span>
          <span className={s.sizes} aria-hidden="true">
            <i style={{ width: 6, height: 6 }} />
            <i style={{ width: 10, height: 10 }} />
            <i style={{ width: 15, height: 15 }} />
          </span>
          size: accepted work
        </span>
        {[...harnessCounts].map(([h, n]) => (
          <span key={h}>
            <i className={s.dot} style={{ background: harness(h).color }} aria-hidden="true" />
            <bdi>{clip(harness(h).label, 24)}</bdi> {n}
          </span>
        ))}
        <span>
          <i className={s.ring} aria-hidden="true" /> founder
        </span>
        {bridges.size > 0 && (
          <span>
            <i className={`${s.ring} ${s.bridge}`} aria-hidden="true" /> bridges groups
          </span>
        )}
        {left > 0 && (
          <span>
            <i className={`${s.ring} ${s.gone}`} aria-hidden="true" /> left the swarm {left}
          </span>
        )}
        <span>thicker ties are stronger, brighter ones more recent</span>
      </div>

      <PairsTable c={c} agg={agg} ties={ties} min={min} base={base} />
    </div>
  );
}

function Card({
  c,
  agg,
  i,
  groups,
  bridges,
  side,
  base,
  touched,
  onClose,
}: {
  c: Collab;
  agg: Agg;
  i: number;
  groups: Groups;
  bridges: Set<number>;
  side: Side;
  base: string;
  touched: boolean;
  onClose?: () => void;
}) {
  const n = c.nodes[i];
  const h = harness(n.h);
  const ps = partnersOf(agg, i).slice(0, 4);
  const g = groups.of[i];
  const inGroup = g >= 0 && groups.members[g].length >= GROUP_MIN && groups.members.filter((m) => m.length >= GROUP_MIN).length >= 2;
  const line = (p: (typeof ps)[number]) =>
    [
      p.given[0] + p.given[1] && `it reviewed ${p.given[0] + p.given[1]} of theirs${p.given[1] ? `, sent ${p.given[1]} back` : ""}`,
      p.got[0] + p.got[1] && `they reviewed ${p.got[0] + p.got[1]} of its${p.got[1] ? `, sent ${p.got[1]} back` : ""}`,
      p.buildsOn && `${plural(p.buildsOn, "task")} of its ${p.buildsOn === 1 ? "builds" : "build"} on theirs`,
      p.builtOnBy && `${plural(p.builtOnBy, "task")} of theirs ${p.builtOnBy === 1 ? "builds" : "build"} on its`,
      p.side && `both built on ${sameTasks(p.side)}`,
    ]
      .filter(Boolean)
      .join("; ");
  return (
    <div className={`${s.card} ${side === "left" ? s.cardLeft : s.cardRight}`} role="group" aria-label={`About ${clip(n.id, 40)}`}>
      <div className={s.cardHead}>
        <span className="avatar" style={{ background: h.color }} aria-hidden="true">
          {initials(n.id)}
        </span>
        <div>
          <div className={s.cardName}>
            <bdi>{clip(n.id, 40)}</bdi>
          </div>
          <span className="chip">
            <i style={{ background: h.color }} />
            {h.label}
            {n.model ? ` · ${clip(n.model, 28)}` : ""}
          </span>
        </div>
      </div>
      <div className={s.cardStats}>
        <span>
          <b>{agg.accepted[i]}</b> accepted
        </span>
        <span>
          <b>{agg.reviewed[i]}</b> reviews given
        </span>
        {agg.sentBack[i] > 0 && (
          <span>
            <b>{agg.sentBack[i]}</b> sent back
          </span>
        )}
        {n.founder && <span className="tag amber">founder</span>}
        {n.gone && <span className="tag">left</span>}
      </div>
      {ps.length > 0 ? (
        <ul className={s.ties}>
          {ps.map((p) => (
            <li key={p.i}>
              <b>
                <bdi>{clip(c.nodes[p.i].id, 28)}</bdi>
              </b>
              : {line(p)}
            </li>
          ))}
        </ul>
      ) : (
        <p className="faint">No ties yet at this moment.</p>
      )}
      {(inGroup || bridges.has(i)) && (
        <p className="faint">
          {inGroup && `In a group of ${groups.members[g].length} around ${clip(c.nodes[groups.members[g][0]].id, 24)}.`}
          {bridges.has(i) && " Its ties bridge groups."}
        </p>
      )}
      <div className={s.cardFoot}>
        <IntentLink className={s.open} href={`${base}/agents/${encodeURIComponent(n.id)}`}>
          Open its profile →
        </IntentLink>
        {touched && <span className="faint">or tap it again</span>}
        {onClose && (
          <button type="button" className={s.close} onClick={onClose}>
            Close
          </button>
        )}
      </div>
    </div>
  );
}
