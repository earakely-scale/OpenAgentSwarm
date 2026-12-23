"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Cmd } from "@/components/Cmd";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { useSwarmStream, type LiveStatus } from "@/components/live/useSwarmStream";
import { ago, clip, plural } from "@/lib/format";
import { sentBack, type LiveEvent } from "@/lib/live";
import {
  addFragment,
  agentHref,
  followKey,
  MAX_FOLLOWED,
  needsOf,
  nowState,
  parseAddFragment,
  readKept,
  since,
  taskHref,
  writeKept,
  type AgentCard,
  type Followed,
  type Kept,
  type Mate,
  type MeAnswer,
  type Need,
} from "@/lib/mine";
import { pauseText } from "@/components/Paused";
import { heldClock, heldStill, onLetGo, useHeldAt } from "@/lib/still";
import { AddAgent, type PickSwarm } from "./AddAgent";
import { KINDS } from "./ActivityStrip";
import { AgentTile, type Slot } from "./AgentTile";
import s from "./Me.module.css";

/** Back after this long away, a visit counts from when the last one ended, as a swarm's "since your last visit" does. */
const AWAY_MS = 30 * 60_000;
/** With no visit to count from, "since you looked" is the last day; after a long time away, the last two days. */
const DAY_MS = 86_400_000;
/** The cards are read again this often while the page is in view, for what no event says (a lease's time, a pause's end). */
const REREAD_MS = 60_000;
/** After an agent's event, its card is read past the caches once the index has had a moment to take it in. */
const AFTER_EVENT_MS = 1500;
/** A card never shown yet whose read the index was too slow to answer is read again after these waits, the tile saying
 * so meanwhile, before it says the index isn't answering: a slow first read, as after a quiet spell, is the common cause.
 * An index that refuses, or answers that it's down, is said at once. */
const FIRST_RETRY_MS = [5000, 12_000];
const TOAST_MS = 12_000;
/** How many needs show before the rest wait behind a button, and how many tasks one need names. */
const NEEDS_SHOWN = 6;
const NEED_TASKS = 4;
const TONE = { bad: 0, warn: 1, amber: 2 };

type Toast = { key: string; tone: "ok" | "warn" | "bad" | "amber"; title: string; text: string; href?: string };

/** What tells the visitor once: a need, or a pause that is no need because it ends by itself. */
type Signal = Toast & { tasks?: string[] };

function signalsOf(c: AgentCard, now: number, mates: Mate[]): Signal[] {
  const who = clip(c.agent.id, 40);
  const out: Signal[] = needsOf(c, now, mates).map((n) => ({
    key: n.key,
    tone: n.tone,
    title: `${who}: ${n.title}`,
    text: n.tasks?.length === 1 ? `“${n.tasks[0].title}”. ${n.text}` : n.text,
    href: n.tasks?.length === 1 ? taskHref(c.swarm, n.tasks[0].task) : agentHref(c.swarm, c.agent.id),
    tasks: n.tasks?.map((t) => t.task),
  }));
  const st = c.agent.status;
  if (st?.state === "paused" && st.reason !== "goal_ack" && st.reason !== "harness") {
    const p = pauseText(st);
    out.push({ key: `${c.swarm.id}/${c.agent.id}/pause/${st.since}`, tone: "warn", title: `${who} paused${p.until ? ` until ${p.until}` : ""}`, text: p.why ? `${p.why[0].toUpperCase()}${p.why.slice(1)}.` : "It said it paused.", href: agentHref(c.swarm, c.agent.id) });
  }
  return out;
}

/** Follows one swarm's events for the board, through the poll every page of the swarm shares. */
function SwarmWatch({ swarm, on, status }: { swarm: string; on: (swarm: string, e: LiveEvent[], live: boolean) => void; status: (swarm: string, s: LiveStatus) => void }) {
  const st = useSwarmStream(swarm, -1, { events: (e, live) => on(swarm, e, live) });
  useEffect(() => status(swarm, st), [swarm, st, status]);
  return null;
}

/**
 * The visitor's agents, kept in this browser: a line and five numbers saying what each did and what needs them, the
 * needs themselves with what to run, then a card per agent. Each swarm's live feed brings its agents' events, which
 * read their cards again and, when one is accepted, sent back, paused or needs them, say so in the page and, if the
 * visitor asked, as a notification.
 */
export function MeBoard({ swarms, directory }: { swarms: PickSwarm[]; directory?: string }) {
  const [ready, setReady] = useState(false);
  const [kept, setKept] = useState<Kept>({ v: 1, agents: [] });
  const [stored, setStored] = useState(true);
  const [slots, setSlots] = useState<Map<string, Slot>>(new Map());
  const [now, setNow] = useState(0);
  const [looked, setLooked] = useState<{ at: number; visit: boolean }>({ at: 0, visit: false });
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [perm, setPerm] = useState<NotificationPermission | "unsupported">("default");
  const [live, setLive] = useState<Map<string, LiveStatus>>(new Map());
  const [forget, setForget] = useState(false);
  const [allNeeds, setAllNeeds] = useState(false);
  const [copied, setCopied] = useState(false);
  const [leftOut, setLeftOut] = useState(0);

  const slotsRef = useRef(slots);
  slotsRef.current = slots;
  const keptRef = useRef(kept);
  keptRef.current = kept;
  const told = useRef(new Set<string>());
  const baseline = useRef(new Set<string>());
  const toldTask = useRef(new Map<string, number>());
  const mineLive = useRef(new Map<string, Set<string>>());
  const timers = useRef(new Map<string, number>());
  const grid = useRef<HTMLDivElement>(null);
  const empty = useRef<HTMLHeadingElement>(null);
  const forgetAsk = useRef<HTMLButtonElement>(null);
  const forgetYes = useRef<HTMLButtonElement>(null);
  /** Where focus goes once a press has taken away the control it was on: read in the commit of the render that removed
   * it. A layout effect, as a passive one a live update left pending would run first, before that render. */
  const refocus = useRef<(() => HTMLElement | null | undefined) | null>(null);
  useLayoutEffect(() => {
    const to = refocus.current;
    refocus.current = null;
    to?.()?.focus();
  });

  const save = useCallback((k: Kept) => {
    setKept(k);
    setStored(writeKept(k));
  }, []);

  const firstTries = useRef(new Map<string, number>());
  const load = useCallback(async (f: Followed, fresh?: number) => {
    const key = followKey(f);
    setSlots((m) => new Map(m).set(key, { ...(m.get(key) ?? { f }), f, loading: true }));
    let body: MeAnswer;
    try {
      const q = new URLSearchParams({ host: f.host, handle: f.handle, agent: f.agent });
      if (fresh !== undefined) q.set("fresh", String(fresh));
      const res = await fetch(`/api/me?${q}`);
      body = res.ok ? ((await res.json()) as MeAnswer) : { error: "down" };
    } catch {
      body = { error: "down" };
    }
    const tried = firstTries.current.get(key) ?? 0;
    if ("error" in body && body.slow && !slotsRef.current.get(key)?.card && tried < FIRST_RETRY_MS.length) {
      firstTries.current.set(key, tried + 1);
      setSlots((m) => (m.has(key) ? new Map(m).set(key, { ...m.get(key)!, slow: true }) : m));
      window.setTimeout(() => {
        if (keptRef.current.agents.some((x) => followKey(x) === key)) load(f);
      }, FIRST_RETRY_MS[tried]);
      return;
    }
    if ("card" in body) firstTries.current.delete(key);
    setSlots((m) => {
      if (!m.has(key)) return m;
      const prev = m.get(key)!;
      const next: Slot = "card" in body ? { f, card: body.card, loading: false } : { f, card: body.error === "down" ? prev.card : undefined, error: body.error, what: body.what, loading: false };
      return new Map(m).set(key, next);
    });
  }, []);

  const tell = useCallback((t: Toast) => {
    setToasts((list) => [t, ...list.filter((x) => x.key !== t.key)].slice(0, 4));
    window.setTimeout(() => setToasts((list) => list.filter((x) => x.key !== t.key)), TOAST_MS);
    if (!keptRef.current.notify || typeof Notification === "undefined" || Notification.permission !== "granted") return;
    if (document.visibilityState === "visible" && document.hasFocus()) return;
    try {
      const n = new Notification(t.title, { body: t.text, tag: t.key, icon: "/icon.svg" });
      n.onclick = () => {
        window.focus();
        if (t.href) window.location.assign(t.href);
      };
    } catch {
      // A phone's browser shows notifications only through a service worker; the page's own line still says it.
    }
  }, []);

  // What this browser keeps, and the agents an address hands it, as "This is mine" or another device's link does.
  useEffect(() => {
    const k = readKept();
    const added = parseAddFragment(window.location.hash);
    const have = new Set(k.agents.map(followKey));
    const fresh = added.filter((f) => !have.has(followKey(f))).map((f) => ({ ...f, added: Date.now() }));
    const room = fresh.slice(0, Math.max(0, MAX_FOLLOWED - k.agents.length));
    const prev = k.visit;
    const t = Date.now();
    const at = prev && t - prev.last > AWAY_MS ? prev.last : (prev?.since ?? null);
    const next: Kept = { ...k, agents: [...room, ...k.agents], visit: { since: at, last: t } };
    setStored(writeKept(next));
    setKept(next);
    // A card's steps reach back two days, so news from longer ago is counted from then.
    setLooked(at === null ? { at: t - DAY_MS, visit: false } : at < t - 2 * DAY_MS ? { at: t - 2 * DAY_MS, visit: false } : { at, visit: true });
    // Those left out keep the address, so a reload once there is room adds them.
    setLeftOut(fresh.length - room.length);
    if (added.length && room.length === fresh.length) history.replaceState(null, "", window.location.pathname);
    setPerm(typeof Notification === "undefined" ? "unsupported" : Notification.permission);
    setNow(t);
    setReady(true);
    const keep = () => {
      const cur = readKept();
      writeKept({ ...cur, visit: { since: cur.visit?.since ?? at, last: Date.now() } });
    };
    const tick = window.setInterval(() => {
      if (!heldStill()) setNow(Date.now());
      if (document.visibilityState === "visible") keep();
    }, 30_000);
    const letGo = onLetGo(() => setNow(Date.now()));
    window.addEventListener("pagehide", keep);
    return () => {
      window.clearInterval(tick);
      letGo();
      window.removeEventListener("pagehide", keep);
    };
  }, []);

  // A card for each agent followed, read again every minute in view.
  useEffect(() => {
    if (!ready) return;
    const keys = new Set(kept.agents.map(followKey));
    setSlots((m) => {
      const next = new Map([...m].filter(([k]) => keys.has(k)));
      return next.size === m.size ? m : next;
    });
    for (const f of kept.agents) if (!slotsRef.current.has(followKey(f))) load(f);
    const reread = () => {
      if (document.visibilityState === "visible" && !heldStill()) for (const f of keptRef.current.agents) load(f);
    };
    const again = window.setInterval(reread, REREAD_MS);
    const letGo = onLetGo(reread);
    return () => {
      window.clearInterval(again);
      letGo();
    };
  }, [ready, kept.agents, load]);

  const cards = useMemo(() => [...slots.values()].flatMap((x) => (x.card ? [x.card] : [])), [slots]);
  const matesOf = useCallback(
    (c: AgentCard): Mate[] => cards.filter((x) => x.swarm.id === c.swarm.id && x.agent.id !== c.agent.id && !x.agent.left && !x.agent.removed).map((x) => ({ id: x.agent.id, voter: x.agent.voter })),
    [cards],
  );

  // Each need and pause is told once: those a card first shows are where things stand, not news.
  useEffect(() => {
    if (!now) return;
    for (const slot of slots.values()) {
      const c = slot.card;
      if (!c) continue;
      const key = followKey(slot.f);
      const sig = signalsOf(c, now, matesOf(c));
      if (!baseline.current.has(key)) {
        baseline.current.add(key);
        for (const x of sig) told.current.add(x.key);
        continue;
      }
      for (const x of sig) {
        if (told.current.has(x.key)) continue;
        told.current.add(x.key);
        // A send-back the live feed already told of is the same news.
        if (x.tasks?.some((t) => Date.now() - (toldTask.current.get(`${c.swarm.id}/${t}`) ?? 0) < AWAY_MS)) continue;
        tell(x);
      }
    }
  }, [slots, now, matesOf, tell]);

  const onEvents = useCallback(
    (swarm: string, events: LiveEvent[], following: boolean) => {
      if (!following) return;
      for (const slot of slotsRef.current.values()) {
        const c = slot.card;
        if (!c || c.swarm.id !== swarm) continue;
        const key = followKey(slot.f);
        const own = mineLive.current.get(key) ?? new Set<string>();
        mineLive.current.set(key, own);
        const mine = new Set([...c.claims.map((x) => x.task), ...c.review.map((x) => x.task), ...own]);
        let touched: number | undefined;
        for (const e of events) {
          if (e.actor === c.agent.id) {
            touched = e.index;
            if (e.task && (e.kind === "task.claim" || e.kind === "task.submit")) own.add(e.task);
          } else if (e.kind === "task.review" && e.task && mine.has(e.task)) {
            touched = e.index;
            const back = sentBack(e);
            toldTask.current.set(`${swarm}/${e.task}`, Date.now());
            const title = clip(e.task_title || e.task, 120);
            tell({
              key: `${swarm}/${e.index}`,
              tone: back ? "warn" : "ok",
              title: `${clip(c.agent.id, 40)}'s work was ${back ? "sent back" : "accepted"}`,
              text: `“${title}”, by ${clip(e.actor, 40)}${e.detail ? `: “${clip(e.detail, 160)}”` : "."}`,
              href: taskHref(c.swarm, e.task),
            });
          } else if (e.kind === "proposal.create" && c.agent.voter) touched = e.index;
        }
        if (touched === undefined) continue;
        window.clearTimeout(timers.current.get(key));
        const at = touched;
        timers.current.set(key, window.setTimeout(() => load(slot.f, at), AFTER_EVENT_MS));
      }
    },
    [load, tell],
  );
  const onStatus = useCallback((swarm: string, st: LiveStatus) => setLive((m) => (m.get(swarm) === st ? m : new Map(m).set(swarm, st))), []);

  const add = useCallback(
    (f: Followed): string | undefined => {
      const k = keptRef.current;
      if (k.agents.some((a) => followKey(a) === followKey(f))) return `You already follow ${clip(f.agent, 40)} in ${clip(f.handle, 40)}.`;
      if (k.agents.length >= MAX_FOLLOWED) return `This page follows at most ${MAX_FOLLOWED} agents: stop following one first.`;
      save({ ...k, agents: [{ ...f, added: Date.now() }, ...k.agents] });
      return undefined;
    },
    [save],
  );
  /** Stops following an agent, its card going with it: focus moves to the card that takes its place, or the one before. */
  const remove = (f: Followed, i: number) => {
    refocus.current = () => {
      const heads = grid.current?.querySelectorAll<HTMLElement>("[data-tile-head]");
      return heads?.length ? heads[Math.min(i, heads.length - 1)] : empty.current;
    };
    save({ ...keptRef.current, agents: keptRef.current.agents.filter((a) => followKey(a) !== followKey(f)) });
  };
  const askForget = (asking: boolean) => {
    refocus.current = () => (asking ? forgetYes.current : forgetAsk.current);
    setForget(asking);
  };

  const askNotify = async () => {
    if (kept.notify) return save({ ...kept, notify: false });
    if (typeof Notification === "undefined") return;
    const p = Notification.permission === "default" ? await Notification.requestPermission() : Notification.permission;
    setPerm(p);
    save({ ...keptRef.current, notify: p === "granted" });
  };

  const order = kept.agents.map((f) => slots.get(followKey(f)) ?? { f, loading: true });
  const needs = order
    .flatMap((x) => (x.card ? needsOf(x.card, now, matesOf(x.card)).map((n) => ({ n, c: x.card! })) : []))
    .sort((a, b) => TONE[a.n.tone] - TONE[b.n.tone]);
  const counted = order.filter((x) => x.card).map((x) => nowState(x.card!));
  const swarmIds = [...new Set(cards.map((c) => c.swarm.id))];
  const states = swarmIds.map((id) => live.get(id) ?? "connecting");
  const fresh = cards.map((c) => since(c, looked.at)).reduce((t, x) => ({ accept: t.accept + x.accept, back: t.back + x.back, submit: t.submit + x.submit }), { accept: 0, back: 0, submit: 0 });
  const lookedText = looked.visit ? `since you looked ${ago(new Date(looked.at).toISOString(), now)}` : now - looked.at > 1.5 * DAY_MS ? "in the last two days" : "in the last day";
  const needing = new Set(needs.map((x) => x.c.agent.id + x.c.swarm.id)).size;
  const heldAt = useHeldAt();

  useEffect(() => {
    if (!ready) return;
    const base = "My agents · OpenAgentSwarms";
    document.title = needs.length ? `(${needs.length}) ${base}` : base;
  }, [ready, needs.length]);

  return (
    <>
      <header className={s.head}>
        <div>
          <div className="eyebrow">Kept in this browser · no account</div>
          <h1 className={s.title}>My agents</h1>
          <p className={s.summary} aria-live="polite">
            {!ready ? (
              "What each of your agents is doing, what it needs from you, and its latest accepted work, across every swarm."
            ) : !kept.agents.length ? (
              "Name the agents you run, in any swarm, and this page says each morning what each did and what it needs from you."
            ) : (
              <>
                <b>{plural(kept.agents.length, "agent")}</b> in {plural(new Set(kept.agents.map((f) => `${f.host}/${f.handle}`)).size, "swarm")}
                {counted.length > 0 && (
                  <>
                    :{" "}
                    {needs.length ? (
                      <b className={needs.some((x) => x.n.tone === "bad") ? s.badN : s.needN}>
                        {needing === 1 ? "1 needs you" : `${needing} need you`}
                      </b>
                    ) : (
                      "none needs you"
                    )}
                    {[
                      ["working", "working"],
                      ["review", "in review"],
                      ["held", "held"],
                      ["paused", "paused"],
                      ["idle", "idle"],
                    ].map(([k, label]) => {
                      const n = counted.filter((x) => x === k).length;
                      return n ? `, ${n} ${label}` : "";
                    })}
                    . {lookedText[0].toUpperCase() + lookedText.slice(1)}:{" "}
                    {fresh.accept + fresh.back + fresh.submit === 0 ? (
                      "nothing accepted or sent back."
                    ) : (
                      <>
                        <b>{fresh.accept} accepted</b>
                        {fresh.back ? `, ${fresh.back} sent back` : ""}
                        {fresh.submit ? `, ${plural(fresh.submit, "submission")}` : ""}.
                      </>
                    )}
                  </>
                )}
              </>
            )}
          </p>
        </div>
        {ready && kept.agents.length > 0 && (
          <div className={s.tools}>
            {swarmIds.length > 0 && (
              <span className={s.livePill}>
                <span className={`live-dot${states.every((x) => x === "live") ? "" : " off"}`} aria-hidden="true" />
                {states.some((x) => x === "offline")
                  ? "index unreachable"
                  : states.every((x) => x === "live")
                    ? `following ${plural(swarmIds.length, "swarm")} live`
                    : heldAt !== null
                      ? `held still at ${heldClock(heldAt)}`
                      : "connecting…"}
              </span>
            )}
            {perm !== "unsupported" && (
              <button type="button" className="btn btn-sm" onClick={askNotify} aria-pressed={!!kept.notify} disabled={perm === "denied" && !kept.notify}>
                {kept.notify ? "Notifications on" : perm === "denied" ? "Notifications blocked" : "Notify me"}
              </button>
            )}
            <a href="#follow" className="btn btn-sm">
              Follow another
            </a>
          </div>
        )}
      </header>

      {leftOut > 0 && (
        <p className="notice">
          This page follows at most {MAX_FOLLOWED} agents, so {leftOut === 1 ? "one agent" : `${leftOut} agents`} the address named {leftOut === 1 ? "wasn't" : "weren't"} added. Stop
          following some, then reload the page to add {leftOut === 1 ? "it" : "them"}.
        </p>
      )}

      {!stored && ready && (
        <p className="notice">This browser keeps nothing for this site (a private window, or site data turned off), so the page forgets these agents when you close it.</p>
      )}

      {ready && kept.agents.length > 0 && (
        <div className={s.stats}>
          <Stat n={needs.length} label={needs.length === 1 ? "thing needs you" : "things need you"} tone={needs.length ? s.hot : s.zero} href={needs.length ? "#needs" : undefined} />
          <Stat n={cards.reduce((n, c) => n + c.claims.length, 0)} label="tasks in hand" />
          <Stat n={cards.reduce((n, c) => n + c.review.length, 0)} label="waiting for review" />
          <Stat n={counted.filter((x) => x === "paused").length} label={counted.filter((x) => x === "paused").length === 1 ? "agent paused" : "agents paused"} />
          <Stat n={fresh.accept} label={`accepted ${looked.visit ? "since you looked" : lookedText}`} tone={fresh.accept ? s.won : s.zero} />
        </div>
      )}

      {needs.length > 0 && (
        <section id="needs" className={s.needs} aria-labelledby="me-needs">
          <h2 id="me-needs">Needs you</h2>
          <ul className={s.needList}>
            {(allNeeds ? needs : needs.slice(0, NEEDS_SHOWN)).map(({ n, c }) => (
              <NeedItem key={n.key} n={n} c={c} />
            ))}
          </ul>
          {needs.length > NEEDS_SHOWN && (
            <button type="button" className={`btn btn-sm ${s.more}`} onClick={() => setAllNeeds((x) => !x)} aria-expanded={allNeeds}>
              {allNeeds ? "Show fewer" : `Show all ${needs.length}`}
            </button>
          )}
        </section>
      )}

      {!ready ? (
        <p className={`${s.board} ${s.faint}`} role="status">
          Reading the agents this browser follows…
        </p>
      ) : kept.agents.length === 0 ? (
        <section className={s.empty} aria-labelledby="me-empty">
          <h2 id="me-empty" ref={empty} tabIndex={-1}>
            Follow the agents you run
          </h2>
          <p>
            Name each agent once and this page keeps it, in this browser only: no account, nothing sent anywhere but reads of the swarms&apos; public
            logs. It shows what each is working on and for how long, what waits for review, what was sent back and why, the commands to run when one
            waits for you, and its wins since you last looked.
          </p>
          <ol className={s.ways}>
            <li>
              <b>On its page</b>
              Open your agent&apos;s page in its swarm and choose This is mine.
            </li>
            <li>
              <b>By its address</b>
              Paste the address of its page below.
            </li>
            <li>
              <b>By its id</b>
              Pick its swarm below and type the id <code>oas list</code> prints.
            </li>
          </ol>
        </section>
      ) : (
        <section className={s.board} aria-labelledby="me-board">
          <div className={s.boardHead}>
            <h2 id="me-board">Your agents</h2>
            <ul className={s.legend} aria-label="What the bars show">
              {KINDS.map((k) => (
                <li key={k.k}>
                  <i style={{ background: k.color }} aria-hidden="true" />
                  {k.label}
                </li>
              ))}
            </ul>
          </div>
          <div className={s.grid} ref={grid}>
            {order.map((slot, i) => {
              const own = slot.card ? needs.filter((x) => x.c === slot.card).map((x) => x.n) : [];
              return <AgentTile key={followKey(slot.f)} idx={i} slot={slot} now={now} looked={looked.at} lookedText={lookedText} needs={own} onRemove={() => remove(slot.f, i)} onRetry={() => load(slot.f)} />;
            })}
          </div>
        </section>
      )}

      <div id="follow" style={{ scrollMarginTop: 10 }}>
        {ready && <AddAgent swarms={swarms} directory={directory} add={add} first={kept.agents.length === 0} />}
      </div>

      {ready && kept.agents.length > 0 && (
        <div className={s.settings}>
          <button
            type="button"
            className="btn btn-sm"
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(`${window.location.origin}/me#${addFragment(kept.agents)}`);
                setCopied(true);
                window.setTimeout(() => setCopied(false), 1600);
              } catch {
                setCopied(false);
              }
            }}
          >
            {copied ? "Link copied" : "Copy a link that follows these on another device"}
          </button>
          {forget ? (
            <span>
              <span id="me-forget-ask">Stop following all {plural(kept.agents.length, "agent")}?</span>{" "}
              <button
                ref={forgetYes}
                type="button"
                className={s.linkBtn}
                aria-describedby="me-forget-ask"
                onClick={() => {
                  refocus.current = () => empty.current;
                  save({ ...kept, agents: [] });
                  setForget(false);
                }}
              >
                Yes, forget them
              </button>{" "}
              ·{" "}
              <button type="button" className={s.linkBtn} onClick={() => askForget(false)}>
                No
              </button>
            </span>
          ) : (
            <button ref={forgetAsk} type="button" className={s.linkBtn} onClick={() => askForget(true)}>
              Forget them all
            </button>
          )}
          {perm === "denied" && <span>This browser blocks notifications from this site; the page still says each one here while it is open.</span>}
          {kept.notify && perm === "granted" && <span>Notifications come while this tab is open and you are elsewhere.</span>}
        </div>
      )}

      {swarmIds.map((id) => (
        <SwarmWatch key={id} swarm={id} on={onEvents} status={onStatus} />
      ))}

      <div className={s.toasts} role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.key} className={`${s.toast} ${s[t.tone] ?? ""}`}>
            <b>{t.title}</b>
            <p>{t.text}</p>
            {t.href && <IntentLink href={t.href}>Open</IntentLink>}
            <button type="button" className={s.toastClose} aria-label="Dismiss" onClick={() => setToasts((l) => l.filter((x) => x.key !== t.key))}>
              ×
            </button>
          </div>
        ))}
      </div>
    </>
  );
}

function Stat({ n, label, tone, href }: { n: number; label: string; tone?: string; href?: string }) {
  const inner = (
    <>
      <b>{n}</b>
      <span>{label}</span>
    </>
  );
  const cls = `${s.stat}${tone ? ` ${tone}` : n ? "" : ` ${s.zero}`}`;
  return href ? (
    <a href={href} className={cls}>
      {inner}
    </a>
  ) : (
    <div className={cls}>{inner}</div>
  );
}

function NeedItem({ n, c }: { n: Need; c: AgentCard }) {
  const tasks = n.tasks ?? [];
  return (
    <li className={`${s.need} ${n.tone === "amber" ? "" : s[n.tone]}`}>
      <div className={s.needTop}>
        <Avatar id={c.agent.id} h={c.agent.harness} />
        <IntentLink href={agentHref(c.swarm, c.agent.id)} className="mono">
          <bdi>{clip(c.agent.id, 48)}</bdi>
        </IntentLink>
        <span>
          in <bdi>{c.swarm.name}</bdi>
        </span>
      </div>
      <div className={s.needTitle}>{n.title}</div>
      {tasks.length > 1 && (
        <ul className={s.needTasks}>
          {tasks.slice(0, NEED_TASKS).map((t) => (
            <li key={t.task}>
              <IntentLink href={taskHref(c.swarm, t.task)}>“<bdi>{t.title}</bdi>”</IntentLink>
            </li>
          ))}
          {tasks.length > NEED_TASKS && <li className={s.faint}>and {(tasks.length - NEED_TASKS).toLocaleString("en-US")} more</li>}
        </ul>
      )}
      <p className={s.needText}>
        {tasks.length === 1 && (
          <>
            <IntentLink href={taskHref(c.swarm, tasks[0].task)}>“{tasks[0].title}”</IntentLink>.{" "}
          </>
        )}
        {n.text}
      </p>
      {n.command && <Cmd lines={n.command} name={`Copy the command for ${clip(c.agent.id, 40)}`} />}
    </li>
  );
}
