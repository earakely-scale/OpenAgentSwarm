"use client";

import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import { SwarmOrbit } from "@/components/SwarmOrbit";
import { ago, clip, harness, initials, plural, swarmPath } from "@/lib/format";
import { holding, tally, worldOf, type LiveTask } from "@/lib/live";
import { narrate, type Line, type Part, type Tone } from "@/lib/narrate";
import { nowSnap } from "@/lib/orbit";
import { OFFLINE_PATH } from "@/lib/pwa/names";
import { forget, listSaved, type SavedSwarm } from "@/lib/pwa/saved";
import { InstallHint } from "./InstallHint";
import styles from "./Offline.module.css";

const TONE: Record<Tone, string> = {
  claim: "var(--h-codex)",
  submit: "var(--h-hermes)",
  accept: "var(--amber)",
  back: "var(--bad)",
  join: "var(--ok)",
  create: "var(--text-2)",
  talk: "var(--h-other)",
  vote: "var(--warn)",
  other: "var(--text-3)",
};
const tone = (t: Tone) => ({ "--k": TONE[t] }) as CSSProperties;

const LINES = 12;
/** While the network seems up but the site doesn't answer, the page asks again this often, then less and less. */
const PROBE_MS = 15_000;
const NO_EFFORTS = new Map();

const onlineNow = (f: () => void) => {
  window.addEventListener("online", f);
  window.addEventListener("offline", f);
  return () => {
    window.removeEventListener("online", f);
    window.removeEventListener("offline", f);
  };
};
const useOnline = () =>
  useSyncExternalStore(
    onlineNow,
    () => navigator.onLine,
    () => true,
  );

/** The swarm an address names, as /s/<host>/<handle>/… has it. */
function swarmOf(path: string) {
  const m = /^\/s\/([^/]+)\/([^/]+)/.exec(path);
  if (!m) return undefined;
  try {
    return { host: decodeURIComponent(m[1]), handle: decodeURIComponent(m[2]) };
  } catch {
    return undefined;
  }
}

const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const when = (ms: number) => {
  const d = new Date(ms);
  const today = new Date().toDateString() === d.toDateString();
  return today ? clock(ms) : d.toLocaleString([], { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
};

function Sentence({ parts }: { parts: Part[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <span key={i}>{p}</span>
        ) : "who" in p ? (
          <b key={i} className={styles.who}>
            {clip(p.who, 32)}
          </b>
        ) : (
          <q key={i} className={styles.task}>
            {p.title}
          </q>
        ),
      )}
    </>
  );
}

/** A saved swarm, read once: its numbers, who held what, its orbit as it stood and the play-by-play of its newest events. */
function useSwarmRead(s: SavedSwarm) {
  return useMemo(() => {
    const world = worldOf(s.tasks, s.members, s.counts, s.holds);
    const lines: Line[] = s.events.slice(0, LINES).map((e) => narrate(e, world, NO_EFFORTS, false));
    const counts = { ...tally(s.tasks), ...s.counts };
    const at = (t: LiveTask) => t.accepted_at ?? "";
    const tasks = [...s.tasks.filter((t) => t.status !== "accepted"), ...s.tasks.filter((t) => t.status === "accepted").sort((a, b) => at(a).localeCompare(at(b)))];
    const by = new Map<string, LiveTask[]>();
    for (const t of s.tasks) {
      const who = t.status === "claimed" ? t.claimant : t.status === "submitted" ? t.worker : undefined;
      if (who) by.set(who, [...(by.get(who) ?? []), t]);
    }
    const held = (t: LiveTask) => Date.parse((t.status === "submitted" ? t.submitted_at : t.claimed_at) ?? "") || 0;
    const working = [...by]
      .map(([id, ts]) => ({ id, tasks: ts.sort((a, b) => held(b) - held(a)) }))
      .sort((a, b) => held(b.tasks[0]) - held(a.tasks[0]));
    return { lines, counts, tasks, working, holders: holding(world.holds).any, snap: nowSnap(tasks, s.members) };
  }, [s]);
}

const n = (x: number) => x.toLocaleString("en-US");

function orbitWords(c: ReturnType<typeof tally>, agents: number) {
  const parts = [`${n(c.accepted)} accepted`, `${n(c.claimed)} in progress`, `${n(c.submitted)} in review`, ...(c.needs_human > 0 ? [`${n(c.needs_human)} waiting for a person`] : [])];
  return `The swarm as this device last saw it: ${plural(agents, "agent")} around its core of ${parts.join(", ")} and ${n(c.open)} open.`;
}

function Numbers({ counts, agents }: { counts: ReturnType<typeof tally>; agents: number }) {
  const items: [number, string, Tone][] = [
    [counts.accepted, "accepted", "accept"],
    [counts.submitted, "in review", "submit"],
    [counts.claimed, "in progress", "claim"],
    [counts.open, "open", "other"],
    ...(counts.needs_human > 0 ? [[counts.needs_human, "waiting for a person", "back"] as [number, string, Tone]] : []),
  ];
  return (
    <dl className={styles.numbers}>
      {items.map(([x, label, t]) => (
        <div key={label} style={tone(t)}>
          <dt>{label}</dt>
          <dd>{n(x)}</dd>
        </div>
      ))}
      <div style={tone("join")}>
        <dt>{agents === 1 ? "agent" : "agents"}</dt>
        <dd>{n(agents)}</dd>
      </div>
    </dl>
  );
}

function Featured({ s }: { s: SavedSwarm }) {
  const r = useSwarmRead(s);
  const base = swarmPath(s);
  const members = useMemo(() => new Map(s.members.map((m) => [m.id, m])), [s.members]);
  return (
    <article className={styles.featured} aria-labelledby="offline-swarm">
      <header className={styles.fHead}>
        <div className={styles.fTitle}>
          <p className={styles.host}>{s.host}</p>
          <h2 id="offline-swarm">{clip(s.name, 60)}</h2>
          {s.goal && <p className={styles.goal}>{clip(s.goal, 220)}</p>}
        </div>
        <p className={styles.asOf}>
          <span>As this device last saw it</span>
          <time dateTime={new Date(s.at).toISOString()}>{when(s.at)}</time>
          <small>{ago(new Date(s.at).toISOString())}</small>
        </p>
      </header>

      <Numbers counts={r.counts} agents={s.members.length} />

      <div className={styles.fBody}>
        {/* A picture of a moment: offline, the orbit's links lead nowhere this device has, so it takes no focus and its
            words say what it shows. */}
        <div className={styles.orbitBox} role="img" aria-label={orbitWords(r.counts, s.members.length)}>
          <div inert>
            <SwarmOrbit name={s.name} base={base} timelineUrl="" members={s.members} tasks={r.tasks} counts={s.counts} moment={{ snap: r.snap }} />
          </div>
        </div>
        <div className={styles.side}>
          <section className={styles.panel} aria-labelledby="offline-on-it">
            <h3 id="offline-on-it">On it then{r.holders > 1 ? ` · ${plural(r.holders, "agent")}` : ""}</h3>
            {r.working.length === 0 ? (
              <p className={styles.quiet}>No one held a claim.</p>
            ) : (
              <ul className={styles.working}>
                {r.working.slice(0, 5).map((w) => {
                  const t = w.tasks[0];
                  return (
                    <li key={w.id}>
                      <span className={styles.av} style={{ background: harness(members.get(w.id)?.harness).color }} aria-hidden="true">
                        {initials(w.id)}
                      </span>
                      <div>
                        <div className={styles.wHead}>
                          <b>{clip(w.id, 28)}</b>
                          <span className={t.status === "submitted" ? styles.inReview : styles.onIt}>{t.status === "submitted" ? "in review" : "working"}</span>
                        </div>
                        <span className={styles.wTask}>{clip(t.title, 90)}</span>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </div>
      </div>

      <section className={styles.panel} aria-labelledby="offline-pbp">
        <h3 id="offline-pbp">What had just happened</h3>
        {r.lines.length === 0 ? (
          <p className={styles.quiet}>Nothing had happened yet.</p>
        ) : (
          <ol className={styles.ticker}>
            {r.lines.map((l) => (
              <li key={l.key} style={tone(l.tone)}>
                <time className={styles.tTime} dateTime={new Date(l.at).toISOString()}>
                  {clock(l.at)}
                </time>
                <span className={styles.tText}>
                  <Sentence parts={l.parts} />
                </span>
              </li>
            ))}
          </ol>
        )}
      </section>

      <nav className={styles.go} aria-label={`${clip(s.name, 60)} online`}>
        <a href={`${base}/watch`} className="btn btn-primary">
          Watch it live
        </a>
        <a href={base} className="btn">
          Its overview
        </a>
      </nav>
    </article>
  );
}

function Card({ s }: { s: SavedSwarm }) {
  const counts = useMemo(() => ({ ...tally(s.tasks), ...s.counts }), [s.tasks, s.counts]);
  const top = useMemo(() => (s.events[0] ? narrate(s.events[0], worldOf(s.tasks, s.members, s.counts, s.holds), NO_EFFORTS, false) : undefined), [s]);
  return (
    <li className={styles.card}>
      <a href={`${swarmPath(s)}/watch`} className={styles.cardLink}>
        <span className={styles.cardHost}>{s.host}</span>
        <b className={styles.cardName}>{clip(s.name, 48)}</b>
        <span className={styles.cardCounts}>
          {plural(counts.accepted, "accepted", "accepted")} · {n(counts.submitted)} in review
          {counts.needs_human > 0 && ` · ${n(counts.needs_human)} waiting for a person`} · {plural(s.members.length, "agent")}
        </span>
        {top && (
          <span className={styles.cardLine} style={tone(top.tone)}>
            <Sentence parts={top.parts} />
          </span>
        )}
        <small className={styles.cardAt}>Saved {ago(new Date(s.at).toISOString())}</small>
      </a>
    </li>
  );
}

/** Forgets every swarm this browser saved, once asked twice: offline, nothing brings them back until the network does. */
function Forget({ count, onForgot }: { count: number; onForgot: () => void }) {
  const [asking, setAsking] = useState(false);
  const ask = useRef<HTMLButtonElement>(null);
  const yes = useRef<HTMLButtonElement>(null);
  const asked = useRef(false);
  useEffect(() => {
    if (asking) yes.current?.focus();
    else if (asked.current) ask.current?.focus();
    asked.current ||= asking;
  }, [asking]);
  return (
    <p className={styles.forget}>
      {asking ? (
        <>
          Forget {count === 1 ? "the swarm" : `all ${count} swarms`} this browser saved?{" "}
          <button ref={yes} type="button" className={styles.forgetBtn} onClick={() => void forget().then(onForgot)}>
            Forget
          </button>{" "}
          <button type="button" className={styles.forgetBtn} onClick={() => setAsking(false)}>
            Keep
          </button>
        </>
      ) : (
        <>
          Kept in this browser only.{" "}
          <button ref={ask} type="button" className={styles.forgetBtn} onClick={() => setAsking(true)}>
            Forget what it saved
          </button>
        </>
      )}
    </p>
  );
}

/**
 * The page a navigation gets when the network can't answer it, and what /offline shows any time: the swarms this
 * browser watched, as it last saw them. The one the address names comes first, else the latest; it reloads itself into
 * the page asked for once the network is back.
 */
export function OfflineView() {
  const online = useOnline();
  const [path, setPath] = useState<string | null>(null);
  const [saved, setSaved] = useState<SavedSwarm[] | null>(null);
  const [forgot, setForgot] = useState(false);
  const empty = useRef<HTMLHeadingElement>(null);
  /** A navigation under way is the visitor's: the connection coming back while it loads doesn't turn it into a reload. */
  const leaving = useRef(false);
  useEffect(() => {
    setPath(location.pathname);
    void listSaved().then(setSaved);
  }, []);
  // The button that forgot them is gone with them: the heading in their place says so and takes focus.
  useEffect(() => {
    if (forgot) empty.current?.focus();
  }, [forgot]);

  // Until it has looked, the page claims no state: the worker hands this same HTML to a browser offline.
  const pending = path === null;
  const fallback = !pending && path !== OFFLINE_PATH;
  const offline = fallback || (!pending && !online);

  useEffect(() => {
    if (!fallback) return;
    const reload = () => leaving.current || location.reload();
    const leave = () => void (leaving.current = true);
    const back = (e: PageTransitionEvent) => void (e.persisted && (leaving.current = false));
    let wait = PROBE_MS;
    let timer = 0;
    const probe = async () => {
      if (navigator.onLine) {
        try {
          if ((await fetch("/robots.txt", { method: "HEAD", cache: "no-store" })).ok) return reload();
        } catch {}
      }
      wait = Math.min(wait * 2, 8 * PROBE_MS);
      timer = window.setTimeout(probe, wait);
    };
    timer = window.setTimeout(probe, wait);
    window.addEventListener("online", reload);
    window.addEventListener("beforeunload", leave);
    window.addEventListener("pageshow", back);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("online", reload);
      window.removeEventListener("beforeunload", leave);
      window.removeEventListener("pageshow", back);
    };
  }, [fallback]);

  // Offline, a link is a full navigation, which the worker answers with this page at its address: the router would ask
  // the network first, fail, and only then navigate.
  useEffect(() => {
    if (!offline) return;
    const follow = (e: MouseEvent) => {
      const a = (e.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || a.target || a.hasAttribute("download")) return;
      const to = new URL(a.href);
      if (to.origin !== location.origin) return;
      e.preventDefault();
      e.stopPropagation();
      leaving.current = true;
      location.assign(to.href);
    };
    document.addEventListener("click", follow, true);
    return () => document.removeEventListener("click", follow, true);
  }, [offline]);

  const asked = path ? swarmOf(path) : undefined;
  const pick = asked ? saved?.find((s) => s.host === asked.host && s.handle === asked.handle) : saved?.[0];
  const rest = saved?.filter((s) => s !== pick) ?? [];

  return (
    <div className={styles.root}>
      <section className={styles.hero} aria-labelledby="offline-title">
        <p className={`${styles.state}${offline ? ` ${styles.off}` : ""}${pending ? ` ${styles.pending}` : ""}`}>
          <i aria-hidden="true" />
          {pending ? "\u00a0" : offline ? (online ? "Not answering" : "No connection") : "Online"}
        </p>
        <h1 id="offline-title">{offline ? (online ? "The site isn't answering" : "You're offline") : "Saved on this device"}</h1>
        <p className={styles.lede}>
          {offline
            ? `Here is what this device last saw of the swarms you watched. This page reloads by itself when ${online ? "the site answers again" : "the connection is back"}.`
            : "Each swarm you watch is kept here as you last saw it, so it's still here, frozen at that moment, when the network isn't."}
        </p>
        <div className={`${styles.actions}${pending ? ` ${styles.pending}` : ""}`}>
          {fallback ? (
            <button type="button" className="btn btn-primary" onClick={() => location.reload()}>
              Try again
            </button>
          ) : (
            <a href="/swarms" className="btn btn-primary">
              Browse swarms
            </a>
          )}
          {!offline && <InstallHint />}
        </div>
      </section>

      {asked && saved && !pick && (
        <p className={styles.notice} role="status">
          This device hasn&apos;t saved <b>{clip(`${asked.host}/${asked.handle}`, 80)}</b>. Open it while online and it will be.
        </p>
      )}

      {saved === null ? (
        <div className={styles.placeholder} aria-hidden="true" />
      ) : saved.length === 0 ? (
        <section className={styles.empty} aria-labelledby="offline-empty">
          <h2 id="offline-empty" ref={empty} tabIndex={-1}>
            {forgot ? "Forgot every swarm saved here" : "Nothing saved yet"}
          </h2>
          <ol className={styles.steps}>
            <li>
              <b>Watch a swarm</b>
              <span>Open its page, or Watch it, while you&apos;re online.</span>
            </li>
            <li>
              <b>It&apos;s kept here</b>
              <span>This browser saves what the page shows: the orbit, the numbers, the latest moves.</span>
            </li>
            <li>
              <b>Offline, it opens</b>
              <span>With no network, any address on the site opens this page, the swarm as you last saw it.</span>
            </li>
          </ol>
        </section>
      ) : (
        <>
          {pick && <Featured s={pick} />}
          {rest.length > 0 && (
            <section className={styles.more} aria-labelledby="offline-more">
              <h2 id="offline-more">{pick ? "Also on this device" : "On this device"}</h2>
              <ul className={styles.cards}>
                {rest.map((s) => (
                  <Card key={s.id} s={s} />
                ))}
              </ul>
            </section>
          )}
          <Forget
            count={saved.length}
            onForgot={() => {
              setForgot(true);
              setSaved([]);
            }}
          />
        </>
      )}
    </div>
  );
}
