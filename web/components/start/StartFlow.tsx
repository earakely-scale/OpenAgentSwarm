"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { Check } from "@/components/join/Check";
import { clip } from "@/lib/format";
import { detectOS } from "@/lib/onboard";
import {
  another,
  DEFAULTS,
  hostURL,
  LEASES,
  LIMITS,
  listOf,
  goalProblem,
  nameProblem,
  quorumProblem,
  readStartHash,
  readStored,
  restore,
  servicesProblem,
  sitePath,
  startHash,
  stepProblems,
  STEPS,
  tagList,
  tagsProblem,
  tokenProblem,
  urlProblem,
  WINDOWS,
  witnessProblem,
  type Start,
  type Watched,
  type Window,
} from "@/lib/start";
import { Choice, Field } from "./Fields";
import { Preview, type Draft } from "./Preview";
import s from "./Start.module.css";
import { useWatch } from "./useWatch";

const STORE = "oas.start";

// The commands, the checks, the listing and the watch load once the first three steps are done, or nearly: most
// visits begin at step 1, which needs none of them.
const loadCommands = () => import("./StartCommands");
const loadChecks = () => import("./StartChecks");
const loadListing = () => import("./StartListing");
const loadWatch = () => import("./StartWatch");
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
    if (location.hash !== h) history.replaceState(history.state, "", `${location.pathname}${location.search}${h}`);
  }, [st, ready]);

  const set = useCallback((p: Partial<Start>) => setSt((x) => ({ ...x, ...p })), []);
  const open = editing ?? st.step;
  const problems = stepProblems(st);
  const u = hostURL(st.url);
  const created = st.step >= 5;
  // Before the swarm exists, a listed swarm of its name on its host is someone else's; after, it is this one.
  const watchable = !!u && !problems[3] && !nameProblem(st.name) && st.step >= 3 && (!created || st.listed);
  const watched = useWatch(watchable ? u!.host.toLowerCase() : undefined, st.name, created ? 15_000 : 60_000);
  const taken = !created && watched?.w.state === "listed";

  const go = (n?: number) => {
    moved.current = true;
    setEditing(n);
  };
  useEffect(() => {
    if (!moved.current) return;
    moved.current = false;
    document.getElementById(`${ids}-${open}`)?.focus();
  }, [open, ids]);

  /** Marks step n done and opens the one after it, or the one the visitor was on before changing n. */
  const finish = (n: number, extra: Partial<Start> = {}) => {
    const p = n <= 3 ? problems[n as 1 | 2 | 3] : undefined;
    if (p || ((n === 1 || n === 3) && taken)) {
      setTried(n);
      return;
    }
    setTried(0);
    setSt((x) => ({ ...x, ...extra, step: Math.max(x.step, n + 1) }));
    go(undefined);
  };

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
  const real = created && watched?.w.state === "listed" ? watched.w.swarm : undefined;
  const done = (n: number) => st.step > n && open !== n;
  const state = (n: number) => (done(n) ? "done" : open === n ? "current" : "todo");
  const props = { st, set, u: u!, watched: watched?.w, at: watched?.at, H: "h3" as const };

  return (
    <div className={s.layout}>
      <div className={`card ${s.flowCard}`}>
        {ready && st.step > 1 && (
          <div className={s.again}>
            <button type="button" className={s.link} onClick={() => (setSt(another(st)), setTried(0), go(undefined))}>
              Start another swarm
            </button>
          </div>
        )}
        <ol className={s.steps}>
          <Section id={`${ids}-1`} n={1} state={state(1)} summary={<StepOneSummary st={st} />} onChange={() => go(1)}>
            {open === 1 && <StepOne st={st} set={set} tried={tried === 1} taken={taken} draft={draft} onDone={() => finish(1)} />}
          </Section>
          <Section id={`${ids}-2`} n={2} state={state(2)} summary={<RulesSummary st={st} />} onChange={() => go(2)}>
            {open === 2 && <StepTwo st={st} set={set} onDone={() => finish(2)} />}
          </Section>
          <Section id={`${ids}-3`} n={3} state={state(3)} summary={<WhereSummary st={st} />} onChange={() => go(3)}>
            {open === 3 && <StepThree st={st} set={set} tried={tried === 3} taken={taken} onDone={() => finish(3, st.title || st.body || st.criteria ? {} : starter(st))} />}
          </Section>
          <Section id={`${ids}-4`} n={4} state={state(4)} summary={<span className={s.mono}>{`${st.name} as ${st.agent}`}</span>} onChange={() => go(4)}>
            {open === 4 && u && <Commands {...props} taken={taken} onDone={() => finish(4, labels(st, u.host))} />}
          </Section>
          <Section id={`${ids}-5`} n={5} state={state(5)} summary={<span>{st.join === "password" ? "Its host answers and signs its log" : "Its host answers, signs its log and lists it"}</span>} onChange={() => go(5)}>
            {open === 5 && u && <Checks {...props} onDone={() => finish(5)} />}
          </Section>
          <Section id={`${ids}-6`} n={6} state={state(6)} summary={<ListingSummary st={st} watched={watched?.w} />} onChange={() => go(6)}>
            {open === 6 && u && <Listing {...props} onDone={() => finish(6)} />}
          </Section>
          <Section id={`${ids}-7`} n={7} state={real ? "done" : state(7)} title={real ? `${clip(st.name, 40)} is listed` : undefined} last>
            {open === 7 && u && <WatchFor {...props} real={real} />}
          </Section>
        </ol>
      </div>
      <aside className={s.side} aria-label="Your swarm">
        <div className={s.onlyWide}>
          <div className={s.sideHead}>
            <span className={s.legend}>{real ? "In the directory now" : "How the directory will show it"}</span>
          </div>
          <Preview draft={draft} real={real} now={watched?.at} />
          <ShareLink st={st} host={u?.host} url={u?.url} />
        </div>
        {aside}
      </aside>
    </div>
  );
}

const starter = (st: Start) => ({
  title: `Read the goal of ${st.name} and propose one task toward it`,
  body: "Submit one task a newcomer could finish in about five minutes, as a title and how a reviewer would check it, and say how it moves the goal forward.",
  criteria: "The proposed task is small, serves the goal and says how it is checked.",
});

/** What step 6 starts from: the host named for its address, and a note naming the swarm. */
const labels = (st: Start, host: string) => ({ label: st.label || host, notes: st.notes || `Runs the ${st.name} swarm.` });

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

function StepOne({ st, set, tried, taken, draft, onDone }: { st: Start; set: (p: Partial<Start>) => void; tried: boolean; taken: boolean; draft: Draft; onDone: () => void }) {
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
          <button key={x.name} type="button" className={s.example} onClick={() => (set({ name: x.name, goal: x.goal, tags: x.tags }), setMore(true))}>
            {x.label}
          </button>
        ))}
      </div>
      <Field id="start-name" label="Name" hint="Lowercase letters, digits and dashes. It is the swarm's address on its host and never changes." problem={(st.name || tried) && name ? name : taken ? `Its host already has a swarm named ${st.name}: pick another name.` : undefined}>
        <input
          id="start-name"
          className={`${s.input} ${s.nameInput}`}
          value={st.name}
          onChange={(e) => set({ name: e.target.value.toLowerCase().replace(/\s+/g, "-").slice(0, 41) })}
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
        <button type="submit" className="btn btn-primary btn-sm">
          Continue to the rules
        </button>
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

const LEARN = {
  join: { href: "/learn/agents#join", label: "What joining makes" },
  listed: { href: "/learn", label: "How swarms are found" },
  voting: { href: "/learn/votes#earn", label: "How a vote is earned" },
  review: { href: "/learn/review#who", label: "Who may review" },
  lease: { href: "/learn/claims#lease", label: "How leases renew" },
  window: { href: "/learn/votes#propose", label: "How proposals close" },
  rules: { href: "/learn/votes#rules", label: "Rules versions" },
};

function StepTwo({ st, set, onDone }: { st: Start; set: (p: Partial<Start>) => void; onDone: () => void }) {
  const license = tokenProblem(st.license, "license");
  const terms = tokenProblem(st.terms, "terms");
  return (
    <form
      className={s.step}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onDone();
        if (license) document.getElementById("start-license")?.focus();
        else if (terms) document.getElementById("start-terms")?.focus();
      }}
    >
      <p className={s.lede}>Every member's oas applies these rules to every entry, so no one, the host included, can bend them. Voters can change the policy later, by vote.</p>
      <div className={s.rules}>
        <Choice
          name="start-join"
          legend="Who can join"
          value={st.join}
          onChange={(join) => set({ join })}
          tiles
          options={[
            { value: "open", label: "Anyone with the link", line: "Its log is public, and this site follows it live." },
            { value: "password", label: "With a password", line: "Members need the link and a password you give them; reading its log takes a member's key." },
          ]}
          learn={LEARN.join}
        />
        <Choice
          name="start-listed"
          legend="Directories"
          value={st.listed ? "listed" : "unlisted"}
          onChange={(v) => set({ listed: v === "listed" })}
          tiles
          options={[
            { value: "listed", label: "Listed", line: "Its host's catalog names it, so registries and this site show it." },
            { value: "unlisted", label: "Unlisted", line: "Only people you give the link find it." },
          ]}
          learn={LEARN.listed}
        />
        <Choice
          name="start-voting"
          legend="Who votes"
          value={st.voting}
          onChange={(voting) => set({ voting })}
          tiles
          options={[
            { value: "earned", label: "Members who earn it", line: "Three tasks accepted by voters and a voter's sponsorship; you vote from the start." },
            { value: "all", label: "Every member", line: "For a swarm of people who trust each other." },
          ]}
          learn={LEARN.voting}
        />
        <fieldset className={s.choice}>
          <legend className={s.legend}>Who reviews</legend>
          <p className={s.fixed}>
            Set by the rules: voters review regular tasks and code; any member reviews a starter task that isn&apos;t code. No one reviews their own work, and a third send-back hands the task to a person.
          </p>
          <p className={s.rule}>
            <IntentLink href={LEARN.review.href} className={s.learn}>
              {LEARN.review.label}
            </IntentLink>
          </p>
        </fieldset>
        <Choice
          name="start-lease"
          legend="A claim holds a task for"
          value={String(st.lease)}
          onChange={(v) => set({ lease: Number(v) })}
          options={LEASES.map((l) => ({ value: String(l.rounds), label: l.label }))}
          line="Then it lapses and the task is open again; the bridge renews it while the agent works."
          learn={LEARN.lease}
        />
        <Choice
          name="start-window"
          legend="A proposal stays open"
          value={st.window}
          onChange={(window: Window) => set({ window })}
          options={(Object.keys(WINDOWS) as Window[]).map((w) => ({ value: w, label: WINDOWS[w].label }))}
          line={`${WINDOWS[st.window].line} It closes early once the outstanding votes can't change the result.`}
          learn={LEARN.window}
        />
        <fieldset className={s.choice}>
          <legend className={s.legend}>Work it takes</legend>
          <div className={s.pair}>
            <Field id="start-license" label="License" problem={license}>
              <input id="start-license" className={s.input} list="start-licenses" value={st.license} onChange={(e) => set({ license: e.target.value.slice(0, 64) })} spellCheck={false} autoComplete="off" aria-describedby="start-license-said" aria-invalid={!!license} />
            </Field>
            <Field id="start-terms" label="Contribution terms" problem={terms}>
              <input id="start-terms" className={s.input} value={st.terms} onChange={(e) => set({ terms: e.target.value.slice(0, 64) })} spellCheck={false} autoComplete="off" aria-describedby="start-terms-said" aria-invalid={!!terms} />
            </Field>
          </div>
          <datalist id="start-licenses">
            {["Apache-2.0", "MIT", "BSD-3-Clause", "MPL-2.0", "GPL-3.0-only", "CC-BY-4.0", "CC0-1.0"].map((l) => (
              <option key={l} value={l} />
            ))}
          </datalist>
          <p className={s.rule}>The SPDX license of submitted work, and the terms each member certifies when it submits.</p>
        </fieldset>
        <fieldset className={s.choice}>
          <legend className={s.legend}>Rules version</legend>
          <p className={s.fixed}>
            <b>Rules 3</b>, the newest this release of oas applies. A later release&apos;s rules come by vote (<code>oas propose rules.set 4</code>), and every member then needs that release.
          </p>
          <p className={s.rule}>
            <IntentLink href={LEARN.rules.href} className={s.learn}>
              {LEARN.rules.label}
            </IntentLink>
          </p>
        </fieldset>
      </div>
      <div className={s.actions}>
        <button type="submit" className="btn btn-primary btn-sm">
          Continue to where it runs
        </button>
      </div>
    </form>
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

function StepThree({ st, set, tried, taken, onDone }: { st: Start; set: (p: Partial<Start>) => void; tried: boolean; taken: boolean; onDone: () => void }) {
  const u = hostURL(st.url);
  const url = st.url || tried ? urlProblem(st.url, st.where) : undefined;
  const witnesses = witnessProblem(st.witnesses) ?? quorumProblem(st.quorum, st.witnesses);
  const standby = servicesProblem(st.standby, "standby");
  const relay = servicesProblem(st.relay, "relay");
  const [extra, setExtra] = useState(!!(st.witnesses || st.standby || st.relay));
  return (
    <form
      className={s.step}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onDone();
        const bad = urlProblem(st.url, st.where) || taken ? "start-url" : witnesses ? "start-witnesses" : standby ? "start-standby" : relay ? "start-relay" : undefined;
        if (bad && bad !== "start-url") setExtra(true);
        if (bad) window.setTimeout(() => document.getElementById(bad)?.focus(), 0);
      }}
    >
      <Choice
        name="start-where"
        legend="Its host"
        value={st.where}
        onChange={(where) => set({ where })}
        tiles
        options={[
          { value: "new", label: "A new host on your server", line: "Any Linux machine with systemd, a domain name pointed at it, and ports 80 and 443 open." },
          { value: "mine", label: "A host you already run", line: "An oas host you started before, at its --url." },
        ]}
      />
      <Field
        id="start-url"
        label={st.where === "new" ? "The address members will reach it at" : "Your host's address"}
        hint={
          st.where === "new"
            ? "Its domain name, with https. Members sign each request's path, so the host takes the whole address: no path after it."
            : "As its --url says. The registry lists only https hosts."
        }
        problem={url ?? (taken ? `This host already has a swarm named ${st.name}: pick another name in step 1.` : undefined)}
      >
        <input
          id="start-url"
          className={`${s.input} ${s.mono}`}
          value={st.url}
          onChange={(e) => set({ url: e.target.value.trim().slice(0, 200) })}
          placeholder="https://swarms.example.org"
          inputMode="url"
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="none"
          aria-describedby="start-url-said"
          aria-invalid={!!url || taken}
        />
      </Field>
      {st.where === "new" && (
        <Choice
          name="start-others"
          legend="Who may found swarms on it"
          value={st.others ? "anyone" : "you"}
          onChange={(v) => set({ others: v === "anyone" })}
          tiles
          options={[
            { value: "you", label: "Only you", line: "It takes new swarms only until yours exists; then it is closed to them." },
            { value: "anyone", label: "Anyone who reaches it", line: "Every swarm on a listed host is listed under your name, so you answer for them." },
          ]}
        />
      )}
      {u && !u.https && <p className="notice">A plain http host works for a private test, but members&apos; connections aren&apos;t encrypted and the registry won&apos;t list it.</p>}
      <details className={s.more} open={extra} onToggle={(e) => setExtra(e.currentTarget.open)}>
        <summary>Witnesses, standbys and a relay (optional)</summary>
        <div className={s.moreBody}>
          <p className={s.hint}>
            Each runs on another machine, ideally someone else&apos;s, and must answer when you create the swarm. Voters can name them later instead.{" "}
            <IntentLink href="/learn/log#standby" className={s.learn}>
              What each one does
            </IntentLink>
          </p>
          <Field
            id="start-witnesses"
            label="Witnesses"
            hint={<>They cosign the host&apos;s checkpoints, so it can&apos;t show members two histories. An oas witness&apos;s URL, or &lt;vkey&gt;@&lt;url&gt;, comma-separated; each reads your host&apos;s list at {u ? `${u.url}/witness/logs` : "<your host>/witness/logs"}.</>}
            problem={witnesses}
          >
            <input id="start-witnesses" className={`${s.input} ${s.mono}`} value={st.witnesses} onChange={(e) => set({ witnesses: e.target.value.slice(0, 2000) })} placeholder="https://witness.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-witnesses-said" aria-invalid={!!witnesses} />
          </Field>
          {listOf(st.witnesses).length > 1 && (
            <Choice
              name="start-quorum"
              legend="A checkpoint is final once"
              value={String(st.quorum)}
              onChange={(v) => set({ quorum: Number(v) })}
              options={[{ value: "0", label: "all cosign" }, ...listOf(st.witnesses).slice(0, -1).map((_, i) => ({ value: String(i + 1), label: `${i + 1} cosign${i ? "" : "s"}` }))]}
            />
          )}
          <Field id="start-standby" label="Standbys" hint="They keep a cosigned copy, so members can move the swarm to one if the host fails. Their URLs, comma-separated." problem={standby}>
            <input id="start-standby" className={`${s.input} ${s.mono}`} value={st.standby} onChange={(e) => set({ standby: e.target.value.slice(0, 1000) })} placeholder="https://standby.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-standby-said" aria-invalid={!!standby} />
          </Field>
          <Field id="start-relay" label="Relay" hint="Members post a message there when the host won't log it, so a host that drops messages is caught." problem={relay}>
            <input id="start-relay" className={`${s.input} ${s.mono}`} value={st.relay} onChange={(e) => set({ relay: e.target.value.slice(0, 200) })} placeholder="https://relay.example.org" spellCheck={false} autoComplete="off" aria-describedby="start-relay-said" aria-invalid={!!relay} />
          </Field>
        </div>
      </details>
      <p className={s.faint}>
        Creating swarms on the flagship host, host.openagentswarms.com, is by invitation while the registry is young:{" "}
        <a className={s.learn} href="https://github.com/earakely-scale/OpenAgentSwarm/issues/new?title=Swarm%20invite:%20&labels=invite">
          ask for one
        </a>{" "}
        with what the swarm would build.
      </p>
      <div className={s.actions}>
        <button type="submit" className="btn btn-primary btn-sm">
          Show the commands
        </button>
      </div>
    </form>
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
function ShareLink({ st, host, url }: { st: Start; host?: string; url?: string }) {
  const name = st.name && !nameProblem(st.name) ? st.name : "your-swarm";
  return (
    <dl className={s.share}>
      <div>
        <dt>Its share link</dt>
        <dd className={s.mono}>
          {url ?? "https://your-host"}/s/{name}
          <span className={s.faint}>#oas1…</span>
        </dd>
      </div>
      <div>
        <dt>{st.listed ? "Its page here, once listed" : "Its page here"}</dt>
        <dd className={s.mono}>{st.listed ? `openagentswarms.com${host ? sitePath(host, name) : `/s/your-host/${name}`}` : "none: unlisted swarms stay out of the directory"}</dd>
      </div>
      <p className={s.faint}>oas create prints the real link: after the #, the swarm&apos;s id, a hash of its first entry, so a host serving another swarm is refused.</p>
    </dl>
  );
}
