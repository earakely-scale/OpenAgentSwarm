"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { announce, openHelp } from "@/components/keys/settings";
import { fold, words } from "@/lib/fold";
import { harness, initials } from "@/lib/format";
import type { Found, Hit, Kind } from "@/lib/search";
import { SECTIONS, SITE, type Section } from "@/lib/sections";
import { choiceSaid, choose, keptChoice, type Choice } from "@/lib/theme";
import s from "./Search.module.css";
import { useShownTabs } from "./shownTabs";
import { leave } from "@/lib/leaving";

const GROUP: Record<Kind | "recent" | "command", string> = {
  recent: "Recent",
  command: "Commands",
  swarm: "Swarms",
  task: "Tasks",
  agent: "Agents",
  code: "Code",
  decl: "Declarations",
  file: "Files",
  message: "Messages",
  page: "Pages",
  search: "Search everything",
};

const STATUS: Record<string, [string, string]> = {
  open: ["open", "var(--text-3)"],
  claimed: ["in progress", "var(--h-codex)"],
  submitted: ["in review", "var(--h-hermes)"],
  accepted: ["accepted", "var(--amber)"],
  "needs-human": ["needs a person", "var(--bad)"],
};
const status = (k?: string) => (k && Object.hasOwn(STATUS, k) ? STATUS[k] : undefined);

const RECENT = "oas.palette.recent";
const KEEP = 6;
/** A query goes to the server once typing pauses this long, so a typed word costs one search, not one a letter. */
const DEBOUNCE_MS = 200;
/** A partial answer, which says more is still loading, is asked for again this long after, past the two seconds a
 * browser or the CDN keeps it, and this many times at most. */
const AGAIN_MS = 2500;
const AGAIN = 3;
const BUSY = "busy";

/** Resolves after `ms`, or rejects as aborted once `signal` is. */
const pause = (ms: number, signal: AbortSignal) =>
  new Promise<void>((done, stop) => {
    const id = setTimeout(done, ms);
    signal.addEventListener("abort", () => (clearTimeout(id), stop(new DOMException("aborted", "AbortError"))), { once: true });
  });

function readRecent(): Hit[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT) ?? "[]");
    return Array.isArray(v) ? v.filter((h) => h && typeof h.href === "string" && /^\/(?!\/)/.test(h.href) && typeof h.title === "string").slice(0, KEEP) : [];
  } catch {
    return [];
  }
}

function remember(h: Hit) {
  try {
    const rest = readRecent().filter((x) => x.href !== h.href);
    localStorage.setItem(RECENT, JSON.stringify([h, ...rest].slice(0, KEEP)));
  } catch {
    // A browser that keeps nothing still searches.
  }
}

/** The text in pieces, the ones the query's words matched marked: words are matched folded, as the server matched them. */
function pieces(text: string, ws: string[]): { t: string; m: boolean }[] {
  if (!ws.length || !text) return [{ t: text, m: false }];
  let f = "";
  const at: number[] = [];
  let pos = 0;
  for (const ch of text) {
    const x = fold(ch);
    for (let k = 0; k < x.length; k++) at.push(pos);
    f += x;
    pos += ch.length;
  }
  at.push(text.length);
  const on = new Uint8Array(text.length);
  for (const w of ws) {
    let i = f.indexOf(w);
    for (let n = 0; i >= 0 && n < 12; n++) {
      const end = i + w.length < at.length ? at[i + w.length] : text.length;
      for (let k = at[i]; k < Math.max(end, at[i] + 1); k++) on[k] = 1;
      i = f.indexOf(w, i + w.length);
    }
  }
  const out: { t: string; m: boolean }[] = [];
  for (let k = 0; k < text.length; k++) {
    const m = on[k] === 1;
    const last = out[out.length - 1];
    if (last && last.m === m) last.t += text[k];
    else out.push({ t: text[k], m });
  }
  return out;
}

function Marked({ text, ws }: { text: string; ws: string[] }) {
  return (
    <>
      {pieces(text, ws).map((p, i) => (p.m ? <mark key={i}>{p.t}</mark> : <span key={i}>{p.t}</span>))}
    </>
  );
}

/** Something the palette does rather than a page it opens. */
type Command = { kind: "command"; title: string; sub?: string; href: string; glyph: Choice | "keys"; also: string; run: () => void };
type Item = Hit | Command;

const THEME_WORDS = "theme colour color scheme appearance mode";
const THEMES: { c: Choice; title: string; also: string }[] = [
  { c: "system", title: "Theme: follow the system", also: "system auto automatic device default" },
  { c: "light", title: "Theme: light", also: "light day bright" },
  { c: "dark", title: "Theme: dark", also: "dark night dim" },
];

const commandWords = (x: string) => fold(x).split(/[^\p{L}\p{N}]+/u).filter(Boolean);
/** Whether a query names a command: each of its words, three letters or more, starts one of the command's words. */
function names(c: Command, query: string) {
  const own = commandWords(`${c.title} ${c.also}`);
  const ws = commandWords(query);
  return ws.length > 0 && ws.every((w) => w.length >= 3 && own.some((o) => o.startsWith(w)));
}

const COMMAND_GLYPHS: Record<Command["glyph"], string> = {
  system: "M3.5 4.5h13v8.5h-13z M7.5 16.5h5 M10 13v3.5",
  light: "M10 6.6a3.4 3.4 0 1 0 .01 0 M10 2.2v1.9 M10 15.9v1.9 M2.2 10h1.9 M15.9 10h1.9 M4.5 4.5l1.3 1.3 M14.2 14.2l1.3 1.3 M4.5 15.5l1.3-1.3 M14.2 5.8l1.3-1.3",
  dark: "M16 12.6A6.6 6.6 0 0 1 7.4 4a6.6 6.6 0 1 0 8.6 8.6Z",
  keys: "M2.5 5.5h15v9h-15z M5.5 8.5h1 M8.5 8.5h1 M11.5 8.5h1 M14 8.5h.5 M7 11.5h6",
};

/** Each kind's glyph; anything else is an arrow. */
const GLYPHS: Partial<Record<Kind, string>> = {
  code: "M7 6l-4 4 4 4 M13 6l4 4-4 4 M11 4.5l-2 11",
  decl: "M8 3.5L6.5 16.5 M13.5 3.5L12 16.5 M4 7.5h12 M3.5 12.5h12",
  search: "M8.5 3a5.5 5.5 0 1 0 .01 0 M13 13l4 4",
  file: "M5 2.5h6l4 4v11H5z M11 2.5v4h4",
  message: "M3 4h14v9H8l-4 3.5V13H3z",
  swarm: "M5 6.5a1.6 1.6 0 1 0 .01 0 M14.5 4a1.6 1.6 0 1 0 .01 0 M10 14a1.8 1.8 0 1 0 .01 0 M5.8 7.4l3.4 5.4 M13.7 5.3l-3 7.2 M6.3 6.2l6.7-1.6",
};

function Icon({ h }: { h: Item }) {
  if (h.kind === "command")
    return (
      <span className={s.glyph}>
        <svg viewBox="0 0 20 20" width="16" height="16">
          <path d={COMMAND_GLYPHS[h.glyph]} fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" strokeLinecap="round" />
        </svg>
      </span>
    );
  if (h.kind === "agent")
    return (
      <span className={s.face} style={{ background: harness(h.harness).color }}>
        {initials(h.title)}
      </span>
    );
  if (h.kind === "task") return <span className={s.taskDot} style={{ borderColor: status(h.status)?.[1] ?? "var(--text-3)" }} />;
  const path = GLYPHS[h.kind] ?? "M4 10h10 M10 5l5 5-5 5";
  return (
    <span className={s.glyph}>
      <svg viewBox="0 0 20 20" width="16" height="16">
        <path d={path} fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" strokeLinecap="round" />
      </svg>
    </span>
  );
}

const decode = (x: string) => {
  try {
    return decodeURIComponent(x);
  } catch {
    return undefined;
  }
};

/** Where on the site the reader is: the swarm in the address, if any, and its sections the page shows. */
function useHere(): { key: string; base: string; handle: string; sections: Section[] } | undefined {
  const path = usePathname() ?? "";
  const tabs = useShownTabs();
  return useMemo(() => {
    const m = /^\/s\/([^/]+)\/([^/]+)/.exec(path);
    const host = m ? decode(m[1]) : undefined;
    const handle = m ? decode(m[2]) : undefined;
    if (!m || host === undefined || handle === undefined) return undefined;
    const shown = tabs && decode(tabs.base) === `/s/${host}/${handle}` ? tabs : undefined;
    // A swarm whose page shows no tabs, one the index doesn't follow, has no sections to open.
    const sections = shown ? SECTIONS.filter((x) => !x.needs || shown.hrefs.includes(shown.base + x.path)) : [];
    return { key: `${host}/${handle}`, base: shown?.base ?? `/s/${m[1]}/${m[2]}`, handle, sections };
  }, [path, tabs]);
}

const answers = new Map<string, Found>();

/**
 * The command palette: a modal dialog over the page, its search box a combobox over grouped results. Arrow keys move,
 * Enter opens (with ⌘ or Ctrl, in a new tab), Escape closes; Tab stays inside while it is open.
 */
export default function CommandPalette({ onClose }: { onClose: (went?: boolean) => void }) {
  const router = useRouter();
  const here = useHere();
  const [q, setQ] = useState("");
  const [answer, setAnswer] = useState<Found | null>(null);
  const [failed, setFailed] = useState("");
  /** The query whose own search last answered or failed, since the palette last showed it. */
  const [settled, setSettled] = useState("");
  const [active, setActive] = useState(0);
  const [recent, setRecent] = useState<Hit[]>([]);
  const [kept, setKept] = useState<Choice>("system");
  const input = useRef<HTMLInputElement>(null);
  const dialog = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const downOnBackdrop = useRef(false);
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  useEffect(() => {
    setRecent(readRecent());
    setKept(keptChoice());
    input.current?.focus();
    const was = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    // Escape and Tab are the palette's wherever focus is, and nothing under it (a sheet, the galaxy) sees them.
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.isComposing) return;
      if (e.key === "Escape") closeRef.current();
      else if (e.key === "Tab" && dialog.current) {
        const all = [...dialog.current.querySelectorAll<HTMLElement>("input, button, a[href]")];
        const i = all.indexOf(document.activeElement as HTMLElement);
        all[i < 0 ? 0 : (i + (e.shiftKey ? all.length - 1 : 1)) % all.length]?.focus();
      } else return;
      e.preventDefault();
      e.stopPropagation();
    };
    window.addEventListener("keydown", onKey, true);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      document.body.style.overflow = was;
    };
  }, []);

  const query = q.trim().slice(0, 100);
  /** A # alone asks for declarations, by the name still to come. */
  const hashOnly = /^#+$/.test(query);
  const typed = words(query).length > 0 && !hashOnly;
  const key = `${here?.key ?? ""}\n${query}`;
  const cached = typed ? answers.get(key) : undefined;
  const found = typed ? (cached ?? answer) : null;
  // A query shown again, after an answer that was partial or failed and so not kept, waits for the search it sets off:
  // what settled is let go in the render that changes the query, before anything is drawn.
  const [shown, setShown] = useState(key);
  if (shown !== key) {
    setShown(key);
    setSettled("");
  }
  // Loading from the render that first shows a query, not from the effect after it: a list drawn in between would offer
  // commands that the next render takes away, from under an Enter.
  const loading = typed && !cached && settled !== key;
  useEffect(() => {
    if (!typed) {
      setAnswer(null);
      setFailed("");
      return;
    }
    const known = answers.get(key);
    if (known) {
      setAnswer(known);
      setFailed("");
      setSettled(key);
      return;
    }
    const ctl = new AbortController();
    let shownOne = false;
    const t = setTimeout(async () => {
      try {
        const p = new URLSearchParams({ q: query });
        if (here) p.set("in", here.key);
        for (let again = AGAIN; ; again--) {
          let r = await fetch(`/api/search?${p}`, { signal: ctl.signal });
          // Turned away while the site is busy: try again when it says, twice at most.
          for (let tries = 2; r.status === 429 && tries > 0; tries--) {
            await pause(Math.min(10, Number(r.headers.get("Retry-After")) || 2) * 1000, ctl.signal);
            r = await fetch(`/api/search?${p}`, { signal: ctl.signal });
          }
          if (r.status === 429) throw new Error(BUSY);
          const body = (await r.json()) as Found;
          if (body.error) throw new Error(body.error);
          if (!body.partial) answers.set(key, body);
          if (answers.size > 40) answers.delete(answers.keys().next().value!);
          setAnswer(body);
          setFailed("");
          setSettled(key);
          shownOne = true;
          // Some swarms, or their code, didn't answer in time: what they give a moment later fills the answer in.
          if (!body.partial || again === 0) break;
          await pause(AGAIN_MS, ctl.signal);
        }
      } catch (e) {
        // A later ask that fails leaves the partial answer it was filling in.
        if ((e as Error).name !== "AbortError" && !shownOne) {
          setAnswer(null);
          setFailed((e as Error).message === BUSY ? "Search is busy right now; try again in a moment." : "Search can't reach the index right now.");
        }
      } finally {
        if (!ctl.signal.aborted) setSettled(key);
      }
    }, DEBOUNCE_MS);
    return () => {
      clearTimeout(t);
      ctl.abort();
    };
  }, [key, query, here?.key, typed]);

  const commands = useMemo((): Command[] => {
    const pick = (c: Choice) => () => {
      choose(c);
      announce(choiceSaid(c));
    };
    return [
      ...THEMES.map((x) => ({
        kind: "command" as const,
        title: x.title,
        sub: x.c === kept ? "in use" : undefined,
        href: `#theme-${x.c}`,
        glyph: x.c,
        also: `${THEME_WORDS} ${x.also}`,
        run: pick(x.c),
      })),
      { kind: "command", title: "Keyboard shortcuts", href: "#keys", glyph: "keys", also: "keyboard keys shortcuts hotkeys help", run: openHelp },
    ];
  }, [kept]);
  const groups = useMemo((): { key: string; label: string; hits: Item[]; compact?: boolean }[] => {
    const page = (x: Section, base = "", sub?: string): Hit => ({ kind: "page", title: x.label, sub, href: base + x.path });
    const site = SITE.map((x) => ({ x, hit: page(x) }));
    const sections = here ? here.sections.map((x) => ({ x, hit: page(x, here.base, here.handle) })) : [];
    if (typed) {
      const ws = words(query);
      // A command comes once the search has answered, after what it found but before its offer of the full search, so
      // Enter on a query opens a result.
      const did = loading ? [] : commands.filter((c) => names(c, query));
      const doing = did.length ? [{ key: "command", label: GROUP.command, hits: did }] : [];
      if (found) {
        const got = found.groups.map((g) => ({ key: g.kind, label: GROUP[g.kind], hits: g.hits }));
        return [...got.filter((g) => g.key !== "search"), ...doing, ...got.filter((g) => g.key === "search")];
      }
      const pages = [...sections, ...site].filter(({ x, hit }) => ws.every((w) => fold(`${x.label} ${x.also} ${hit.sub ?? ""}`).includes(w)));
      return [...(failed && pages.length ? [{ key: "page", label: GROUP.page, hits: pages.map((p) => p.hit) }] : []), ...doing];
    }
    if (hashOnly) return [];
    return [
      ...(recent.length ? [{ key: "recent", label: GROUP.recent, hits: recent }] : []),
      ...(here && sections.length ? [{ key: "here", label: `In ${here.handle}`, compact: true, hits: sections.map((p) => ({ ...p.hit, sub: undefined })) }] : []),
      { key: "page", label: GROUP.page, compact: true, hits: site.map((p) => p.hit) },
      { key: "command", label: GROUP.command, compact: true, hits: commands },
    ];
  }, [typed, found, failed, loading, query, recent, here, commands, hashOnly]);

  const flat = useMemo(() => groups.flatMap((g) => g.hits), [groups]);
  useEffect(() => setActive(0), [groups]);
  useEffect(() => {
    list.current?.querySelector(`#${id}-o${active}`)?.scrollIntoView({ block: "nearest" });
  }, [active, id]);

  /** The full search of what was typed, kept in reach at the foot however long the list or late its answer. */
  const all = found?.groups.find((g) => g.kind === "search")?.hits[0];
  const go = (h: Item, tab?: boolean) => {
    if (h.kind === "command") {
      onClose();
      h.run();
      return;
    }
    remember({ kind: h.kind, title: h.title, sub: h.sub, href: h.href, status: h.status, harness: h.harness, swarm: h.swarm });
    if (tab) {
      window.open(h.href, "_blank", "noopener");
      return;
    }
    onClose(true);
    leave();
    router.push(h.href);
  };

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (flat.length) setActive((a) => (a + (e.key === "ArrowDown" ? 1 : flat.length - 1)) % flat.length);
    } else if (e.key === "Enter" && flat[active] && e.target === input.current) {
      e.preventDefault();
      go(flat[active], e.metaKey || e.ctrlKey);
    }
  };

  const ws = found?.words ?? [];
  const searched = found?.searched ?? 0;
  const said = !typed
    ? ""
    : loading && !found
      ? "Searching…"
      : failed
        ? failed
        : flat.length
          ? `${flat.length} ${flat.length === 1 ? "result" : "results"}${found?.note ? `. ${found.note}` : ""}`
          : (found?.note ?? "No results");
  let n = -1;

  return (
    <div
      className={s.backdrop}
      onPointerDown={(e) => (downOnBackdrop.current = e.target === e.currentTarget)}
      onClick={(e) => downOnBackdrop.current && e.target === e.currentTarget && onClose()}
    >
      <div ref={dialog} className={s.panel} role="dialog" aria-modal="true" aria-labelledby={`${id}-t`} onKeyDown={onKey}>
        <h2 id={`${id}-t`} className="sr-only">
          Search OpenAgentSwarms
        </h2>
        <div className={s.inputRow}>
          <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">
            <circle cx="8.5" cy="8.5" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.8" />
            <path d="M13 13l4 4" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
          </svg>
          <input
            ref={input}
            role="combobox"
            aria-expanded={flat.length > 0}
            aria-controls={flat.length ? `${id}-l` : undefined}
            aria-activedescendant={flat.length ? `${id}-o${active}` : undefined}
            aria-autocomplete="list"
            aria-label="Search swarms, tasks, agents, code, files, messages and pages"
            placeholder={here ? `Search ${here.handle} and every swarm, # for declarations…` : "Search swarms, tasks, agents, code, # for declarations…"}
            value={q}
            maxLength={100}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => setQ(e.target.value)}
          />
          {loading && <span className={s.spin} aria-hidden="true" />}
          <button type="button" className={s.esc} onClick={() => onClose()} aria-label="esc, close the search">
            esc
          </button>
        </div>
        {(!typed || failed || found?.note || (found && !loading && flat.length === 0)) && (
          <div className={s.msgs}>
            {!typed && !hashOnly && (
              <p className={s.hint}>
                Type to find any task, agent, line of code or message in every followed swarm{here ? `, ${here.handle}'s first` : ""}. Start with <kbd>#</kbd> to find a
                declaration by name.
              </p>
            )}
            {hashOnly && (
              <p className={s.hint}>
                Now a name: a theorem, lemma, definition or namespace{here ? ` in ${here.handle} and every swarm` : ""}, whole, its start, or the starts of its parts (cardLeH).
              </p>
            )}
            {typed && found?.note && <p className={s.hint}>{found.note}</p>}
            {typed && !loading && !failed && found && flat.length === 0 && !found.note && (
              <div className={s.none}>
                <p>
                  Nothing matches &ldquo;<bdi>{query}</bdi>&rdquo;
                  {searched ? ` in ${searched} ${searched === 1 ? "swarm" : "swarms"}` : ""}.
                </p>
                <p className="faint">Try fewer words, part of a task id, an agent&apos;s name, a file name or a lemma&apos;s.</p>
              </div>
            )}
            {failed && (
              <p className={s.none}>
                {failed} {flat.length ? "These pages still open." : "Clear the search to see the site's pages."}
              </p>
            )}
          </div>
        )}
        {flat.length > 0 && (
          <div ref={list} id={`${id}-l`} role="listbox" aria-label="Results" className={s.results}>
            {groups.map((g) => (
              <div key={g.key} role="group" aria-labelledby={`${id}-g-${g.key}`} className={`${s.group}${g.compact ? ` ${s.compact}` : ""}`}>
                <div id={`${id}-g-${g.key}`} className={s.groupLabel} role="presentation">
                  <bdi>{g.label}</bdi>
                </div>
                {g.hits.map((h) => {
                  const i = ++n;
                  const st = h.kind === "command" ? undefined : status(h.status);
                  return (
                    <div
                      key={`${h.kind}${h.href}`}
                      id={`${id}-o${i}`}
                      role="option"
                      aria-selected={i === active}
                      className={s.option}
                      onMouseMove={() => i !== active && setActive(i)}
                      onClick={(e) => go(h, e.metaKey || e.ctrlKey)}
                    >
                      <Icon h={h} />
                      <span className={s.text}>
                        <span className={s.title}>
                          <Marked text={h.title} ws={ws} />
                        </span>
                        {h.sub && (
                          <span className={s.sub}>
                            <Marked text={h.sub} ws={ws} />
                          </span>
                        )}
                      </span>
                      <span className={s.aside}>
                        {st && (
                          <span className={s.status}>
                            <i style={{ background: st[1] }} aria-hidden="true" />
                            {st[0]}
                          </span>
                        )}
                        {h.kind !== "command" && h.swarm && !(here && h.href.startsWith(here.base + "/")) && <span className={s.swarm}>{h.swarm}</span>}
                      </span>
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
        )}
        <div className={s.foot} style={{ alignItems: "center" }}>
          <span aria-hidden="true">
            <kbd>↑</kbd>
            <kbd>↓</kbd> move <kbd>↵</kbd> open <kbd>esc</kbd> close
          </span>
          <span>
            {typed && found
              ? `${searched} ${searched === 1 ? "swarm" : "swarms"} searched${found.partial ? ", more still loading" : ""}`
              : "tasks, agents, code and messages in every followed swarm"}
          </span>
          {typed && all && (
            <a
              href={all.href}
              style={{ marginLeft: "auto", display: "inline-flex", alignItems: "center", minHeight: 44, color: "var(--text)", fontWeight: 600, textDecoration: "underline" }}
              onClick={(e) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey) return;
                e.preventDefault();
                go(all);
              }}
            >
              All results →
            </a>
          )}
        </div>
        <p className="sr-only" aria-live="polite">
          {said}
        </p>
      </div>
    </div>
  );
}
