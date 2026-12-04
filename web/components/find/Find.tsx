"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip, plural } from "@/lib/format";
import type { FindAnswer, SearchHit, SearchKind, SearchResults, SwarmRef } from "@/lib/findTypes";
import { countOf, hasWord, KINDS, LANG_LABEL, MAX_HITS } from "@/lib/findTypes";
import { fileHref, refFor, searchHref } from "@/lib/findPaths";
import { Code, Marked } from "./Lines";
import s from "./Find.module.css";

/** The swarm a search is in, or none for every followed swarm. */
type Scope = SwarmRef & { repos: string[] };

/** A code hit's way to its name's declaration, loaded once a hit needs it. */
const GoToDefinition = dynamic(() => import("@/components/intel/GoToDefinition").then((m) => m.GoToDefinition), { ssr: false });
/** Declarations and their filters, loaded once a search asks for them. */
const declParts = () => import("./DeclHit");
const DeclHit = dynamic(() => declParts().then((m) => m.DeclHit), { ssr: false });
const DeclFilters = dynamic(() => declParts().then((m) => m.DeclFilters), { ssr: false });
const NoDecls = dynamic(() => declParts().then((m) => m.NoDecls), { ssr: false });
/** Task and talk hits, and an older index's fallback, loaded once a search asks for them. */
const itemParts = () => import("./Items");
const TaskHit = dynamic(() => itemParts().then((m) => m.TaskHit), { ssr: false });
const TalkHit = dynamic(() => itemParts().then((m) => m.TalkHit), { ssr: false });
const Fallback = dynamic(() => itemParts().then((m) => m.Fallback), { ssr: false });

const DEBOUNCE_MS = 250;
/** How long a page whose declarations' uses the index hadn't counted waits to ask again, and how many times. */
const USES_AGAIN_MS = 1500;
const USES_TRIES = 3;
const KIND_LABEL: Record<SearchKind, string> = { code: "Code", decls: "Declarations", tasks: "Tasks", talk: "Talk" };
const NOUN: Record<SearchKind, [string, string]> = { code: ["file", "files"], decls: ["declaration", "declarations"], tasks: ["task", "tasks"], talk: ["post", "posts"] };
const langLabel = (l: string) => (Object.hasOwn(LANG_LABEL, l) ? LANG_LABEL[l] : l);
type Filters = { q: string; kind: SearchKind; repo: string; path: string; lang: string; declKind: string; holder: string };
const EMPTY: Filters = { q: "", kind: "code", repo: "", path: "", lang: "", declKind: "", holder: "" };

/** A query that starts with # asks for declarations: its words after the #. */
const hashed = (q: string) => {
  const m = /^#+/.exec(q.trim());
  return m && hasWord(q.trim().slice(m[0].length)) ? q.trim().slice(m[0].length).trim().slice(0, 100) : undefined;
};

function fromAddress(fallback: SearchKind): Filters {
  const p = new URLSearchParams(location.search);
  const kind = p.get("kind");
  const lang = p.get("lang") ?? "";
  const declKind = p.get("decl_kind") ?? "";
  const q = (p.get("q") ?? "").slice(0, 100);
  const names = hashed(q);
  return {
    q: names ?? q,
    kind: names ? "decls" : kind === "tasks" || kind === "talk" || kind === "code" || kind === "decls" ? kind : fallback,
    repo: p.get("repo")?.slice(0, 100) ?? "",
    path: p.get("path")?.slice(0, 300) ?? "",
    lang: Object.hasOwn(LANG_LABEL, lang) ? lang : "",
    // A kind the index doesn't name is one it refuses, and the page says so.
    declKind: /^[a-z_]{1,20}$/.test(declKind) ? declKind : "",
    holder: p.get("holder")?.slice(0, 200) ?? "",
  };
}

function toAddress(f: Filters, fallback: SearchKind) {
  const p = new URLSearchParams();
  if (f.q) p.set("q", f.q);
  if (f.kind !== fallback) p.set("kind", f.kind);
  if (f.kind === "code" || f.kind === "decls") {
    if (f.repo) p.set("repo", f.repo);
    if (f.path) p.set("path", f.path);
  }
  if (f.kind === "code" && f.lang) p.set("lang", f.lang);
  if (f.kind === "decls") {
    if (f.declKind) p.set("decl_kind", f.declKind);
    if (f.holder) p.set("holder", f.holder);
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

const hitKey = (h: SearchHit) =>
  `${h.swarm?.host ?? ""}/${h.swarm?.handle ?? ""}/${h.kind}/${h.repo ?? ""}/${h.path ?? ""}/${h.task ?? ""}/${h.post ?? ""}/${h.symbol ? `${h.symbol.kind}:${h.symbol.full}:${h.symbol.head}` : ""}`;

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
        <IntentLink href={at()} className={s.path} id={`hit-${i}`} data-hit={i}>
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

  /** Takes what was typed: a # before a name asks for declarations, and leaves the box with the name alone. */
  const take = useCallback((raw: string) => {
    if (/^#+$/.test(raw.trim())) return;
    const names = hashed(raw);
    if (names !== undefined) {
      setTyped(names);
      setF((x) => ({ ...x, q: names, kind: "decls" }));
      return;
    }
    setF((x) => (x.q === raw.trim() ? x : { ...x, q: raw.trim().slice(0, 100) }));
  }, []);

  useEffect(() => {
    if (!ready) return;
    const t = setTimeout(() => take(typed), DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [typed, ready, take]);

  // The page refreshes itself, handing in a new scope each time: what to search is its address, which doesn't change.
  const where = scope ? `${scope.host}/${scope.handle}` : "";
  const request = useCallback(
    (x: Filters, next?: string) => {
      const p = new URLSearchParams({ q: x.q, kind: x.kind });
      if (where) p.set("in", where);
      if (x.kind === "code" || x.kind === "decls") for (const k of ["repo", "path"] as const) if (x[k]) p.set(k, x[k]);
      if (x.kind === "code" && x.lang) p.set("lang", x.lang);
      if (x.kind === "decls") {
        if (x.declKind) p.set("decl_kind", x.declKind);
        if (x.holder) p.set("holder", x.holder);
      }
      if (next) p.set("cursor", next);
      return `/api/find?${p}`;
    },
    [where],
  );

  useEffect(() => {
    if (!ready) return;
    toAddress(f, fallback);
    if (f.kind === "decls") declParts().catch(() => {});
    if (f.kind === "tasks" || f.kind === "talk") itemParts().catch(() => {});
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
        let body = await ask(url, ctl.signal);
        setAnswer(body);
        setCursor(body.state === "ok" ? body.results.cursor : undefined);
        setLoading(false);
        // Declarations whose uses the index hadn't counted in its time: it goes on from what it read when asked again.
        for (let tries = 0; body.state === "ok" && body.results.uses_left && tries < USES_TRIES; tries++) {
          await new Promise((done, stop) => {
            const t = setTimeout(done, USES_AGAIN_MS);
            ctl.signal.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
          });
          const again = await ask(`${url}&again=${tries + 1}`, ctl.signal);
          if (again.state !== "ok") break;
          body = again;
          setAnswer(body);
        }
        if (body.state === "ok" || body.state === "old" || body.state === "nodecls") answers.set(url, body);
        if (answers.size > 60) answers.delete(answers.keys().next().value!);
      } catch (e) {
        if ((e as Error).name !== "AbortError") setAnswer({ state: "down" });
      } finally {
        if (!ctl.signal.aborted) setLoading(false);
      }
    })();
    return () => ctl.abort();
  }, [f, ready, request, fallback]);

  const res: SearchResults | undefined = answer?.state === "ok" ? answer.results : undefined;
  const showMore = async () => {
    if (!cursor || paging) return;
    const ctl = new AbortController();
    page.current = ctl;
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

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      const el = document.activeElement;
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey || (el instanceof HTMLElement && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName)))) return;
      e.preventDefault();
      input.current?.focus();
      input.current?.select();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const focusHit = (i: number) => list.current?.querySelector<HTMLElement>(`[data-hit="${i}"]`)?.focus();
  const onListKey = (e: KeyboardEvent<HTMLOListElement>) => {
    const at = (document.activeElement as HTMLElement | null)?.closest("article")?.querySelector<HTMLElement>("[data-hit]")?.dataset.hit;
    if (at === undefined) return;
    const i = Number(at);
    const n = list.current?.querySelectorAll("[data-hit]").length ?? 0;
    if (e.key === "ArrowDown" || (e.key === "j" && !e.metaKey && !e.ctrlKey)) {
      e.preventDefault();
      if (i + 1 < n) focusHit(i + 1);
    } else if (e.key === "ArrowUp" || (e.key === "k" && !e.metaKey && !e.ctrlKey)) {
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
  const counting = f.kind === "decls" && !!res?.repos.some((r) => r.holders === "counting");
  const countingUses = f.kind === "decls" && !!res?.uses_left;
  const counts = res?.counts ?? (answer?.state === "nodecls" ? answer.counts : undefined);
  const many = (n: number) => (n >= MAX_HITS ? `${MAX_HITS.toLocaleString("en-US")}+` : n.toLocaleString("en-US"));
  const count = (k: SearchKind) => {
    const n = counts ? countOf(counts, k) : 0;
    return n === undefined ? "" : many(n);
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
            : answer?.state === "nodecls"
              ? "Declarations can't be searched by this index."
              : answer?.state === "bad"
                ? "Type a word or a name to find."
                : res
                ? res.total === 1
                  ? `1 ${NOUN[f.kind][0]} matches`
                  : `${many(res.total)} ${NOUN[f.kind][1]} match`
                : "";

  return (
    <div className={s.find}>
      <form
        role="search"
        className={s.box}
        onSubmit={(e) => {
          e.preventDefault();
          take(typed);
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
          aria-label={scope ? `Search ${scope.name}'s code, declarations, tasks and talk` : "Search every followed swarm's code, declarations, tasks and talk"}
          aria-describedby={`${id}-said`}
          placeholder={scope ? `Search ${clip(scope.name, 30)}: a lemma, a name, # for declarations…` : "Search every swarm: a lemma, a name, # for declarations…"}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" && hits.length) {
              e.preventDefault();
              focusHit(0);
            }
          }}
        />
        {loading && <span className={s.spin} aria-hidden="true" />}
        <kbd className={s.kbd} aria-hidden="true">
          /
        </kbd>
      </form>

      {asked && answer?.state !== "old" && answer?.state !== "bad" && (
        <div className={s.bar}>
          <div className={s.kinds} role="group" aria-label="What to find">
            {KINDS.map((k) => (
              <button key={k} type="button" aria-pressed={f.kind === k} className={s.kind} onClick={() => set({ kind: k })}>
                {KIND_LABEL[k]}
                {counts && count(k) && <span>{count(k)}</span>}
              </button>
            ))}
          </div>
          {(f.kind === "code" || f.kind === "decls") && answer?.state === "ok" && (
            <div className={s.filters}>
              {f.kind === "code" && (langs.length > 1 || f.lang) ? (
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
          {f.kind === "decls" && res && (
            <DeclFilters
              kinds={res.decl_kinds ?? {}}
              holders={res.holders ?? []}
              kind={f.declKind}
              holder={f.holder}
              counting={counting}
              onKind={(declKind) => set({ declKind })}
              onHolder={(holder) => set({ holder })}
            />
          )}
        </div>
      )}

      <p id={`${id}-said`} className={s.said} aria-live="polite">
        {said}
        {res && asked && (
          <span className={s.cover}>
            {f.kind === "code" || f.kind === "decls"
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
              {clip(x.name, 30)} <span>{(countOf(x.counts, f.kind) ?? 0).toLocaleString("en-US")}</span>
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
      {asked && answer?.state === "nodecls" && <NoDecls q={f.q} className={`card empty-state ${s.state}`} onCode={() => set({ kind: "code" })} />}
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
            {KINDS.some((k) => k !== f.kind && (countOf(res.counts, k) ?? 0) > 0)
              ? `Try ${KINDS.filter((k) => k !== f.kind && (countOf(res.counts, k) ?? 0) > 0)
                  .map((k) => `${KIND_LABEL[k]} (${count(k)})`)
                  .join(" or ")}, or fewer words.`
              : f.lang || f.path || f.repo || (f.kind === "decls" && (f.declKind || f.holder))
                ? "Try without the filters, or fewer words."
                : "Every word must match. Try fewer words, part of a name, or a phrase in quotes."}
          </p>
        </div>
      )}
      {hits.length > 0 && (
        <ol ref={list} className={`${s.hits}${loading ? ` ${s.stale}` : ""}`} onKeyDown={onListKey} aria-label="Hits">
          {hits.map((h, i) => {
            const w = h.swarm ?? scope!;
            return (
              <li key={hitKey(h)}>
                {h.kind === "code" ? (
                  <CodeHit h={h} w={w} refOf={refOf} i={i} />
                ) : h.kind === "decl" && h.symbol ? (
                  <DeclHit h={h} w={w} refOf={refOf} i={i} counting={countingUses} />
                ) : h.kind === "task" ? (
                  <TaskHit h={h} w={w} i={i} />
                ) : (
                  <TalkHit h={h} w={w} i={i} />
                )}
              </li>
            );
          })}
        </ol>
      )}
      {cursor && hits.length > 0 && (
        <div className={s.moreRow}>
          <button type="button" className="btn btn-sm" onClick={showMore} disabled={paging}>
            {paging ? "Loading…" : `Show more (${hits.length.toLocaleString("en-US")} of ${res ? many(res.total) : ""})`}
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
          <dt>
            <kbd>#</kbd> and a name
          </dt>
          <dd>finds declarations by name: theorems, lemmas, definitions and namespaces, by part or initials (cardLeH).</dd>
        </div>
        <div>
          <dt>Keys</dt>
          <dd>
            <kbd>/</kbd> to search, <kbd>↑</kbd> <kbd>↓</kbd> between hits, <kbd>↵</kbd> to open.
          </dd>
        </div>
      </dl>
    </div>
  );
}
