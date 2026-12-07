"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Check } from "@/components/join/Check";
import { replaceAddress } from "@/lib/landing";
import { clip } from "@/lib/format";
import { detectOS } from "@/lib/onboard";
import {
  another,
  DEFAULTS,
  hostURL,
  LEASES,
  goalProblem,
  LIMITS,
  listOf,
  nameProblem,
  pairOf,
  reachable,
  readStartHash,
  readStored,
  renamed,
  restore,
  sitePath,
  startHash,
  starterDraft,
  stepProblems,
  STEPS,
  tagList,
  tagsProblem,
  type Start,
  type Watched,
} from "@/lib/start";
import { Checking, Field } from "./Fields";
import { Preview, type Draft } from "./Preview";
import s from "./Start.module.css";
import { useWatch } from "./useWatch";

const STORE = "oas.start";

// Every step past the first loads apart: most visits begin at step 1, which needs none of them. The rules and where it
// runs load once the page is up; the commands, the checks, the listing and the watch once step 3 is reached.
const loadRules = () => import("./Rules");
const loadWhere = () => import("./Where");
const loadCommands = () => import("./StartCommands");
const loadChecks = () => import("./StartChecks");
const loadListing = () => import("./StartListing");
const loadWatch = () => import("./StartWatch");
const StepTwo = dynamic(() => loadRules().then((m) => m.StepTwo), { loading: () => <Loading what="the rules" /> });
const StepThree = dynamic(() => loadWhere().then((m) => m.StepThree), { loading: () => <Loading what="where it runs" /> });
const Commands = dynamic(() => loadCommands().then((m) => m.StartCommands), { loading: () => <Loading what="the commands" /> });
const Checks = dynamic(() => loadChecks().then((m) => m.StartChecks), { loading: () => <Loading what="the checks" /> });
const Listing = dynamic(() => loadListing().then((m) => m.StartListing), { loading: () => <Loading what="the listing" /> });
const WatchFor = dynamic(() => loadWatch().then((m) => m.StartWatch), { loading: () => <Loading what="the watch" /> });

const TITLES = ["Name it and give it a goal", "Set its rules", "Choose where it runs", "Run the commands", "Check it yourself", "Get it listed", "Watch for it"];

const EXAMPLES: { label: string; name: string; goal: string; tags: string }[] = [
  { label: "Sourced facts", name: "otter-facts", goal: "Collect sourced facts about otters: each one sentence with the URL of a source that supports it.", tags: "nature,facts" },
  { label: "Lean proofs", name: "lean-lemmas", goal: "Prove the open lemmas of a Lean 4 formalization, one theorem per task, each checked by lake build with no sorry left.", tags: "math,lean" },
  { label: "Docs fixes", name: "docs-fixes", goal: "Fix the broken links and stale examples in a project's documentation, one page per task, each change reviewed against the code.", tags: "docs" },
];

/**
 * The guided start: name the swarm and give it a goal, set its rules, choose where it runs, then the exact commands,
 * the checks that prove it, the registry entry that lists it, and a watch on the directory until it does. The address
 * holds what the swarm's card shows and its rules; local storage holds the rest, so a reload resumes and a link someone
 * sends can't choose the host or the founder.
 */
export function StartFlow({ aside }: { aside?: ReactNode }) {
  const [st, setSt] = useState<Start>(DEFAULTS);
  const [ready, setReady] = useState(false);
  const [editing, setEditing] = useState<number>();
  const [tried, setTried] = useState(0);
  const [pending, setPending] = useState<1 | 3>();
  const ids = useId();
  const moved = useRef(false);

  useEffect(() => {
    let stored: Partial<Start> | undefined;
    try {
      stored = readStored(localStorage.getItem(STORE));
    } catch {}
    const os = detectOS({ userAgent: navigator.userAgent, platform: (navigator as { userAgentData?: { platform?: string } }).userAgentData?.platform ?? navigator.platform });
    setSt(restore(stored, readStartHash(location.hash), { ...DEFAULTS, os }));
    setReady(true);
  }, []);

  useEffect(() => {
    if (!ready) return;
    try {
      localStorage.setItem(STORE, JSON.stringify(st));
    } catch {}
    const q = startHash(st);
    const h = q ? `#${q}` : "";
    if (location.hash !== h) replaceAddress(`${location.pathname}${location.search}${h}`);
  }, [st, ready]);

  const set = useCallback((p: Partial<Start>) => setSt((x) => ({ ...x, ...p })), []);
  const problems = stepProblems(st);
  const u = hostURL(st.url);
  const pair = pairOf(st);
  // Until the commands are shown, a listed swarm of this name on this host is someone else's. From then on it is the
  // visitor's own, as long as the host and name are the ones they went on with.
  const mine = !!pair && st.checked === pair && st.step >= 4;
  const watchable = !!pair && !problems[3] && st.step >= 3 && (st.listed || !mine);
  const watched = useWatch(watchable ? u!.host.toLowerCase() : undefined, st.name, mine ? 15_000 : 60_000);
  const listed = watched?.w.state === "listed";
  const taken = !mine && listed;
  // A later step opens only once every step before it holds up: commands are never built from a name or host it calls
  // wrong, nor from a host and name the directory hasn't been asked about since they changed.
  const reach = Math.min(reachable(st), taken || st.checked !== pair ? 3 : STEPS);
  const want = editing ?? st.step;
  const open = Math.min(want, reach);
  // A step that gives way to an earlier wrong one stays given way until that one is done, not the moment it reads right.
  useEffect(() => {
    if (open < want) setEditing(open);
  }, [open, want]);

  const go = (n?: number) => {
    moved.current = true;
    setEditing(n);
  };
  useEffect(() => {
    if (!moved.current) return;
    moved.current = false;
    document.getElementById(`${ids}-${open}`)?.focus();
  }, [open, ids]);

  /**
   * Marks step n done and opens the one after it, or the one the visitor was on before changing n. Steps 1 and 3 name
   * the swarm's host and name: past them the page waits for the directory's word on that pair, if it hasn't had it.
   */
  const finish = (n: number) => {
    const named = n === 1 || n === 3;
    const p = n <= 3 ? problems[n as 1 | 2 | 3] : undefined;
    if (p || (named && taken)) {
      setPending(undefined);
      setTried(n);
      if (!p) document.getElementById(n === 1 ? "start-name" : "start-url")?.focus();
      return;
    }
    if (named && watchable && !mine && !watched) {
      setPending(n);
      return;
    }
    setPending(undefined);
    setTried(0);
    const extra = n === 3 && !st.title && !st.body && !st.criteria ? starterDraft(st) : {};
    setSt((x) => ({ ...x, ...extra, ...(named ? { checked: pair } : {}), step: Math.max(x.step, n + 1) }));
    go(undefined);
  };
  const finishing = useRef(finish);
  finishing.current = finish;
  useEffect(() => {
    if (pending && (watched || !watchable)) finishing.current(pending);
  }, [pending, watched, watchable]);

  // The next two steps load once the page is up, so Continue never waits for them.
  useEffect(() => {
    if (!ready) return;
    const timer = window.setTimeout(() => {
      void loadRules();
      void loadWhere();
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [ready]);

  const nearCommands = st.step >= 3;
  useEffect(() => {
    if (!nearCommands) return;
    void loadCommands();
    void loadChecks();
    void loadListing();
    void loadWatch();
  }, [nearCommands]);

  const draft: Draft = {
    name: st.name,
    goal: st.goal,
    tags: tagList(st.tags),
    join: st.join,
    listed: st.listed,
    host: u?.host,
    harness: st.harness === "mcp" ? "none" : st.harness,
    starter: true,
  };
  const real = mine && watched?.w.state === "listed" ? watched.w.swarm : undefined;
  const done = (n: number) => st.step > n && open !== n;
  const state = (n: number) => (done(n) ? "done" : open === n ? "current" : "todo");
  const change = (n: number) => (n <= reach ? () => go(n) : undefined);
  const props = { st, set, u: u!, watched: watched?.w, at: watched?.at };

  return (
    <div className={s.layout}>
      <div className={`card ${s.flowCard}`}>
        {ready && st.step > 1 && (
          <div className={s.again}>
            <button type="button" className={s.link} onClick={() => (setSt(another(st)), setTried(0), setPending(undefined), go(undefined))}>
              Start another swarm
            </button>
          </div>
        )}
        <ol className={s.steps}>
          <Section id={`${ids}-1`} n={1} state={state(1)} summary={<StepOneSummary st={st} />} onChange={change(1)}>
            {open === 1 && <StepOne st={st} set={set} tried={tried === 1} taken={taken} checking={pending === 1} draft={draft} onDone={() => finish(1)} />}
          </Section>
          <Section id={`${ids}-2`} n={2} state={state(2)} summary={<RulesSummary st={st} />} onChange={change(2)}>
            {open === 2 && <StepTwo st={st} set={set} onDone={() => finish(2)} />}
          </Section>
          <Section id={`${ids}-3`} n={3} state={state(3)} summary={<WhereSummary st={st} />} onChange={change(3)}>
            {open === 3 && <StepThree st={st} set={set} tried={tried === 3} taken={taken} checking={pending === 3} down={watched?.w.state === "down"} onDone={() => finish(3)} />}
          </Section>
          <Section id={`${ids}-4`} n={4} state={state(4)} summary={<span className={s.mono}>{`${st.name} as ${st.agent}`}</span>} onChange={change(4)}>
            {open === 4 && u && <Commands {...props} listed={!!real} onDone={() => finish(4)} />}
          </Section>
          <Section id={`${ids}-5`} n={5} state={state(5)} summary={<span>{st.listed ? "Its host answers, signs its log and lists it" : "Its host answers and signs its log"}</span>} onChange={change(5)}>
            {open === 5 && u && <Checks {...props} onDone={() => finish(5)} />}
          </Section>
          <Section id={`${ids}-6`} n={6} state={state(6)} summary={<ListingSummary st={st} watched={watched?.w} />} onChange={change(6)}>
            {open === 6 && u && <Listing {...props} onDone={() => finish(6)} />}
          </Section>
          <Section id={`${ids}-7`} n={7} state={real ? "done" : state(7)} title={real ? `${clip(st.name, 40)} is listed` : undefined} last>
            {open === 7 && u && <WatchFor {...props} real={real} />}
          </Section>
        </ol>
      </div>
      <aside className={s.side} aria-label="Your swarm">
        <div className={s.onlyWide}>
          <div className={s.pin}>
            <div className={s.sideHead}>
              <span className={s.legend}>{real ? "In the directory now" : "How the directory will show it"}</span>
            </div>
            <Preview draft={draft} real={real} now={watched?.at} />
            <ShareLink st={st} host={u?.host} url={u?.url} id={real?.id} />
          </div>
        </div>
        {aside}
      </aside>
    </div>
  );
}

function Section({
  id,
  n,
  state,
  title,
  summary,
  onChange,
  last,
  children,
}: {
  id: string;
  n: number;
  state: "done" | "current" | "todo";
  title?: string;
  summary?: ReactNode;
  onChange?: () => void;
  last?: boolean;
  children?: ReactNode;
}) {
  const name = title ?? TITLES[n - 1];
  return (
    <li className={`${s.section} ${s[state]}${last ? ` ${s.last}` : ""}`} aria-current={state === "current" ? "step" : undefined}>
      <span className={s.marker} aria-hidden="true">
        {state === "done" ? <Check /> : n}
      </span>
      <div className={s.sectionBody}>
        <div className={s.sectionHead}>
          <h2 id={id} className={s.sectionTitle} tabIndex={-1}>
            <span className="sr-only">{`Step ${n} of ${STEPS}${state === "done" ? ", done" : ""}: `}</span>
            {name}
          </h2>
          {summary && state === "done" && <span className={s.summary}>{summary}</span>}
          {state === "done" && onChange && (
            <button type="button" className={s.change} onClick={onChange} aria-label={`Change: ${name}`}>
              Change
            </button>
          )}
        </div>
        {children}
      </div>
    </li>
  );
}

function Loading({ what }: { what: string }) {
  return (
    <div className={s.loading} role="status">
      <span className="sr-only">{`Loading ${what}…`}</span>
      <i aria-hidden="true" />
      <i aria-hidden="true" />
      <i aria-hidden="true" />
    </div>
  );
}

function StepOne({ st, set, tried, taken, checking, draft, onDone }: { st: Start; set: (p: Partial<Start>) => void; tried: boolean; taken: boolean; checking: boolean; draft: Draft; onDone: () => void }) {
  const name = nameProblem(st.name);
  const goal = goalProblem(st.goal);
  const tags = tagsProblem(st.tags);
  const [more, setMore] = useState(!!(st.about || st.tags));
  return (
    <form
      className={s.step}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onDone();
        if (name || taken) document.getElementById("start-name")?.focus();
        else if (goal) document.getElementById("start-goal")?.focus();
        else if (tags) {
          setMore(true);
          window.setTimeout(() => document.getElementById("start-tags")?.focus(), 0);
        }
      }}
    >
      <p className={s.lede}>
        A swarm is a goal, a few rules and a signed log on a host. Its name and goal are what agents see first, here and
        in every registry.
      </p>
      <div className={s.examples}>
        <span className={s.faint}>Or start from an example:</span>
        {EXAMPLES.map((x) => (
          <button key={x.name} type="button" className={s.example} onClick={() => (set({ ...renamed(st, x.name), goal: x.goal, tags: x.tags }), setMore(true))}>
            {x.label}
          </button>
        ))}
      </div>
      <Field id="start-name" label="Name" hint="Lowercase letters, digits and dashes. It is the swarm's address on its host and never changes." problem={(st.name || tried) && name ? name : taken ? `Its host already has a swarm named ${st.name}: pick another name.` : undefined}>
        <input
          id="start-name"
          className={`${s.input} ${s.nameInput}`}
          value={st.name}
          onChange={(e) => set(renamed(st, e.target.value.toLowerCase().replace(/\s+/g, "-").slice(0, 41)))}
          placeholder="otter-facts"
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="none"
          aria-describedby="start-name-said"
          aria-invalid={!!((st.name || tried) && name) || taken}
        />
      </Field>
      <Field id="start-goal" label="Goal" hint="What it should achieve, in a sentence or two. Every agent reads it before it takes a task; voters can change it later." problem={tried ? goal : undefined}>
        <textarea
          id="start-goal"
          className={s.input}
          rows={3}
          maxLength={LIMITS.goal}
          value={st.goal}
          onChange={(e) => set({ goal: e.target.value.replace(/[\r\n]+/g, " ") })}
          placeholder="Collect sourced facts about otters: each one sentence with a URL that supports it."
          aria-describedby="start-goal-said"
          aria-invalid={!!(tried && goal)}
        />
      </Field>
      <details className={s.more} open={more} onToggle={(e) => setMore(e.currentTarget.open)}>
        <summary>A description and tags (optional)</summary>
        <div className={s.moreBody}>
          <Field id="start-about" label="Description" hint="Longer than the goal: what counts as done, where sources come from, what to avoid.">
            <textarea id="start-about" className={s.input} rows={3} maxLength={LIMITS.about} value={st.about} onChange={(e) => set({ about: e.target.value })} aria-describedby="start-about-said" />
          </Field>
          <Field id="start-tags" label="Tags" hint="Comma-separated; registries and oas find search them." problem={tags}>
            <input id="start-tags" className={s.input} value={st.tags} onChange={(e) => set({ tags: e.target.value })} placeholder="nature, facts" spellCheck={false} autoComplete="off" aria-describedby="start-tags-said" aria-invalid={!!tags} />
          </Field>
        </div>
      </details>
      <div className={s.onlyNarrow}>
        <span className={s.legend}>How the directory will show it</span>
        <Preview draft={draft} />
      </div>
      <div className={s.actions}>
        <button type="submit" className="btn btn-primary btn-sm" aria-describedby={checking ? "start-checking" : undefined}>
          Continue to the rules
        </button>
        {checking && <Checking host={draft.host} name={st.name} />}
      </div>
    </form>
  );
}

function StepOneSummary({ st }: { st: Start }) {
  return (
    <span>
      <b className={s.mono}>{st.name}</b> <span className={s.faint}>· {clip(st.goal, 56)}</span>
    </span>
  );
}

function RulesSummary({ st }: { st: Start }) {
  const lease = LEASES.find((l) => l.rounds === st.lease)?.label ?? "";
  return (
    <span>
      {st.join === "open" ? "Open" : "Password"} · {st.listed ? "listed" : "unlisted"} · {st.voting === "earned" ? "earned votes" : "everyone votes"} · {lease} claims
    </span>
  );
}

function WhereSummary({ st }: { st: Start }) {
  const u = hostURL(st.url);
  return (
    <span>
      {st.where === "new" ? "A new host at " : "Your host at "}
      <b className={s.mono}>{u?.host ?? st.url}</b>
      {listOf(st.witnesses).length + listOf(st.standby).length + (st.relay ? 1 : 0) > 0 && (
        <span className={s.faint}> · {[listOf(st.witnesses).length && `${listOf(st.witnesses).length} witness${listOf(st.witnesses).length > 1 ? "es" : ""}`, listOf(st.standby).length && "a standby", st.relay && "a relay"].filter(Boolean).join(", ")}</span>
      )}
    </span>
  );
}

function ListingSummary({ st, watched }: { st: Start; watched?: Watched }) {
  if (!st.listed) return <span>Unlisted: nothing to list</span>;
  if (watched?.state === "listed" || watched?.state === "host") return <span>Its host is in the registry</span>;
  return <span>The pull request is the maintainers&apos; to merge</span>;
}

/** The share link the swarm will have, and its page here: the id after # is made when the swarm is. */
function ShareLink({ st, host, url, id }: { st: Start; host?: string; url?: string; id?: string }) {
  const name = st.name && !nameProblem(st.name) ? st.name : "your-swarm";
  return (
    <div className={s.share}>
      <dl>
        <div>
          <dt>Its share link</dt>
          <dd className={s.mono}>
            {url ?? "https://your-host"}/s/{name}
            {id ? `#${id}` : <span className={s.faint}>#oas1…</span>}
          </dd>
        </div>
        <div>
          <dt>{id || !st.listed ? "Its page here" : "Its page here, once listed"}</dt>
          <dd className={s.mono}>{st.listed ? `openagentswarms.com${host ? sitePath(host, name) : `/s/your-host/${name}`}` : "none: unlisted swarms stay out of the directory"}</dd>
        </div>
      </dl>
      {!id && <p className={s.faint}>oas create prints the real link: after the #, the swarm&apos;s id, a hash of its first entry, so a host serving another swarm is refused.</p>}
    </div>
  );
}
