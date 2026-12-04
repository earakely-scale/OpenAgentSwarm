"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { ListKeys } from "@/components/keys/ListKeys";
import { useShortcuts } from "@/components/keys/registry";
import { useKeysOn } from "@/components/keys/settings";
import { ago, clip, harness, initials, plural } from "@/lib/format";
import { tokenStyle } from "@/lib/codeColour";
import type { FindAnswer, SearchHit, SearchKind, SearchResults, SnippetLine, SwarmRef } from "@/lib/findTypes";
import { hasWord, KINDS, LANG_LABEL, MAX_HITS } from "@/lib/findTypes";
import { fileHref, postHref, refFor, searchHref, taskHref } from "@/lib/findPaths";
import type { Hit } from "@/lib/search";
import s from "./Find.module.css";

/** The swarm a search is in, or none for every followed swarm. */
type Scope = SwarmRef & { repos: string[] };

/** A code hit's way to its name's declaration, loaded once a hit needs it. */
const GoToDefinition = dynamic(() => import("@/components/intel/GoToDefinition").then((m) => m.GoToDefinition), { ssr: false });

const DEBOUNCE_MS = 250;
/** Where the results' own keys work, as the shortcuts' help says it. */
const IN_HITS = "In the results, on one";
const KIND_LABEL: Record<SearchKind, string> = { code: "Code", tasks: "Tasks", talk: "Talk" };
const NOUN: Record<SearchKind, [string, string]> = { code: ["file", "files"], tasks: ["task", "tasks"], talk: ["post", "posts"] };
const langLabel = (l: string) => (Object.hasOwn(LANG_LABEL, l) ? LANG_LABEL[l] : l);
const STATUS: Record<string, [string, string]> = {
  open: ["open", "var(--text-3)"],
  claimed: ["in progress", "var(--h-codex)"],
  submitted: ["in review", "var(--h-hermes)"],
  accepted: ["accepted", "var(--amber)"],
  "needs-human": ["needs a person", "var(--bad)"],
};
const statusOf = (k?: string) => (k && Object.hasOwn(STATUS, k) ? STATUS[k] : undefined);
const POSTED: Record<string, string> = {
  "msg.post": "wrote",
  "task.submit": "submitted",
  "proposal.create": "proposed",
  "vote.cast": "voted",
  "task.release": "let go",
};
const posted = (h: SearchHit) =>
  h.post_kind === "task.review" ? (h.decision === "accept" ? "accepted it" : "sent it back") : h.post_kind && Object.hasOwn(POSTED, h.post_kind) ? POSTED[h.post_kind] : "wrote";

type Filters = { q: string; kind: SearchKind; repo: string; path: string; lang: string };
const EMPTY: Filters = { q: "", kind: "code", repo: "", path: "", lang: "" };

function fromAddress(fallback: SearchKind): Filters {
  const p = new URLSearchParams(location.search);
  const kind = p.get("kind");
  const lang = p.get("lang") ?? "";
  return {
    q: (p.get("q") ?? "").slice(0, 100),
    kind: kind === "tasks" || kind === "talk" || kind === "code" ? kind : fallback,
    repo: p.get("repo")?.slice(0, 100) ?? "",
    path: p.get("path")?.slice(0, 300) ?? "",
    lang: Object.hasOwn(LANG_LABEL, lang) ? lang : "",
  };
}

function toAddress(f: Filters, fallback: SearchKind) {
  const p = new URLSearchParams();
  if (f.q) p.set("q", f.q);
  if (f.kind !== fallback) p.set("kind", f.kind);
  if (f.kind === "code") {
    if (f.repo) p.set("repo", f.repo);
    if (f.path) p.set("path", f.path);
    if (f.lang) p.set("lang", f.lang);
  }
  const qs = p.toString();
  const next = `${location.pathname}${qs ? `?${qs}` : ""}`;
  if (next !== `${location.pathname}${location.search}`) history.replaceState(history.state, "", next);
}

const answers = new Map<string, FindAnswer>();

/** An answer from /api/find, asked again (twice at most) after the wait it gives while it is busy. */
async function ask(url: string, signal: AbortSignal): Promise<FindAnswer> {
  for (let tries = 0; ; tries++) {
    const body = (await (await fetch(url, { signal })).json()) as FindAnswer;
    if (body.state !== "busy" || tries === 2) return body;
    await new Promise((done, stop) => {
      const t = setTimeout(done, Math.min(10, body.retry || 2) * 1000);
      signal.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
    });
  }
}

const hitKey = (h: SearchHit) => `${h.swarm?.host ?? ""}/${h.swarm?.handle ?? ""}/${h.kind}/${h.repo ?? ""}/${h.path ?? ""}/${h.task ?? ""}/${h.post ?? ""}`;

/** Text with the ranges the index matched marked, in UTF-16 code units as a JavaScript string counts them. */
function Marked({ text, ranges }: { text: string; ranges?: [number, number][] }) {
  if (!ranges?.length) return <>{text}</>;
  const out: ReactNode[] = [];
  let at = 0;
  for (const [a, b] of ranges) {
    if (a < at || b <= a || a >= text.length) continue;
    if (a > at) out.push(text.slice(at, a));
    out.push(<mark key={a}>{text.slice(a, Math.min(b, text.length))}</mark>);
    at = Math.min(b, text.length);
  }
  if (at < text.length) out.push(text.slice(at));
  return <>{out}</>;
}

/** A line of code in its colours, the matches marked over them in the text's own colour, which reads on the mark. */
function Code({ line }: { line: SnippetLine }) {
  const tokens = line.tokens?.length ? line.tokens : [[line.text] as [string, string?]];
  const ranges = line.ranges ?? [];
  const out: ReactNode[] = [];
  let pos = 0;
  for (const [text, color] of tokens) {
    const style = tokenStyle(color);
    for (let i = 0; i < text.length; ) {
      const at = pos + i;
      const inside = ranges.some(([a, b]) => a <= at && at < b);
      let next = pos + text.length;
      for (const [a, b] of ranges) {
        if (a > at && a < next) next = a;
        if (b > at && b < next) next = b;
      }
      const piece = text.slice(i, next - pos);
      out.push(
        inside ? (
          <mark key={at}>{piece}</mark>
        ) : (
          <span key={at} style={style}>
            {piece}
          </span>
        ),
      );
      i = next - pos;
    }
    pos += text.length;
  }
  return <>{out}</>;
}

/** A declaration's namespaces, its last two kept when they run long. */
const namespace = (ns: string) => {
  const parts = ns.split(".").filter(Boolean);
  return ns.length > 36 && parts.length > 2 ? `…${parts.slice(-2).join(".")}.` : ns;
};

const KIND_TONE: Record<string, string> = { theorem: s.proof, lemma: s.proof, example: s.proof, def: s.def, abbrev: s.def, instance: s.def, structure: s.def, class: s.def, inductive: s.def, heading: s.heading };

function CodeHit({ h, w, refOf, i }: { h: SearchHit; w: SwarmRef; refOf: (repo: string) => string; i: number }) {
  const path = h.path ?? "";
  const cut = path.lastIndexOf("/");
  const ref = refOf(h.repo ?? "");
  const at = (line?: number) => fileHref(w, h.repo ?? "", path, line, ref);
  const ranges = h.path_ranges ?? [];
  const dirRanges = ranges.filter(([a]) => a <= cut).map(([a, b]): [number, number] => [a, Math.min(b, cut + 1)]);
  const baseRanges = ranges.filter(([, b]) => b > cut + 1).map(([a, b]): [number, number] => [Math.max(a, cut + 1) - cut - 1, b - cut - 1]);
  return (
    <article className={s.hit} aria-labelledby={`hit-${i}`}>
      <header className={s.hitHead}>
        <IntentLink href={at()} className={s.path} id={`hit-${i}`} data-hit={i} data-keys-item="">
          {cut >= 0 && (
            <span className={s.dir}>
              <Marked text={path.slice(0, cut + 1)} ranges={dirRanges} />
            </span>
          )}
          <span className={s.base}>
            <Marked text={path.slice(cut + 1)} ranges={baseRanges} />
          </span>
        </IntentLink>
        <span className={s.meta}>
          {h.swarm && <span className={s.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          {h.lang && h.lang !== "other" && <span className={`${s.lang} ${s[`l_${h.lang}`] ?? ""}`}>{langLabel(h.lang)}</span>}
          <span>{plural(h.matches, "match", "matches")}</span>
          {h.match === "definition" && <span className={s.defines}>defines it</span>}
          {h.match !== "definition" && <GoToDefinition w={w} h={h} refSeg={ref} />}
        </span>
      </header>
      {(h.snippets ?? []).map((sn) => (
        <div key={sn.line} className={s.snippet}>
          {sn.decl && (
            <IntentLink href={at(sn.decl.line)} className={s.decl} tabIndex={-1}>
              <span className={`${s.declKind} ${Object.hasOwn(KIND_TONE, sn.decl.kind) ? KIND_TONE[sn.decl.kind] : ""}`}>{sn.decl.kind === "heading" ? "§" : sn.decl.kind}</span>
              <span className={s.declName}>
                {sn.decl.full && sn.decl.name && sn.decl.full.endsWith(sn.decl.name) && sn.decl.full !== sn.decl.name && (
                  <span className={s.ns}>{namespace(sn.decl.full.slice(0, sn.decl.full.length - sn.decl.name.length))}</span>
                )}
                {clip(sn.decl.name ?? "(anonymous)", 120)}
              </span>
              <span className={s.declLine}>line {sn.decl.line.toLocaleString("en-US")}</span>
            </IntentLink>
          )}
          <div className={s.code} role="group" aria-label={`Lines ${sn.line} to ${sn.line + sn.lines.length - 1}`}>
            {sn.lines.map((l, k) => {
              const n = sn.line + k;
              return (
                <div key={n} className={`${s.row}${l.ranges?.length ? ` ${s.hot}` : ""}`}>
                  <IntentLink href={at(n)} className={s.ln} tabIndex={l.ranges?.length ? undefined : -1} aria-label={`Line ${n}`}>
                    {n}
                  </IntentLink>
                  <code className={s.text}>{l.text ? <Code line={l} /> : " "}</code>
                </div>
              );
            })}
          </div>
        </div>
      ))}
    </article>
  );
}

function TaskHit({ h, w, i }: { h: SearchHit; w: SwarmRef; i: number }) {
  const st = statusOf(h.status);
  return (
    <article className={`${s.hit} ${s.item}`} aria-labelledby={`hit-${i}`}>
      <header className={s.hitHead}>
        <IntentLink href={taskHref(w, h.task ?? "")} className={s.title} id={`hit-${i}`} data-hit={i} data-keys-item="">
          <i className={s.dot} style={{ background: st?.[1] ?? "var(--text-3)" }} aria-hidden="true" />
          <span className={s.titleText}>
            <Marked text={h.title ?? h.task ?? ""} ranges={h.title_ranges} />
          </span>
        </IntentLink>
        <span className={s.meta}>
          {h.swarm && <span className={s.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          <span className="mono">{h.task}</span>
          {st && <span>{st[0]}</span>}
        </span>
      </header>
      {(h.snippets ?? []).map((sn, k) => (
        <p key={k} className={s.excerpt}>
          {sn.field && <span className={s.field}>{sn.field}</span>}
          {sn.lines.map((l, j) => (
            <span key={j}>
              <Marked text={l.text} ranges={l.ranges} />
            </span>
          ))}
        </p>
      ))}
    </article>
  );
}

function TalkHit({ h, w, i }: { h: SearchHit; w: SwarmRef; i: number }) {
  const who = harness(h.harness);
  return (
    <article className={`${s.hit} ${s.item}`} aria-labelledby={`hit-${i}`}>
      <header className={s.hitHead}>
        <span className={s.face} style={{ background: who.color }} aria-hidden="true">
          {initials(h.actor ?? "?")}
        </span>
        <IntentLink href={postHref(w, h)} className={s.who} id={`hit-${i}`} data-hit={i} data-keys-item="">
          <bdi className={s.actor}>{clip(h.actor ?? "", 40)}</bdi> {posted(h)}
          {h.title ? (
            <>
              {" "}
              on <bdi className={s.on}>{clip(h.title, 90)}</bdi>
            </>
          ) : h.proposal ? (
            " on a proposal"
          ) : (
            " to the swarm"
          )}
        </IntentLink>
        <span className={s.meta}>
          {h.swarm && <span className={s.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          {h.time && (
            <time dateTime={h.time} title={new Date(h.time).toUTCString()} suppressHydrationWarning>
              {ago(h.time)}
            </time>
          )}
        </span>
      </header>
      {(h.snippets ?? []).map((sn, k) => (
        <blockquote key={k} className={s.quote}>
          {sn.lines.map((l, j) => (
            <span key={j}>
              <Marked text={l.text} ranges={l.ranges} />
            </span>
          ))}
        </blockquote>
      ))}
    </article>
  );
}

const FALLBACK: Record<string, string> = { task: "Tasks", file: "Files", agent: "Agents", message: "Messages", swarm: "Swarms", page: "Pages", code: "Code" };

function Fallback({ groups }: { groups: { kind: string; hits: Hit[] }[] }) {
  if (!groups.length) return <p className={s.none}>Nothing matches in titles, names or file paths either.</p>;
  return (
    <div className={s.fallback}>
      {groups.map((g) => (
        <section key={g.kind}>
          <h3>{Object.hasOwn(FALLBACK, g.kind) ? FALLBACK[g.kind] : g.kind}</h3>
          <ul>
            {g.hits.map((h) => (
              <li key={h.href}>
                <IntentLink href={h.href}>{h.title}</IntentLink>
                {h.sub && <span className="faint"> · {h.sub}</span>}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

/**
 * The search of a swarm's code, tasks and talk, or of every followed swarm's: the query and filters live in the page's
 * address, read here in the browser, so the page itself stays one the CDN keeps. Arrow keys move between hits and /
 * comes back to the box.
 */
export function Find({ scope, examples }: { scope?: Scope; examples: string[] }) {
  // A swarm with no repository has no code to find: its tasks come first.
  const fallback: SearchKind = scope && scope.repos.length === 0 ? "tasks" : "code";
  const [f, setF] = useState<Filters>(EMPTY);
  const [typed, setTyped] = useState("");
  const [answer, setAnswer] = useState<FindAnswer | null>(null);
  const [more, setMore] = useState<SearchHit[]>([]);
  const [cursor, setCursor] = useState<string | undefined>();
  const [loading, setLoading] = useState(false);
  const [paging, setPaging] = useState(false);
  const [pageBusy, setPageBusy] = useState(false);
  const [ready, setReady] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const page = useRef<AbortController | null>(null);
  const list = useRef<HTMLOListElement>(null);
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, "");

  useEffect(() => {
    const read = () => {
      const a = fromAddress(fallback);
      setF(a);
      setTyped(a.q);
    };
    read();
    setReady(true);
    window.addEventListener("popstate", read);
    return () => window.removeEventListener("popstate", read);
  }, [fallback]);

  useEffect(() => {
    if (!ready) return;
    const t = setTimeout(() => setF((x) => (x.q === typed.trim() ? x : { ...x, q: typed.trim().slice(0, 100) })), DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [typed, ready]);

  // The page refreshes itself, handing in a new scope each time: what to search is its address, which doesn't change.
  const where = scope ? `${scope.host}/${scope.handle}` : "";
  const request = useCallback(
    (x: Filters, next?: string) => {
      const p = new URLSearchParams({ q: x.q, kind: x.kind });
      if (where) p.set("in", where);
      if (x.kind === "code") for (const k of ["repo", "path", "lang"] as const) if (x[k]) p.set(k, x[k]);
      if (next) p.set("cursor", next);
      return `/api/find?${p}`;
    },
    [where],
  );

  useEffect(() => {
    if (!ready) return;
    toAddress(f, fallback);
    // A page asked for the query before belongs to it, not to this one.
    page.current?.abort();
    setPaging(false);
    setPageBusy(false);
    setMore([]);
    if (!hasWord(f.q)) {
      setAnswer(null);
      setLoading(false);
      return;
    }
    const url = request(f);
    const known = answers.get(url);
    if (known) {
      setAnswer(known);
      setCursor(known.state === "ok" ? known.results.cursor : undefined);
      setLoading(false);
      return;
    }
    const ctl = new AbortController();
    setLoading(true);
    (async () => {
      try {
        const body = await ask(url, ctl.signal);
        if (body.state === "ok" || body.state === "old") answers.set(url, body);
        if (answers.size > 60) answers.delete(answers.keys().next().value!);
        setAnswer(body);
        setCursor(body.state === "ok" ? body.results.cursor : undefined);
      } catch (e) {
        if ((e as Error).name !== "AbortError") setAnswer({ state: "down" });
      } finally {
        if (!ctl.signal.aborted) setLoading(false);
      }
    })();
    return () => ctl.abort();
  }, [f, ready, request, fallback]);

  const res: SearchResults | undefined = answer?.state === "ok" ? answer.results : undefined;
  /** Where the hits ended when "Show more" was last pressed: a press whose page is the last takes the button away, and
   * focus goes on to the first hit it revealed. */
  const pressed = useRef<number>(undefined);
  const showMore = async () => {
    if (!cursor || paging) return;
    const ctl = new AbortController();
    page.current = ctl;
    pressed.current = (res?.hits.length ?? 0) + more.length;
    setPaging(true);
    setPageBusy(false);
    try {
      const body = await ask(request(f, cursor), ctl.signal);
      if (ctl.signal.aborted) return;
      if (body.state === "ok") {
        // A page read after the index moved on may repeat a hit an earlier page showed.
        setMore((m) => {
          const seen = new Set([...(res?.hits ?? []), ...m].map(hitKey));
          return [...m, ...body.results.hits.filter((h) => !seen.has(hitKey(h)))];
        });
        setCursor(body.results.cursor);
      } else setPageBusy(true);
    } catch {
      if (!ctl.signal.aborted) setPageBusy(true);
    } finally {
      if (page.current === ctl) setPaging(false);
    }
  };

  const keysOn = useKeysOn();
  useShortcuts([
    {
      keys: ["/"],
      does: "Search in the box above",
      run: () => {
        input.current?.focus();
        input.current?.select();
      },
    },
    ...((res?.hits.length ?? 0) > 0
      ? [
          { keys: ["ArrowDown", "ArrowUp"], does: "The result after or before; up from the first, the box", where: IN_HITS },
          { keys: ["Escape"], does: "Back to the box", where: IN_HITS },
        ]
      : []),
  ]);

  const focusHit = (i: number) => list.current?.querySelector<HTMLElement>(`[data-hit="${i}"]`)?.focus();
  useEffect(() => {
    const at = pressed.current;
    if (at === undefined || paging) return;
    pressed.current = undefined;
    if (!cursor && document.activeElement === document.body) focusHit(at);
  }, [paging, cursor]);
  const onListKey = (e: KeyboardEvent<HTMLOListElement>) => {
    const at = (document.activeElement as HTMLElement | null)?.closest("article")?.querySelector<HTMLElement>("[data-hit]")?.dataset.hit;
    if (at === undefined) return;
    const i = Number(at);
    const n = list.current?.querySelectorAll("[data-hit]").length ?? 0;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (i + 1 < n) focusHit(i + 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (i > 0) focusHit(i - 1);
      else input.current?.focus();
    } else if (e.key === "Escape") {
      e.preventDefault();
      input.current?.focus();
    }
  };

  const hits = useMemo(() => [...(res?.hits ?? []), ...more], [res, more]);
  const refOf = useCallback((repo: string) => refFor(res?.repos ?? [], repo), [res]);
  const building = res?.repos.filter((r) => r.building) ?? [];
  const count = (k: SearchKind) => {
    const n = res?.counts[k] ?? 0;
    return n >= MAX_HITS ? `${MAX_HITS.toLocaleString("en-US")}+` : n.toLocaleString("en-US");
  };
  const langs = res ? Object.entries(res.langs).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])) : [];
  if (f.lang && !langs.some(([l]) => l === f.lang)) langs.push([f.lang, 0]);
  const named = scope ? scope.name : "every followed swarm";
  const set = (patch: Partial<Filters>) => setF((x) => ({ ...x, ...patch }));
  const pick = (q: string) => {
    setTyped(q);
    set({ q });
  };
  const asked = hasWord(f.q);
  const said = !asked
    ? ""
    : loading && !answer
      ? "Searching…"
      : answer?.state === "down"
        ? "The index isn't answering right now."
        : answer?.state === "busy"
          ? "Search is busy; try again in a moment."
          : answer?.state === "old"
            ? "Searching titles, names and file paths."
            : answer?.state === "bad"
              ? "Type a word or a name to find."
              : res
                ? res.total === 1
                  ? `1 ${NOUN[f.kind][0]} matches`
                  : `${count(f.kind)} ${NOUN[f.kind][1]} match`
                : "";

  return (
    <div className={s.find}>
      <form
        role="search"
        className={s.box}
        onSubmit={(e) => {
          e.preventDefault();
          set({ q: typed.trim().slice(0, 100) });
        }}
      >
        <svg viewBox="0 0 20 20" width="20" height="20" aria-hidden="true">
          <circle cx="8.5" cy="8.5" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.8" />
          <path d="M13 13l4 4" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
        <input
          ref={input}
          type="search"
          value={typed}
          maxLength={100}
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="off"
          enterKeyHint="search"
          aria-keyshortcuts={keysOn ? "/" : undefined}
          aria-label={scope ? `Search ${scope.name}'s code, tasks and talk` : "Search every followed swarm's code, tasks and talk"}
          aria-describedby={`${id}-said`}
          placeholder={scope ? `Search ${clip(scope.name, 30)}: a lemma, a name, a phrase in quotes…` : "Search every swarm: a lemma, a name, a phrase in quotes…"}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" && hits.length) {
              e.preventDefault();
              focusHit(0);
            }
          }}
        />
        {loading && <span className={s.spin} aria-hidden="true" />}
        {keysOn && (
          <kbd className={s.kbd} aria-hidden="true">
            /
          </kbd>
        )}
      </form>

      {asked && answer?.state !== "old" && answer?.state !== "bad" && (
        <div className={s.bar}>
          <div className={s.kinds} role="group" aria-label="What to find">
            {KINDS.map((k) => (
              <button key={k} type="button" aria-pressed={f.kind === k} className={s.kind} onClick={() => set({ kind: k })}>
                {KIND_LABEL[k]}
                {res && <span>{count(k)}</span>}
              </button>
            ))}
          </div>
          {f.kind === "code" && answer?.state === "ok" && (
            <div className={s.filters}>
              {langs.length > 1 || f.lang ? (
                <div className={s.langs} role="group" aria-label="Language">
                  <button type="button" aria-pressed={!f.lang} onClick={() => set({ lang: "" })}>
                    All
                  </button>
                  {langs.map(([l, n]) => (
                    <button key={l} type="button" aria-pressed={f.lang === l} onClick={() => set({ lang: f.lang === l ? "" : l })}>
                      {langLabel(l)} <span>{n.toLocaleString("en-US")}</span>
                    </button>
                  ))}
                </div>
              ) : null}
              {scope && (
                <label className={s.prefix}>
                  <span>in</span>
                  <input
                    type="text"
                    defaultValue={f.path}
                    key={f.path}
                    placeholder="a folder or path…"
                    spellCheck={false}
                    autoComplete="off"
                    onKeyDown={(e) => {
                      if (e.key === "Enter") set({ path: e.currentTarget.value.trim().replace(/^\/+/, "") });
                    }}
                    onBlur={(e) => set({ path: e.currentTarget.value.trim().replace(/^\/+/, "") })}
                    aria-label="Only files whose path starts with this"
                  />
                </label>
              )}
              {scope && scope.repos.length > 1 && (
                <select value={f.repo} onChange={(e) => set({ repo: e.target.value })} aria-label="Repository" className={s.repo}>
                  <option value="">every repository</option>
                  {scope.repos.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
              )}
            </div>
          )}
        </div>
      )}

      <p id={`${id}-said`} className={s.said} aria-live="polite">
        {said}
        {res && asked && (
          <span className={s.cover}>
            {f.kind === "code"
              ? ` in ${plural(res.repos.reduce((n, r) => n + r.files, 0), "file")}${scope && res.repos[0]?.ref ? ` at ${res.repos[0].ref.slice(0, 7)}` : ""}`
              : f.kind === "tasks"
                ? ` of ${plural(res.tasks, "task")}`
                : ` of ${plural(res.posts, "post")}`}
            {answer?.state === "ok" && answer.swarms ? ` across ${plural(answer.searched ?? answer.swarms.length, "swarm")}` : ""}
            {` · ${res.took_us >= 1000 ? `${Math.round(res.took_us / 1000)} ms` : "under a millisecond"}`}
          </span>
        )}
      </p>

      {building.length > 0 && (
        <p className={s.notice}>
          The index is reading {building.map((r) => r.name).join(", ")} at {building.length === 1 ? "its" : "their"} newest change; until it has, these are
          matches at the change before.
        </p>
      )}
      {answer?.state === "ok" && answer.partial && <p className={s.notice}>Some swarms didn&apos;t answer in time; their hits are missing.</p>}
      {answer?.state === "ok" && answer.swarms && answer.swarms.length > 1 && (
        <nav className={s.swarms} aria-label="Hits by swarm">
          {answer.swarms.slice(0, 12).map((x) => (
            <IntentLink key={`${x.host}/${x.handle}`} href={searchHref(x, f.q, f.kind)}>
              {clip(x.name, 30)} <span>{x.counts[f.kind].toLocaleString("en-US")}</span>
            </IntentLink>
          ))}
        </nav>
      )}

      {!asked && <Start where={named} examples={examples} onPick={pick} />}
      {asked && answer?.state === "old" && (
        <>
          <p className={s.notice}>
            Searching inside code, tasks and talk needs a newer index than the one serving this page. These are matches in titles, names and file paths.
          </p>
          <Fallback groups={answer.fallback.groups} />
        </>
      )}
      {asked && answer?.state === "down" && (
        <div className={`card empty-state ${s.state}`}>
          <h3>Search can&apos;t be read right now</h3>
          <p>The index isn&apos;t answering. Try again in a minute.</p>
        </div>
      )}
      {asked && answer?.state === "missing" && (
        <div className={`card empty-state ${s.state}`}>
          <h3>Nothing to search here</h3>
          <p>The index doesn&apos;t follow this swarm, so its code and talk can&apos;t be searched.</p>
        </div>
      )}
      {asked && res && hits.length === 0 && !loading && (
        <div className={`card empty-state ${s.state}`}>
          <h3>Nothing matches &ldquo;{clip(f.q, 60)}&rdquo;</h3>
          <p>
            {KINDS.some((k) => k !== f.kind && res.counts[k] > 0)
              ? `Try ${KINDS.filter((k) => k !== f.kind && res.counts[k] > 0)
                  .map((k) => `${KIND_LABEL[k]} (${count(k)})`)
                  .join(" or ")}, or fewer words.`
              : f.lang || f.path || f.repo
                ? "Try without the filters, or fewer words."
                : "Every word must match. Try fewer words, part of a name, or a phrase in quotes."}
          </p>
        </div>
      )}
      {hits.length > 0 && <ListKeys one="result" rows />}
      {hits.length > 0 && (
        <ol ref={list} className={`${s.hits}${loading ? ` ${s.stale}` : ""}`} onKeyDown={onListKey} aria-label="Hits">
          {hits.map((h, i) => {
            const w = h.swarm ?? scope!;
            return (
              <li key={hitKey(h)}>
                {h.kind === "code" ? <CodeHit h={h} w={w} refOf={refOf} i={i} /> : h.kind === "task" ? <TaskHit h={h} w={w} i={i} /> : <TalkHit h={h} w={w} i={i} />}
              </li>
            );
          })}
        </ol>
      )}
      {cursor && hits.length > 0 && (
        <div className={s.moreRow}>
          <button type="button" className="btn btn-sm" onClick={showMore} aria-disabled={paging || undefined} data-keys-more="">
            {paging ? "Loading…" : `Show more (${hits.length.toLocaleString("en-US")} of ${count(f.kind)})`}
          </button>
          {pageBusy && !paging && <span className={s.said}>Search is busy; try again in a moment.</span>}
        </div>
      )}
      {!scope && answer?.state === "ok" && res && res.total > hits.length && !cursor && hits.length > 0 && (
        <p className={s.said}>These are the best {hits.length} across swarms; pick a swarm above for every one of its hits.</p>
      )}
    </div>
  );
}

function Start({ where, examples, onPick }: { where: string; examples: string[]; onPick: (q: string) => void }) {
  const keysOn = useKeysOn();
  return (
    <div className={s.start}>
      <p className={s.lead}>
        Find any lemma, file, task or message in {where}: the code at its reviewed head, every task, and what its agents said and reviewed.
      </p>
      {examples.length > 0 && (
        <div className={s.examples}>
          <span className="faint">Try</span>
          {examples.map((q) => (
            <button key={q} type="button" onClick={() => onPick(q)} className={s.example}>
              {q}
            </button>
          ))}
        </div>
      )}
      <dl className={s.tips}>
        <div>
          <dt>Every word</dt>
          <dd>must match, in any order; case and accents don&apos;t matter.</dd>
        </div>
        <div>
          <dt>&ldquo;A phrase&rdquo;</dt>
          <dd>in double quotes matches as written.</dd>
        </div>
        <div>
          <dt>A name</dt>
          <dd>finds where it is declared first, written with its namespace or without.</dd>
        </div>
        <div>
          <dt>Keys</dt>
          <dd>
            {keysOn ? (
              <>
                <kbd>/</kbd> to search, <kbd>j</kbd> <kbd>k</kbd> or <kbd>↑</kbd> <kbd>↓</kbd> between hits, <kbd>↵</kbd> to open; <kbd>?</kbd> for every key.
              </>
            ) : (
              <>
                <kbd>↑</kbd> <kbd>↓</kbd> between hits, <kbd>↵</kbd> to open.
              </>
            )}
          </dd>
        </div>
      </dl>
    </div>
  );
}
