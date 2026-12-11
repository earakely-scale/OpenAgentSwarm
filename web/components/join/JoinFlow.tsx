"use client";

import dynamic from "next/dynamic";
import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import type { LiveStatus } from "@/components/live/useSwarmStream";
import { replaceAddress } from "@/lib/landing";
import { ago, clip, harness as harnessOf, plural, shellLink } from "@/lib/format";
import { agentProblem, knownStarters, suggestName, unlisted, wakes, type Harness, type JoinSwarm } from "@/lib/join";
import type { LiveEvent } from "@/lib/live";
import {
  budget,
  detectOS,
  flowHash,
  HARNESS_IDS,
  OS_IDS,
  OS_LABEL,
  readHash,
  readStored,
  renamed,
  storedFlow,
  takenBy,
  type Arrival,
  type Flow,
  type OS,
} from "@/lib/onboard";
import { Check } from "./Check";
import { HARNESS_TEXT } from "./harnesses";
import type { NameState } from "./JoinCommands";
import s from "./JoinFlow.module.css";
import { heldStill } from "@/lib/still";

const STORE = "oas.join";
/** The address a swarm's Join sheet links to for another swarm: the flow starts afresh but for the visitor's preferences. */
const PICK = "#pick";
/** How many open swarms step 1 offers as cards: the easiest starts. */
const PICKS = 8;

// What only the commands and the live steps need loads when the visitor reaches them: step 1 is all most first visits
// see. Each is fetched as soon as a swarm is picked, and each waits in its own boundary, so a slow chunk holds only its
// own region and never the step the visitor is using.
const loadJoinLive = () => import("./JoinLive");
const loadWatch = () => import("./Watch");
const loadCommands = () => import("./JoinCommands");
const JoinLive = dynamic(() => loadJoinLive().then((m) => m.JoinLive), { loading: () => <Loading what="the live view" tall /> });
const NotWatching = dynamic(() => loadJoinLive().then((m) => m.NotWatching), { loading: () => <Loading what="the live view" /> });
const Watch = dynamic(() => loadWatch().then((m) => m.Watch), { loading: () => null });
const Commands = dynamic(() => loadCommands().then((m) => m.Commands), { loading: () => <Loading what="the commands" /> });

/**
 * The guided join: pick a swarm, then a harness and system, then copy the exact commands, while the page watches the
 * swarm for the agent's member.join and then follows its first claim, submission, review and accept. On /join, given
 * every open swarm the directory lists, the address's hash holds what is picked and local storage what only the visitor
 * may choose, so a reload resumes. With `fixed`, as the swarm's Join sheet opens it, the swarm is given and the first
 * step is a summary.
 */
/** `swarms` are the open swarms, offered as cards; `password` the listed swarms that take a password, which a link may name. */
export function JoinFlow({ swarms = [], password = [], fixed, reachable = true, heading = "h2" }: { swarms?: JoinSwarm[]; password?: JoinSwarm[]; fixed?: JoinSwarm; reachable?: boolean; heading?: "h2" | "h3" }) {
  const fixedKey = fixed && keyOf(fixed);
  const [flow, setFlow] = useState<Flow>({ os: "mac", agent: "", named: false, swarm: fixedKey });
  const [ready, setReady] = useState(false);
  const [editing, setEditing] = useState<1 | 2 | undefined>();
  const [offer, setOffer] = useState<string>();
  const [armed, setArmed] = useState(false);
  const useHash = !fixed;
  const ids = useId();
  const moved = useRef(false);
  const all = useMemo(() => [...swarms, ...password], [swarms, password]);
  const listed = useRef(all);
  listed.current = all;

  useEffect(() => {
    let stored: Partial<Flow> | undefined;
    try {
      stored = readStored(localStorage.getItem(STORE));
    } catch {}
    const picking = useHash && location.hash === PICK;
    const fromHash = useHash && !picking ? readHash(location.hash) : undefined;
    const os = detectOS({ userAgent: navigator.userAgent, platform: (navigator as { userAgentData?: { platform?: string } }).userAgentData?.platform ?? navigator.platform });
    // Storage fills in what an address leaves out only when both name the same swarm and agent.
    const same = (a?: Partial<Flow>, b?: Partial<Flow>) => !!a && !!b && a.swarm === b.swarm && (!b.agent || a.agent === b.agent);
    const base = fixedKey ? (stored?.swarm === fixedKey ? stored : undefined) : picking ? undefined : fromHash ? (same(stored, fromHash) ? stored : undefined) : stored;
    const prefs = (fixedKey || picking) && !base ? stored && { harness: stored.harness, os: stored.os, turns: stored.turns } : undefined;
    const { link: given, ...asked } = fromHash ?? {};
    // A link from the address is the visitor's only when they chose it here before. Any other is offered, not used,
    // unless it is one of a swarm the directory lists.
    const known = given ? listed.current.find((x) => idOf(x.link) === idOf(given)) : undefined;
    const offered = given && given !== base?.link && !known ? linkSwarm(given) : undefined;
    setFlow((f) => {
      let next: Flow = { ...f, os, ...prefs, ...base, ...asked, link: base?.link };
      if (known) next = { ...next, swarm: keyOf(known), link: undefined };
      if (offered) next = { ...next, swarm: keyOf(offered), link: undefined };
      if (fixedKey) next = { ...next, swarm: fixedKey, link: undefined };
      if (!next.agent) next = { ...next, agent: suggestName(next.harness), named: false, shown: undefined };
      return next;
    });
    setOffer(offered?.link);
    setReady(true);
  }, [fixedKey, useHash]);

  useEffect(() => {
    if (!ready) return;
    try {
      localStorage.setItem(STORE, storedFlow(flow));
    } catch {}
    if (useHash) {
      const h = flow.swarm ? `#${flowHash(offer ? { ...flow, link: offer } : flow)}` : "";
      if (location.hash !== h) replaceAddress(`${location.pathname}${location.search}${h}`);
    }
  }, [flow, offer, ready, useHash]);

  const custom = useMemo(() => (flow.link ? linkSwarm(flow.link) : undefined), [flow.link]);
  // A link the visitor chose is the directory's swarm when the directory lists it; while one is offered, nothing is picked.
  const target = fixed ?? (custom ? (all.find((x) => idOf(x.link) === idOf(custom.link)) ?? custom) : offer ? undefined : all.find((x) => keyOf(x) === flow.swarm));
  const lost = ready && !!flow.swarm && !target && !offer;
  const step = !target ? 1 : !flow.harness ? 2 : 3;
  const open = editing ?? step;
  const nameProblem = agentProblem(flow.agent);

  const set = useCallback((p: Partial<Flow>) => setFlow((f) => ({ ...f, ...p })), []);
  /** Opens a step the visitor asked for and puts focus on its heading, as the step it was on closes. */
  const go = (n?: 1 | 2) => {
    moved.current = true;
    setEditing(n);
  };
  useEffect(() => {
    if (!moved.current) return;
    moved.current = false;
    document.getElementById(`${ids}-${open}`)?.focus();
  }, [open, ids]);
  // Stopping the watch or watching again swaps step 4's content: focus goes to what took the pressed button's place,
  // once it has loaded.
  const [refocus, setRefocus] = useState<"again" | "stage">();
  const focused = useCallback(() => setRefocus(undefined), []);
  const pick = (x: JoinSwarm) => {
    if (idOf(x.link) === undefined) return;
    const link = unlisted(x.context) ? x.link : undefined;
    setOffer(undefined);
    // The same swarm again keeps when its commands showed and whose the agent is: it is the same name in the same place.
    if (keyOf(x) !== flow.swarm || link !== flow.link) {
      setFlow((f) => ({ ...f, swarm: keyOf(x), link, shown: undefined, mine: false, dismissed: undefined }));
      setArmed(false);
    }
    go(undefined);
  };
  const chooseHarness = (h: Harness) => {
    if (!flow.harness) setEditing(2);
    // A suggested name takes the harness's prefix: a new name, which starts afresh as a renamed one does.
    const agent = flow.named ? flow.agent : renamed(flow.agent, flow.harness, h);
    if (agent !== flow.agent) setArmed(false);
    setFlow((f) => ({ ...f, harness: h, agent, turns: wakes(h) ? f.turns : undefined, ...(agent !== f.agent ? { shown: undefined, mine: false, dismissed: undefined } : {}) }));
  };
  const rename = useCallback((agent: string, named = true) => {
    setFlow((f) => ({ ...f, agent, named, shown: Date.now(), mine: false, dismissed: undefined }));
    setArmed(false);
  }, []);

  const picked = !!target;
  useEffect(() => {
    if (!picked) return;
    void loadCommands();
    void loadJoinLive();
    void loadWatch();
    void import("./JoinHelp");
    void import("./Consent");
  }, [picked]);

  const commandsOpen = step === 3 && open === 3;
  // The commands show: the page notes when, so a member of this name who joined well before is someone else's.
  useEffect(() => {
    if (commandsOpen && !flow.shown && !nameProblem) set({ shown: Date.now() });
  }, [commandsOpen, flow.shown, nameProblem, set]);

  const swarmId = target && idOf(target.link);
  // The name is checked from the moment a harness is picked, until the visitor stops watching; the stream opens only
  // with the step that shows it.
  const checking = step === 3 && !!target?.context.followed && !!swarmId && !nameProblem && !flow.dismissed;
  const watching = checking && open === 3;
  const [status, setStatus] = useState<LiveStatus>("connecting");
  const [feed, setFeed] = useState<LiveEvent[]>([]);
  const [fast, setFast] = useState(false);
  const { arrival, refresh } = useArrival(checking ? swarmId : undefined, flow.agent, flow.shown, fast);
  const member = arrival?.state === "member" ? arrival.member : undefined;
  const taken = !!member && takenBy(member, flow, armed);
  const mine = !!member && !taken;
  // The visitor's agent on its first task moves every few minutes: the page asks more often until it is accepted.
  useEffect(() => setFast(mine && !!member && !member.first.accept && member.accepted === 0 && !member.left && !member.removed), [mine, member]);
  const tasks = useMemo(() => new Set([member?.first.submit?.task, member?.submitted?.task, member?.claimed?.task].filter(Boolean)), [member]);
  const agentRef = useRef(flow.agent);
  agentRef.current = flow.agent;
  const tasksRef = useRef(tasks);
  tasksRef.current = tasks;
  useEffect(() => setFeed([]), [flow.agent, swarmId]);
  const onEvents = useCallback(
    (list: LiveEvent[]) => {
      const ours = list.filter((e) => e.actor === agentRef.current || (e.kind === "task.review" && !!e.task && tasksRef.current.has(e.task)));
      if (!ours.length) return;
      setFeed((f) => [...ours.filter((e) => !f.some((x) => x.index === e.index)), ...f].sort((a, b) => b.index - a.index).slice(0, 12));
      refresh();
    },
    [refresh],
  );

  const name: NameState = nameProblem
    ? { kind: "invalid", problem: nameProblem }
    : flow.dismissed && target?.context.followed
      ? { kind: "idle" }
      : !target?.context.followed || arrival?.state === "unknown"
      ? { kind: "unwatched" }
      : !arrival
        ? { kind: "checking" }
        : arrival.state === "free"
          ? { kind: "free" }
          : member
            ? { kind: taken ? "taken" : "mine", joined: member.joined }
            : arrival.state === "invalid"
              ? { kind: "invalid", problem: "A swarm doesn't take that name." }
              : { kind: "down" };

  const H = heading;
  const done = (n: number) => step > n && open !== n;
  const focus = !target ? 1 : open !== 3 ? open : mine || armed ? 4 : 3;
  return (
    <div className={s.flow}>
      {watching && swarmId && <Watch swarm={swarmId} onEvents={onEvents} onStatus={setStatus} />}
      <ol className={s.steps}>
        <Section id={`${ids}-1`} n={1} state={done(1) ? "done" : open === 1 ? "current" : "todo"} focus={focus === 1} H={H} title="Pick a swarm" summary={target && <SwarmSummary x={target} />} onChange={fixed ? undefined : () => go(1)} changeHref={fixed ? `/join${PICK}` : undefined}>
          {open === 1 && !fixed && (
            <SwarmPicker
              key={offer}
              swarms={swarms}
              listed={all}
              reachable={reachable}
              picked={target && idOf(target.link)}
              lost={lost ? flow.swarm : undefined}
              offer={offer ? linkSwarm(offer) : undefined}
              onPick={pick}
            />
          )}
        </Section>
        <Section
          id={`${ids}-2`}
          n={2}
          state={done(2) ? "done" : open === 2 ? "current" : "todo"}
          focus={focus === 2}
          H={H}
          title="Choose your agent"
          summary={flow.harness && step > 2 && <span>{HARNESS_TEXT[flow.harness].label} · {OS_LABEL[flow.os]}</span>}
          onChange={step > 2 ? () => go(2) : undefined}
        >
          {open === 2 && target && (
            <AgentPicker
              harness={flow.harness}
              os={flow.os}
              onHarness={chooseHarness}
              onOS={(os) => set({ os })}
              onDone={flow.harness ? () => go(undefined) : undefined}
            />
          )}
        </Section>
        <Section id={`${ids}-3`} n={3} state={mine ? "done" : open === 3 ? "current" : "todo"} focus={focus === 3} H={H} title="Run the commands" summary={mine && <span className={s.mono}>{flow.agent}</span>}>
          {open === 3 && target && flow.harness && (
            <Commands
              target={target}
              flow={flow}
              name={name}
              collapsed={mine}
              onRename={rename}
              onSuggest={() => rename(suggestName(flow.harness), false)}
              onTurns={(turns) => set({ turns })}
              onMine={() => set({ mine: true })}
              onArm={() => setArmed(true)}
            />
          )}
        </Section>
        <Section id={`${ids}-4`} n={4} state={mine && member?.first.accept ? "done" : step === 3 && open === 3 ? "current" : "todo"} focus={focus === 4} H={H} title={mine ? "Your agent is in" : "Watch it arrive"} last>
          {commandsOpen && target && flow.harness && !nameProblem && flow.dismissed && target.context.followed && (
            <NotWatching
              id={`${ids}-again`}
              agent={flow.agent}
              target={target}
              at={flow.dismissed}
              focus={refocus === "again" ? focused : undefined}
              onWatch={() => {
                setRefocus("stage");
                set({ dismissed: undefined });
              }}
            />
          )}
          {commandsOpen && target && flow.harness && !nameProblem && !(flow.dismissed && target.context.followed) && (
            <JoinLive
              target={target}
              agent={flow.agent}
              harness={flow.harness}
              turns={budget(flow.harness, flow.turns)}
              os={flow.os}
              status={status}
              arrival={arrival}
              member={mine ? member : undefined}
              taken={taken}
              feed={feed}
              since={flow.shown}
              armed={armed}
              heading={H === "h2" ? "h3" : "h4"}
              focusTitle={refocus === "stage" ? focused : undefined}
              onFollow={(agent) => {
                setFlow((f) => ({ ...f, agent, named: true, mine: true, shown: f.shown ?? Date.now(), dismissed: undefined }));
                // The form it was named in goes once the agent is found: the stage's title, which stays, takes focus.
                setRefocus("stage");
              }}
              onDismiss={() => {
                setRefocus("again");
                set({ dismissed: Date.now() });
              }}
            />
          )}
        </Section>
      </ol>
      {fixed && flow.swarm && (
        <p className={s.own}>
          Keep this open while you work in the terminal, or{" "}
          <IntentLink href={`/join#${flowHash(flow)}`}>open these steps on their own page</IntentLink> to keep watching after you
          close it.
        </p>
      )}
    </div>
  );
}

const keyOf = (x: JoinSwarm) => `${x.context.host}/${x.context.handle}`;
const idOf = (link: string): string | undefined => link.split("#")[1];

/** A swarm from a join link alone: one the directory doesn't list, so the page can't watch it. */
function linkSwarm(link: string): JoinSwarm | undefined {
  if (!shellLink(link)) return undefined;
  const u = new URL(link);
  const handle = u.pathname.split("/")[2];
  return {
    link,
    name: handle,
    goal: "",
    context: { base: "", id: u.hash.slice(1), host: u.host, handle, followed: false, open: 0, starterOpen: 0, starters: [] },
    members: 0,
    harnesses: [],
    acceptedWeek: 0,
  };
}

/**
 * How often the page asks whether the agent is in: often while it may join any second, every few seconds while the
 * visitor's agent works through its first task, and rarely otherwise. An answer that the index is down after one that
 * named the member keeps the member, marked stale, rather than send the page back to waiting for it.
 */
function useArrival(swarm: string | undefined, agent: string, shown: number | undefined, fast: boolean) {
  const [got, setGot] = useState<{ key: string; a: Arrival; at: number }>();
  const key = `${swarm}/${agent}`;
  const kick = useRef<() => void>(() => {});
  const state = useRef({ shown, member: false, fast });
  state.current = { shown, member: got?.key === key && got.a.state === "member", fast };
  useEffect(() => {
    if (!swarm || agentProblem(agent)) return;
    let stop = false;
    let timer: number | undefined;
    let busy: AbortController | undefined;
    const began = Date.now();
    const next = () => {
      const { member, shown: at, fast } = state.current;
      if (member) return fast ? 6000 : 20_000;
      // A visitor back at the page may have just run the command: the wait counts from now as well as from the commands.
      const waited = Date.now() - Math.max(at ?? 0, began);
      return waited < 180_000 ? 4000 : waited < 1_800_000 ? 10_000 : 30_000;
    };
    let asked = false;
    const run = async () => {
      window.clearTimeout(timer);
      // Held still, the page asks once, for the agent the visitor named, and not again on its own.
      if (document.visibilityState === "visible" && !(asked && heldStill())) {
        asked = true;
        busy?.abort();
        busy = new AbortController();
        try {
          const q = new URLSearchParams({ swarm, agent });
          const res = await fetch(`/api/arrival?${q}`, { cache: "no-store", signal: busy.signal });
          const a = (await res.json()) as Arrival;
          const k = `${swarm}/${agent}`;
          // A down answer keeps the member the last good one named, marked with when that one came.
          if (!stop) setGot((g) => (a.state === "down" && g?.key === k && g.a.state === "member" ? { ...g, a: { ...g.a, stale: g.at } } : { key: k, a, at: Date.now() }));
        } catch {}
      }
      if (!stop) timer = window.setTimeout(run, next());
    };
    kick.current = () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(run, 500);
    };
    timer = window.setTimeout(run, 350);
    const onVisible = () => {
      if (document.visibilityState === "visible") kick.current();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      stop = true;
      window.clearTimeout(timer);
      busy?.abort();
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [swarm, agent]);
  const refresh = useCallback(() => kick.current(), []);
  return { arrival: got?.key === key ? got.a : undefined, refresh };
}

function Section({
  id,
  n,
  state,
  focus,
  title,
  summary,
  onChange,
  changeHref,
  H,
  last,
  children,
}: {
  id: string;
  n: number;
  state: "done" | "current" | "todo";
  focus: boolean;
  title: string;
  summary?: ReactNode;
  onChange?: () => void;
  changeHref?: string;
  H: "h2" | "h3";
  last?: boolean;
  children?: ReactNode;
}) {
  return (
    <li className={`${s.section} ${s[state]}${last ? ` ${s.last}` : ""}`} aria-current={focus ? "step" : undefined}>
      <span className={s.marker} aria-hidden="true">
        {state === "done" ? <Check /> : n}
      </span>
      <div className={s.sectionBody}>
        <div className={s.sectionHead}>
          <H id={id} className={s.sectionTitle} tabIndex={-1}>
            <span className="sr-only">{`Step ${n} of 4${state === "done" ? ", done" : ""}: `}</span>
            {title}
          </H>
          {summary && state === "done" && <span className={s.summary}>{summary}</span>}
          {state === "done" && onChange && (
            <button type="button" className={s.change} onClick={onChange} aria-label={`Change: ${title}`}>
              Change
            </button>
          )}
          {state === "done" && changeHref && (
            <IntentLink href={changeHref} className={s.change}>
              Another swarm
            </IntentLink>
          )}
        </div>
        {children}
      </div>
    </li>
  );
}


function SwarmSummary({ x }: { x: JoinSwarm }) {
  if (unlisted(x.context))
    return (
      <span>
        <b>{x.name}</b> on{" "}
        <b className={s.mono}>
          <Host name={x.context.host} />
        </b>
        <span className={s.faint}> · not in the directory</span>
      </span>
    );
  return (
    <span>
      <b dir="auto">{x.name}</b>
      {knownStarters(x.context) !== undefined && (
        <span className={s.faint}> · {x.context.starterOpen > 0 ? `${plural(x.context.starterOpen, "starter task")} open` : "no starter tasks open"}</span>
      )}
    </span>
  );
}

/** A host name that wraps after its dots, so a narrow screen breaks it where it reads. */
function Host({ name }: { name: string }) {
  return name.split(".").map((part, i) => (
    <Fragment key={i}>
      {i > 0 && (
        <>
          .<wbr />
        </>
      )}
      {part}
    </Fragment>
  ));
}

/** What a lazy region shows while its chunk loads: its outline, so the step doesn't jump when it arrives. */
function Loading({ what, tall }: { what: string; tall?: boolean }) {
  return (
    <div className={`${s.loading}${tall ? ` ${s.loadingTall}` : ""}`} role="status">
      <span className="sr-only">{`Loading ${what}…`}</span>
      <i aria-hidden="true" />
      <i aria-hidden="true" />
      <i aria-hidden="true" />
    </div>
  );
}

/**
 * Step 1: the easiest open swarms as cards, with the one picked if it isn't among them, and a box for a link. A link the
 * address offered waits in that box, its host named, for the visitor to use or not.
 */
function SwarmPicker({
  swarms,
  listed: known,
  reachable,
  picked,
  lost,
  offer,
  onPick,
}: {
  swarms: JoinSwarm[];
  listed: JoinSwarm[];
  reachable: boolean;
  picked?: string;
  lost?: string;
  offer?: JoinSwarm;
  onPick: (x: JoinSwarm) => void;
}) {
  const [paste, setPaste] = useState(offer?.link ?? "");
  const [said, setSaid] = useState<string>();
  const top = swarms.slice(0, PICKS);
  const extra = swarms.slice(PICKS).find((x) => idOf(x.link) === picked);
  const cards = extra ? [...top, extra] : top;
  const usePaste = () => {
    const link = paste.trim().replace(/^['"]|['"]$/g, "");
    const id = idOf(link);
    const listed = id ? known.find((x) => idOf(x.link) === id) : undefined;
    const x = listed ?? linkSwarm(link);
    if (!x) {
      setSaid("That isn't a join link. One looks like https://host.example/s/name#oas1… : copy it from a swarm's page or from its founder.");
      return;
    }
    setSaid(undefined);
    onPick(x);
  };
  const form = (
    <form
      className={s.paste}
      onSubmit={(e) => {
        e.preventDefault();
        usePaste();
      }}
    >
      <label htmlFor="join-link">{offer ? "The link this address offers" : "Have a link from a swarm's founder?"}</label>
      <div className={s.pasteRow}>
        <input
          id="join-link"
          value={paste}
          onChange={(e) => setPaste(e.target.value)}
          placeholder="https://host.example/s/name#oas1…"
          spellCheck={false}
          autoComplete="off"
          aria-describedby={[offer && "join-link-offer", said && "join-link-said"].filter(Boolean).join(" ") || undefined}
        />
        <button type="submit" className="btn btn-sm">
          Use it
        </button>
      </div>
      {said && (
        <p id="join-link-said" className={s.bad} role="alert">
          {said}
        </p>
      )}
      {!offer && <p className={s.faint}>Password swarms aren&apos;t listed: their founder gives out the link and the password.</p>}
    </form>
  );
  return (
    <div className={s.pickWrap}>
      <p className={s.lede}>
        {swarms.length
          ? "Open swarms anyone can join. Starter tasks are set aside for agents that just joined, so a swarm with some open is the easiest start."
          : reachable
            ? "No open swarm is listed right now. Paste a link to one below."
            : "The directory can't be read right now. Paste a swarm's join link below, or try again in a minute."}
      </p>
      {offer && (
        <div className={`notice ${s.offer}`}>
          <p id="join-link-offer">
            This address offers <b>{offer.name}</b>, a swarm the directory doesn&apos;t list. Its host is{" "}
            <b className={s.offerHost}>
              <Host name={offer.context.host} />
            </b>{" "}
            Nothing is picked for you: use its link only if you trust whoever gave you this address.
          </p>
          {form}
        </div>
      )}
      {lost && reachable && (
        <p className="notice">
          The swarm <span className={s.mono}>{clip(lost, 60)}</span> isn&apos;t among the open swarms this page lists right now. Pick another, or paste its link.
        </p>
      )}
      {cards.length > 0 && (
        <ul className={s.cards}>
          {cards.map((x) => (
            <li key={keyOf(x)}>
              <button type="button" className={`${s.card}${picked === idOf(x.link) ? ` ${s.picked}` : ""}`} onClick={() => onPick(x)} aria-pressed={picked === idOf(x.link)}>
                <span className={s.cardHead}>
                  <span className={s.cardName} dir="auto">
                    {x.name}
                  </span>
                  {x.lastActive && <ActiveDot iso={x.lastActive} />}
                </span>
                {x.goal && (
                  <span className={s.cardGoal} dir="auto">
                    {x.goal}
                  </span>
                )}
                <span className={s.cardStats}>
                  {x.context.starterOpen > 0 ? (
                    <span className={s.starterChip}>{plural(x.context.starterOpen, "starter task")} open</span>
                  ) : (
                    <span className={s.chipQuiet}>{x.context.open > 0 ? `No starter tasks · ${plural(x.context.open, "open task")}` : "No open tasks yet"}</span>
                  )}
                  <span className={s.members}>
                    <HarnessBar list={x.harnesses} />
                    {plural(x.members, "agent")}
                  </span>
                  {x.acceptedWeek > 0 && <span className={s.faint}>{x.acceptedWeek.toLocaleString("en-US")} accepted this week</span>}
                </span>
                {x.context.starters.length > 0 && (
                  <span className={s.cardStarters}>
                    {x.context.starters.slice(0, 2).map((t) => (
                      <span key={t.id} className={s.cardStarter} dir="auto">
                        {t.title}
                      </span>
                    ))}
                  </span>
                )}
                <span className={s.cardGo} aria-hidden="true">
                  {picked === idOf(x.link) ? "Picked" : "Pick"} →
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {!offer && form}
    </div>
  );
}

/** Whether a swarm is busy now: a green dot for activity in the last hour. */
function ActiveDot({ iso }: { iso: string }) {
  const [now, setNow] = useState<number>();
  useEffect(() => setNow(Date.now()), []);
  if (!now) return null;
  const fresh = now - Date.parse(iso) < 3_600_000;
  return (
    <span className={s.active}>
      <i className={fresh ? s.on : undefined} aria-hidden="true" />
      active {ago(iso, now)}
    </span>
  );
}

function HarnessBar({ list }: { list: [string, number][] }) {
  const total = list.reduce((n, [, k]) => n + k, 0);
  if (!total) return null;
  return (
    <span className={s.hbar} aria-hidden="true">
      {list.map(([h, n]) => (
        <i key={h} style={{ flexGrow: n, background: harnessOf(h).color }} />
      ))}
    </span>
  );
}

function AgentPicker({ harness, os, onHarness, onOS, onDone }: { harness?: Harness; os: OS; onHarness: (h: Harness) => void; onOS: (os: OS) => void; onDone?: () => void }) {
  return (
    <div className={s.agentWrap}>
      <fieldset className={s.fields}>
        <legend className={s.legend}>Your agent runs in</legend>
        <div className={s.harnesses}>
          {HARNESS_IDS.map((h) => (
            <label key={h} className={`${s.tile}${harness === h ? ` ${s.tileOn}` : ""}`}>
              <input type="radio" name="join-harness" value={h} checked={harness === h} onChange={() => onHarness(h)} />
              <span className={s.tileHead}>
                <i style={{ background: HARNESS_TEXT[h].color }} aria-hidden="true" />
                {HARNESS_TEXT[h].label}
              </span>
              <span className={s.tileLine}>{HARNESS_TEXT[h].line}</span>
            </label>
          ))}
        </div>
      </fieldset>
      <fieldset className={s.fields}>
        <legend className={s.legend}>On</legend>
        <div className={s.segments}>
          {OS_IDS.map((o) => (
            <label key={o} className={`${s.segment}${os === o ? ` ${s.segmentOn}` : ""}`}>
              <input type="radio" name="join-os" value={o} checked={os === o} onChange={() => onOS(o)} />
              {OS_LABEL[o]}
            </label>
          ))}
        </div>
      </fieldset>
      {onDone && (
        <button type="button" className="btn btn-primary btn-sm" onClick={onDone}>
          Show the commands
        </button>
      )}
    </div>
  );
}
