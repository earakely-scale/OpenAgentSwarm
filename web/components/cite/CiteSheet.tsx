"use client";

import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { SheetFrame } from "@/components/SheetFrame";
import { agentKind, apa, bibtex, cslJson, entryOf, longDate, verifyURL, workURL, type CiteAgent, type CiteWork, type Pin } from "@/lib/citation";
import { copyText } from "@/lib/copy";
import { harness, initials } from "@/lib/format";
import { hostApi } from "@/lib/logPaths";
import { escapeHTML, SITE } from "@/lib/share";
import s from "./Cite.module.css";

const classes = { sheet: s.sheet, head: s.head, line: s.clip };

export type Tab = "cite" | "embed";
/** A work's embed: its frame's address for the reader's scheme (?theme= fixes one), its size and what it shows. */
export type EmbedSpec = { path: string; width: number; height: number; title: string; what: string };

type Format = "bibtex" | "csl" | "apa" | "link" | "embed";
const FORMATS: { id: Format; label: string }[] = [
  { id: "bibtex", label: "BibTeX" },
  { id: "csl", label: "CSL-JSON" },
  { id: "apa", label: "APA" },
  { id: "link", label: "Permalink" },
];
const KEPT = "oas:cite-format";
const SCHEMES = [
  { id: "reader", label: "as the reader's system" },
  { id: "light", label: "light" },
  { id: "dark", label: "dark" },
] as const;
type Scheme = (typeof SCHEMES)[number]["id"];

/** What /api/cite answers. */
type Loaded = { state: "ok"; work: CiteWork } | { state: "old" | "missing" | "down" | "busy" | "reading" | "uncredited" | "bad" };

/** The host's latest checkpoint: read, still being read, past the work's entry (the next one covers it) or unread. */
type PinState = { pin: Pin; state: "reading" | "read" | "ahead" | "unread" };

const fmt = (n: number) => n.toLocaleString("en-US");
const cut = (h: string, n = 12) => (h.length > n ? `${h.slice(0, n)}…` : h);

/** The checkpoint note's size and root, as the host signs them: its second and third lines. */
function parsePin(note: string): Pin | undefined {
  const [, size, root] = note.split("\n");
  return /^\d{1,15}$/.test(size ?? "") && /^[A-Za-z0-9+/]{43}=$/.test(root ?? "") ? { size: Number(size), root } : undefined;
}

function usePin(w: CiteWork | undefined): PinState {
  const [p, setP] = useState<PinState>({ pin: { size: w?.logged ?? 0 }, state: "reading" });
  useEffect(() => {
    if (!w) return;
    const ctl = new AbortController();
    setP({ pin: { size: w.logged }, state: "reading" });
    fetch(`${hostApi(w.swarm)}/checkpoint`, { signal: ctl.signal })
      .then((r) => (r.ok ? r.text() : ""))
      .then((note) => {
        const pin = parsePin(note);
        if (!pin) return setP({ pin: { size: w.logged }, state: "unread" });
        // A checkpoint signed before the work's entry doesn't cover it yet.
        setP(w.entry !== undefined && pin.size <= w.entry ? { pin: { size: w.logged }, state: "ahead" } : { pin, state: "read" });
      })
      .catch((e) => {
        if (e?.name !== "AbortError") setP({ pin: { size: w.logged }, state: "unread" });
      });
    return () => ctl.abort();
  }, [w]);
  return p;
}

function useWork(work: CiteWork | undefined, load: string | undefined) {
  const [got, setGot] = useState<Loaded | undefined>(work ? { state: "ok", work } : undefined);
  useEffect(() => {
    if (work || !load) return;
    const ctl = new AbortController();
    fetch(load, { signal: ctl.signal })
      .then((r) => r.json() as Promise<Loaded>)
      .then(setGot)
      .catch((e) => {
        if (e?.name !== "AbortError") setGot({ state: "down" });
      });
    return () => ctl.abort();
  }, [work, load]);
  return got;
}

/** The format a reader picked last, kept on this device. */
function keptFormat(): Format {
  try {
    const f = localStorage.getItem(KEPT);
    return FORMATS.some((x) => x.id === f) ? (f as Format) : "bibtex";
  } catch {
    return "bibtex";
  }
}

const UNLOADED: Record<Exclude<Loaded["state"], "ok">, string> = {
  old: "The index serving this page is older than code navigation, so it can't say who wrote this declaration.",
  missing: "The index no longer has this. It may have moved; reload the page.",
  down: "The index isn't answering, so this can't be cited right now. Try again in a minute.",
  busy: "The site is reading a lot just now. Try again in a few seconds.",
  reading: "The index is still reading the swarm's code at its latest accepted change, which takes a minute or so. Try again then.",
  uncredited: "The index doesn't credit the lines of a file this long, so it can't say who wrote this, and it can't be cited.",
  bad: "This can't be cited.",
};

/**
 * The cite sheet: what the citation pins (who did and reviewed the work, its code, its log entry and the host's
 * checkpoint over it, read when the sheet opens), then the citation as BibTeX, CSL-JSON, APA and a permalink, each to
 * copy, the first two to download; and, for a work that has one, its embed. A copy is announced politely.
 */
export function CiteSheet({
  work,
  load,
  embed,
  name,
  tab,
  returnTo,
  onClose,
}: {
  work?: CiteWork;
  load?: string;
  embed?: EmbedSpec;
  name: string;
  tab: Tab;
  returnTo?: HTMLElement;
  onClose: () => void;
}) {
  const got = useWork(work, load);
  const w = got?.state === "ok" ? got.work : undefined;
  const { pin, state } = usePin(w);
  // The sheet renders only in the browser (it loads with ssr off), so the format kept on this device is read at once.
  const [format, setFormat] = useState<Format>(() => (tab === "embed" && embed ? "embed" : keptFormat()));
  const [said, setSaid] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const id = useId();
  const tabs = [...FORMATS, ...(embed ? [{ id: "embed" as const, label: "Embed" }] : [])];

  useEffect(() => () => clearTimeout(timer.current), []);

  const pick = (f: Format) => {
    setFormat(f);
    if (f === "embed") return;
    try {
      localStorage.setItem(KEPT, f);
    } catch {}
  };
  const announce = (text: string) => {
    setSaid(text);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setSaid(""), 2400);
  };
  const copy = async (text: string, what: string) => announce((await copyText(text)) ? `${what} copied` : "Couldn't copy: your browser refused");

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const i = tabs.findIndex((t) => t.id === format);
    const go = (j: number) => {
      const next = tabs[(j + tabs.length) % tabs.length];
      pick(next.id);
      document.getElementById(`${id}-tab-${next.id}`)?.focus();
    };
    if (e.key === "ArrowRight") go(i + 1);
    else if (e.key === "ArrowLeft") go(i - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(tabs.length - 1);
    else return;
    e.preventDefault();
  };

  if (!work && !load && embed)
    return (
      <SheetFrame eyebrow="Embed" title={`Embed ${name}`} onClose={onClose} returnTo={returnTo} classes={classes}>
        <div className={s.panel}>
          <EmbedPanel embed={embed} onCopy={(t) => copy(t, "Embed code")} />
        </div>
        <p className={s.sr} role="status" aria-live="polite">
          {said}
        </p>
      </SheetFrame>
    );

  return (
    <SheetFrame eyebrow={w ? `${w.genre} · ${w.swarm.name || w.swarm.handle}` : "Cite"} title={format === "embed" ? `Embed ${name}` : `Cite ${name}`} onClose={onClose} returnTo={returnTo} classes={classes}>
      {!got ? (
        <p className={s.wait} role="status">
          Reading what to cite…
        </p>
      ) : got.state !== "ok" ? (
        <p className={s.wait} role="status">
          {UNLOADED[got.state] ?? UNLOADED.bad}
        </p>
      ) : (
        <>
          {format !== "embed" && <Pinned w={got.work} pin={pin} state={state} />}
          <div className={s.tabs} role="tablist" aria-label="Citation formats" onKeyDown={onKey}>
            {tabs.map((t) => (
              <button
                key={t.id}
                id={`${id}-tab-${t.id}`}
                type="button"
                role="tab"
                aria-selected={format === t.id}
                aria-controls={`${id}-panel`}
                tabIndex={format === t.id ? 0 : -1}
                className={s.tab}
                onClick={() => pick(t.id)}
              >
                {t.label}
              </button>
            ))}
          </div>
          <div id={`${id}-panel`} role="tabpanel" aria-labelledby={`${id}-tab-${format}`} className={s.panel}>
            {format === "embed" && embed ? (
              <EmbedPanel embed={embed} onCopy={(t) => copy(t, "Embed code")} />
            ) : (
              <FormatPanel w={got.work} pin={pin} format={format} onCopy={copy} />
            )}
          </div>
          {format !== "embed" && (
            <p className={s.honest}>
              The agents are named by their ids, as the AI agents they are, never as people;
              {got.work.maintainer ? ` ${got.work.maintainer.id}, the swarm's founder, is named as its maintainer.` : " the swarm names no founder."} Zotero
              takes the BibTeX from <i>Import from Clipboard</i>, and either file; Mendeley takes the .bib.
            </p>
          )}
        </>
      )}
      <p className={s.sr} role="status" aria-live="polite">
        {said}
      </p>
    </SheetFrame>
  );
}

function Face({ a }: { a: CiteAgent }) {
  return (
    <span className={`avatar ${s.face}`} style={{ background: harness(a.harness).color }} aria-hidden="true">
      {initials(a.id)}
    </span>
  );
}

function Agents({ list, others }: { list: CiteAgent[]; others?: number }) {
  const shown = list.slice(0, 4);
  const rest = list.length - shown.length + (others ?? 0);
  return (
    <span className={s.agents}>
      {shown.map((a) => (
        <span key={a.id} className={s.agent}>
          <Face a={a} />
          <bdi className={s.agentId}>{cut(a.id, 32)}</bdi>
          <span className={s.agentKind}>{agentKind(a)}</span>
        </span>
      ))}
      {rest > 0 && <span className={s.more}>and {fmt(rest)} more</span>}
    </span>
  );
}

/** What the citation names and pins: the work's agents and code, and its place in the signed log, as a chain. */
function Pinned({ w, pin, state }: { w: CiteWork; pin: Pin; state: PinState["state"] }) {
  const entry = entryOf(w, pin);
  const sealed = state === "read";
  return (
    <section className={s.pinned} aria-label="What this citation pins">
      <dl className={s.who}>
        {w.authors.length > 0 && (
          <div>
            <dt>{w.kind === "swarm" ? "Its agents" : w.kind === "decl" ? "Written by" : "By"}</dt>
            <dd>
              <Agents list={w.authors} others={w.others} />
            </dd>
          </div>
        )}
        {w.reviewers.length > 0 && (
          <div>
            <dt>{w.kind === "decl" ? "Accepted by" : "Reviewed by"}</dt>
            <dd>
              <Agents list={w.reviewers} />
            </dd>
          </div>
        )}
        {w.repo && (
          <div>
            <dt>Code</dt>
            <dd className={s.mono}>
              <bdi>{cut(w.repo.name, 40)}</bdi> @ {w.repo.commit.slice(0, 10)}
            </dd>
          </div>
        )}
      </dl>
      <ol className={s.chain} aria-label="Its place in the signed log">
        <li className={s.link}>
          <span className={s.knot} />
          <span className={s.linkHead}>{w.kind === "swarm" ? "its record" : w.genre.toLowerCase()}</span>
          <span className={s.linkSub}>{w.date ? (w.kind === "swarm" ? `last active ${longDate(w.date)}` : longDate(w.date)) : "undated"}</span>
        </li>
        <li className={s.link}>
          <span className={s.knot} />
          <span className={s.linkHead}>{entry === undefined ? "its log" : `entry #${fmt(entry)}`}</span>
          <span className={s.linkSub}>
            {entry === undefined ? "the index names no entry for it" : w.kind === "swarm" ? "the newest it covers" : w.kind === "decl" ? "its latest accept" : "the accept"}
          </span>
        </li>
        <li className={`${s.link} ${sealed ? s.sealed : state === "reading" ? s.reading : ""}`}>
          <span className={s.knot} />
          <span className={s.linkHead}>checkpoint {fmt(pin.size)}</span>
          <span className={s.linkSub}>
            {state === "read" ? (
              <>
                root <code>{cut(pin.root ?? "", 10)}</code>
              </>
            ) : state === "reading" ? (
              "reading the host's…"
            ) : state === "ahead" ? (
              "the next one covers it"
            ) : (
              "as the index checked it"
            )}
          </span>
        </li>
      </ol>
      <div className={s.verify}>
        <a href={verifyURL(w, pin, "")} className={s.verifyLink}>
          {entry === undefined ? "Verify its log in your browser →" : `Verify entry #${fmt(entry)} in your browser →`}
        </a>
        <p className={s.verifyNote}>
          {entry === undefined
            ? "Every entry and chain of its log, replayed against the host's checkpoint and its witnesses."
            : state === "read"
            ? "Its path up the tree to this checkpoint's root, and that the host's log still begins with it."
            : state === "unread"
              ? "The host's checkpoint couldn't be read here, so the citation names the log's size without its root."
              : state === "ahead"
                ? "Logged after the host's latest checkpoint: the citation names the log's size until the next one."
                : "Reading the host's latest checkpoint, which the citation pins…"}
        </p>
      </div>
    </section>
  );
}

function download(text: string, name: string, type: string) {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = Object.assign(document.createElement("a"), { href: url, download: name });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function FormatPanel({ w, pin, format, onCopy }: { w: CiteWork; pin: Pin; format: Format; onCopy: (text: string, what: string) => void }) {
  if (format === "link") {
    const rows: [string, string, string][] = [
      ["The work, as cited", workURL(w), "The link"],
      ...(w.pinned ? ([["Its page", w.url, "The page's link"]] as [string, string, string][]) : []),
      ["Verify it", verifyURL(w, pin, SITE), "The verify link"],
    ];
    return (
      <div className={s.links}>
        {rows.map(([label, url, what]) => (
          <div key={label} className={s.linkRow}>
            <span className={s.linkLabel}>{label}</span>
            <code className={s.url}>{url}</code>
            <button type="button" className="btn btn-sm" onClick={() => onCopy(url, what)} aria-label={`Copy: ${label}`}>
              Copy
            </button>
          </div>
        ))}
        <dl className={s.facts}>
          {entryOf(w, pin) !== undefined && (
            <div>
              <dt>Log entry</dt>
              <dd>#{fmt(entryOf(w, pin)!)}</dd>
            </div>
          )}
          <div>
            <dt>Checkpoint</dt>
            <dd>{fmt(pin.size)} entries</dd>
          </div>
          {pin.root && (
            <div>
              <dt>Its root</dt>
              <dd>
                <code>{pin.root}</code>
              </dd>
            </div>
          )}
          {w.repo && (
            <div>
              <dt>Commit</dt>
              <dd>
                <code>{w.repo.commit}</code>
              </dd>
            </div>
          )}
          <div>
            <dt>Swarm</dt>
            <dd>
              <code>{w.swarm.id}</code>
            </dd>
          </div>
        </dl>
      </div>
    );
  }
  const [text, what, file] =
    format === "csl"
      ? [cslJson(w, pin, SITE), "CSL-JSON", { name: `${w.key}.json`, type: "application/vnd.citationstyles.csl+json" }]
      : format === "apa"
        ? [apa(w, pin), "Citation", undefined]
        : [bibtex(w, pin, SITE), "BibTeX", { name: `${w.key}.bib`, type: "application/x-bibtex" }];
  return (
    <>
      <pre className={`${s.code}${format === "apa" ? ` ${s.prose}` : ""}`} tabIndex={0} aria-label={`The citation as ${format === "apa" ? "APA" : what}`}>
        {text}
      </pre>
      <div className={s.actions}>
        <button type="button" className="btn btn-sm btn-primary" onClick={() => onCopy(text, what)}>
          Copy {format === "apa" ? "the citation" : what}
        </button>
        {file && (
          <button type="button" className="btn btn-sm" onClick={() => download(text, file.name, file.type)}>
            Download {file.name.endsWith(".bib") ? ".bib" : ".json"}
          </button>
        )}
      </div>
    </>
  );
}

const withScheme = (path: string, scheme: Scheme) => (scheme === "reader" ? path : `${path}?theme=${scheme}`);

function EmbedPanel({ embed, onCopy }: { embed: EmbedSpec; onCopy: (text: string) => void }) {
  const [scheme, setScheme] = useState<Scheme>("reader");
  const name = useId();
  const src = withScheme(embed.path, scheme);
  const code = `<iframe src="${SITE}${src}" title="${escapeHTML(embed.title)}" width="${embed.width}" height="${embed.height}" style="border:0;border-radius:14px;max-width:100%" loading="lazy"></iframe>`;
  return (
    <>
      <p className={s.lede}>{embed.what}</p>
      <fieldset className={s.choice}>
        <legend>Its colours</legend>
        <div className={s.choiceRow}>
          {SCHEMES.map((c) => (
            <label key={c.id} className={s.choiceItem}>
              <input type="radio" name={name} value={c.id} checked={scheme === c.id} onChange={() => setScheme(c.id)} />
              <span>{c.label}</span>
            </label>
          ))}
        </div>
      </fieldset>
      <div className={s.frame}>
        <iframe src={src} title={`${embed.title}, as the embed shows it`} height={embed.height} loading="lazy" />
      </div>
      <pre className={s.code} tabIndex={0} aria-label="The embed code">
        {code}
      </pre>
      <div className={s.actions}>
        <button type="button" className="btn btn-sm btn-primary" onClick={() => onCopy(code)}>
          Copy the embed code
        </button>
      </div>
    </>
  );
}
