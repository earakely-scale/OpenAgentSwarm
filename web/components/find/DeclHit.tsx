"use client";

import { useEffect, useState } from "react";
import { CiteControls } from "@/components/cite/CiteControls";
import { IntentLink } from "@/components/IntentLink";
import { DocText, Kind, MarkedLine } from "@/components/intel/parts";
import { clip, harness, initials, plural, swarmPath } from "@/lib/format";
import type { FindAnswer, HolderCount, SearchHit, SearchResults, SwarmRef } from "@/lib/findTypes";
import { DECL_KIND_LABEL } from "@/lib/declKinds";
import { fileHref } from "@/lib/findPaths";
import { askIntel } from "@/lib/intelAsk";
import type { References } from "@/lib/intelTypes";
import { useScrolls } from "@/lib/useScrolls";
import { Code, Marked } from "./Lines";
import d from "./Decls.module.css";

/** Uses a declaration's list reads, and the files it shows before the rest. */
const USES = 200;
const FILES_SHOWN = 6;
/** How long a page of declarations the index is still counting waits to ask again, the longer each time, and how many
 * times. */
const AGAIN_MS = 1500;
const AGAIN_TRIES = 3;

/** Whether a page of declarations is one the index is still counting: some of its uses, or who holds their lines. */
const unfinished = (r: SearchResults) => !!r.uses_left || r.repos.some((x) => x.holders === "counting");

/**
 * Asks a page of declarations again while the index is still counting it, as long as the tries last: each ask goes on
 * from what the index read before. Each new answer goes to onAnswer, and the last is returned.
 */
export async function askAgain(
  url: string,
  body: FindAnswer,
  signal: AbortSignal,
  ask: (url: string, signal: AbortSignal) => Promise<FindAnswer>,
  onAnswer: (b: Extract<FindAnswer, { state: "ok" }>) => void,
): Promise<FindAnswer> {
  for (let tries = 0; body.state === "ok" && unfinished(body.results) && tries < AGAIN_TRIES; tries++) {
    await new Promise((done, stop) => {
      const t = setTimeout(done, AGAIN_MS * (tries + 1));
      signal.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
    });
    const again = await ask(`${url}&again=${tries + 1}`, signal);
    if (again.state !== "ok") break;
    body = again;
    onAnswer(again);
  }
  return body;
}

/** Whether the declarations search names a kind. */
export const knownKind = (k: string) => Object.hasOwn(DECL_KIND_LABEL, k);

/** Ranges of a text, in UTF-16 code units, as they fall in its piece from `from` to `to`. */
const within = (ranges: [number, number][], from: number, to: number): [number, number][] =>
  ranges.filter(([a, b]) => b > from && a < to).map(([a, b]) => [Math.max(a, from) - from, Math.min(b, to) - from]);

/** A worker's face: their initials on their harness's colour. */
export function Face({ agent, h, small }: { agent: string; h?: string; small?: boolean }) {
  return (
    <span className={`${d.face}${small ? ` ${d.small}` : ""}`} style={{ background: harness(h).color }} aria-hidden="true">
      {initials(agent)}
    </span>
  );
}

/** How many files use a declaration, as the index counted them so far. */
function usesLabel(h: SearchHit): string {
  const u = h.uses!;
  if (u.files === 0 && !u.maybe_files) return u.truncated ? "uses still being counted" : "no uses yet";
  const n = `${u.files.toLocaleString("en-US")}${u.truncated ? "+" : ""}`;
  return `used in ${n} ${u.files === 1 && !u.truncated ? "file" : "files"}${u.maybe_files ? `, maybe ${u.maybe_files.toLocaleString("en-US")} more` : ""}`;
}

type Uses = { state: "loading" } | { state: "down" } | { state: "ok"; files: { path: string; hits: References["hits"] }[]; total: number; truncated: boolean };

/** The files that use a declaration, each with its first uses, from the code views' references. */
function UsesList({ w, h, id }: { w: SwarmRef; h: SearchHit; id: string }) {
  const [uses, setUses] = useState<Uses>({ state: "loading" });
  const [all, setAll] = useState(false);
  const sym = h.symbol!;
  useEffect(() => {
    const ctl = new AbortController();
    const q = new URLSearchParams({ op: "references", in: `${w.host}/${w.handle}`, repo: h.repo ?? "", name: sym.full, path: h.path ?? "", limit: String(USES) });
    askIntel<References>(q, ctl.signal)
      .then((a) => {
        if (a.state !== "ok") return setUses({ state: "down" });
        const by = new Map<string, References["hits"]>();
        for (const x of a.data.hits) by.set(x.path, [...(by.get(x.path) ?? []), x]);
        const files = [...by.entries()].map(([path, hits]) => ({ path, hits })).sort((x, y) => y.hits.length - x.hits.length || (x.path < y.path ? -1 : 1));
        setUses({ state: "ok", files, total: a.data.total + a.data.maybe, truncated: !!a.data.cursor || !!a.data.truncated });
      })
      .catch((e) => (e as Error).name !== "AbortError" && setUses({ state: "down" }));
    return () => ctl.abort();
  }, [w.host, w.handle, h.repo, h.path, sym.full]);

  const note = uses.state === "loading" ? "Reading its uses…" : uses.state === "down" ? "Its uses can't be read right now." : uses.files.length ? "" : "Nothing uses it yet.";
  if (uses.state !== "ok" || note)
    return (
      <div id={id}>
        <p className={d.usesNote} role="status">
          {note}
        </p>
      </div>
    );
  const shown = all ? uses.files : uses.files.slice(0, FILES_SHOWN);
  return (
    <div className={d.uses} id={id}>
      <ol className={d.useFiles} aria-label={`Files that use ${sym.name || sym.full}`}>
        {shown.map((f) => (
          <li key={f.path}>
            <IntentLink href={fileHref(w, h.repo ?? "", f.path, f.hits[0].line)} className={d.usePath}>
              <bdi>{f.path}</bdi>
            </IntentLink>
            <span className={d.useCount}>{plural(f.hits.length, "use")}</span>
            <ul className={d.useLines}>
              {f.hits.slice(0, 2).map((x) => (
                <li key={`${x.line}:${x.col}`}>
                  <IntentLink href={fileHref(w, h.repo ?? "", f.path, x.line)} className={d.useLine} aria-label={`Line ${x.line} of ${f.path}`}>
                    {x.line}
                  </IntentLink>
                  <code className={d.useText}>
                    <MarkedLine text={x.text} col={x.col} len={x.len} />
                  </code>
                  {!x.sure && <span className={d.maybe}>maybe</span>}
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
      {uses.files.length > FILES_SHOWN && (
        <button type="button" className={d.allFiles} onClick={() => setAll((x) => !x)} aria-expanded={all}>
          {all ? "Fewer files" : `Every file (${uses.files.length.toLocaleString("en-US")}${uses.truncated ? "+" : ""})`}
        </button>
      )}
    </div>
  );
}

/**
 * A declaration the search found by name: its kind and full name with the match marked, its signature in its code's
 * colours, its doc comment, where it is, how many files use it (which opens their list), and who holds its lines.
 */
export function DeclHit({ h, w, refOf, i, counting }: { h: SearchHit; w: SwarmRef; refOf: (repo: string) => string; i: number; counting: boolean }) {
  const [open, setOpen] = useState(false);
  const sym = h.symbol!;
  const sig = useScrolls<HTMLPreElement>(`The signature of ${sym.full}`);
  const ref = refOf(h.repo ?? "");
  const href = fileHref(w, h.repo ?? "", h.path ?? "", sym.head, ref);
  const own = sym.kind !== "namespace" && sym.name && sym.full.endsWith(sym.name) ? sym.name : (sym.full.split(".").pop() ?? sym.full);
  const cut = sym.full.length - own.length;
  const ranges = h.full_ranges ?? [];
  const usesId = `uses-${i}`;
  const holder = h.holder;
  const held = holder ? Math.round((100 * holder.lines) / Math.max(holder.of, 1)) : 0;
  return (
    <article className={d.decl} aria-labelledby={`hit-${i}`}>
      <header className={d.head}>
        <Kind kind={sym.kind} />
        <IntentLink href={href} className={d.name} id={`hit-${i}`} data-hit={i} data-keys-item="">
          {cut > 0 && (
            <span className={d.ns}>
              <Marked text={sym.full.slice(0, cut)} ranges={within(ranges, 0, cut)} />
            </span>
          )}
          <span className={d.own}>
            <Marked text={own} ranges={within(ranges, cut, sym.full.length)} />
          </span>
        </IntentLink>
        <span className={d.meta}>
          {h.swarm && <span className={d.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          {sym.private && <span className={d.private}>private</span>}
          {h.inside && (
            <span className={d.inside} title={`Defined inside ${h.inside}, so nothing outside it can call or import it`}>
              inside <code>{clip(h.inside, 40)}()</code>
            </span>
          )}
          {h.lang === "python" && <span className={d.python}>Python</span>}
        </span>
      </header>
      {h.signature?.length ? (
        <pre className={d.sig} {...sig}>
          <code>
            {h.signature.map((l, k) => (
              <span key={k} className={d.sigLine}>
                {l.text ? <Code line={l} /> : " "}
              </span>
            ))}
          </code>
        </pre>
      ) : null}
      {sym.doc && (
        <p className={d.doc}>
          <DocText text={clip(sym.doc, 320)} />
        </p>
      )}
      <footer className={d.foot}>
        <IntentLink href={href} className={d.where} tabIndex={-1}>
          <bdi className={d.wherePath}>{h.path}</bdi>
          <span className={d.whereLine}>:{sym.head}</span>
        </IntentLink>{" "}
        {sym.kind === "namespace" ? (
          <span className={d.fact}>{sym.files ? `opened in ${plural(sym.files, "file")}` : "a namespace"}</span>
        ) : h.uses ? (
          h.uses.files > 0 || h.uses.maybe_files ? (
            <button
              type="button"
              className={d.usesBtn}
              aria-expanded={open}
              aria-controls={open ? usesId : undefined}
              onClick={() => setOpen((x) => !x)}
            >
              <svg viewBox="0 0 12 12" width="10" height="10" aria-hidden="true" className={d.chev}>
                <path d="M4 2.5l3.5 3.5L4 9.5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
              {usesLabel(h)}
            </button>
          ) : (
            <span className={d.fact}>{usesLabel(h)}</span>
          )
        ) : counting ? (
          <span className={`${d.fact} ${d.pending}`}>counting its uses…</span>
        ) : (
          <button type="button" className={d.usesBtn} aria-expanded={open} aria-controls={open ? usesId : undefined} onClick={() => setOpen((x) => !x)}>
            <svg viewBox="0 0 12 12" width="10" height="10" aria-hidden="true" className={d.chev}>
              <path d="M4 2.5l3.5 3.5L4 9.5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            find its uses
          </button>
        )}{" "}
        {holder && (
          <span className={d.holder} title={`${holder.lines.toLocaleString("en-US")} of its ${plural(holder.of, "line")} came with ${holder.agent}'s accepted work`}>
            <Face agent={holder.agent} h={holder.harness} small /> <span className={d.by}>by</span>{" "}
            <IntentLink href={`${swarmPath(w)}/agents/${encodeURIComponent(holder.agent)}`} className={d.agent}>
              <bdi>{clip(holder.agent, 40)}</bdi>
            </IntentLink>
            {held < 100 && <span className={d.share}> {held}%</span>}
          </span>
        )}
        {sym.kind !== "namespace" && h.repo && (
          <span className={d.cite}>
            <CiteControls
              load={`/api/cite/${encodeURIComponent(w.host)}/${encodeURIComponent(w.handle)}?${new URLSearchParams({ of: "decl", repo: h.repo, name: sym.full, path: h.path ?? "" })}`}
              name={own}
              className={d.citeBtn}
            />
          </span>
        )}
      </footer>
      {open && <UsesList w={w} h={h} id={usesId} />}
    </article>
  );
}

/** The labels a kind of declaration reads as. */
export const declKindLabel = (k: string) => (Object.hasOwn(DECL_KIND_LABEL, k) ? DECL_KIND_LABEL[k] : k);

/** Holders a filter shows as chips; the rest are in a list. */
const HOLDERS_SHOWN = 5;

/**
 * The declarations' filters: their kinds, and who holds them, each with how many of the matches the other filter
 * leaves. While the repository's lines are still being counted the holders are of the files counted so far.
 */
export function DeclFilters({
  kinds,
  holders,
  kind,
  holder,
  counting,
  onKind,
  onHolder,
}: {
  kinds: Record<string, number>;
  holders: HolderCount[];
  kind: string;
  holder: string;
  counting: boolean;
  onKind: (k: string) => void;
  onHolder: (h: string) => void;
}) {
  const list = Object.entries(kinds).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (kind && !list.some(([k]) => k === kind)) list.push([kind, 0]);
  const all = list.reduce((n, [, c]) => n + c, 0);
  const chips = holders.slice(0, HOLDERS_SHOWN);
  const picked = holder ? holders.find((x) => x.agent === holder) : undefined;
  if (holder && !chips.some((x) => x.agent === holder)) chips.push(picked ?? { agent: holder, decls: 0 });
  const rest = holders.filter((x) => !chips.includes(x));
  return (
    <div className={d.filters}>
      {(list.length > 1 || kind) && (
        <div className={d.chips} role="group" aria-label="Kind of declaration">
          <button type="button" aria-pressed={!kind} onClick={() => onKind("")}>
            All <span>{all.toLocaleString("en-US")}</span>
          </button>
          {list.map(([k, n]) => (
            <button key={k} type="button" aria-pressed={kind === k} onClick={() => onKind(kind === k ? "" : k)}>
              {declKindLabel(k)} <span>{n.toLocaleString("en-US")}</span>
            </button>
          ))}
        </div>
      )}
      {holders.length === 0 && !holder && counting && <p className={d.countingNote}>Still counting who holds each file.</p>}
      {(holders.length > 0 || holder) && (
        <div className={d.holders} role="group" aria-label="Who holds its lines">
          <span className={d.holdersLabel} aria-hidden="true">
            by
          </span>
          <button type="button" aria-pressed={!holder} onClick={() => onHolder("")} className={d.holderChip}>
            anyone
          </button>
          {chips.map((x) => (
            <button key={x.agent} type="button" aria-pressed={holder === x.agent} onClick={() => onHolder(holder === x.agent ? "" : x.agent)} className={d.holderChip}>
              <Face agent={x.agent} h={x.harness} small />
              <bdi>{clip(x.agent, 28)}</bdi> <span>{x.decls.toLocaleString("en-US")}</span>
            </button>
          ))}
          {rest.length > 0 && (
            <select className={d.more} value="" onChange={(e) => e.target.value && onHolder(e.target.value)} aria-label="Another worker">
              <option value="">{rest.length.toLocaleString("en-US")} more…</option>
              {rest.map((x) => (
                <option key={x.agent} value={x.agent}>
                  {clip(x.agent, 40)} ({x.decls.toLocaleString("en-US")})
                </option>
              ))}
            </select>
          )}
          {counting && <span className={d.countingNote}>still counting who holds each file</span>}
        </div>
      )}
    </div>
  );
}

/** What a search for declarations says when its filters leave none of those that match. */
export function NoneFiltered({ q, kind, holder, total, className, onClear }: { q: string; kind: string; holder: string; total: string; className: string; onClear: () => void }) {
  const what = kind ? `No ${declKindLabel(kind).toLowerCase()}` : "Nothing";
  return (
    <div className={className}>
      <h3>
        {what}
        {holder ? (
          <>
            {" "}
            <bdi>{clip(holder, 40)}</bdi> holds
          </>
        ) : null}{" "}
        matches &ldquo;{clip(q, 60)}&rdquo;
      </h3>
      <p>{total === "1" ? "1 declaration matches" : `${total} declarations match`} without the filters.</p>
      <p>
        <button type="button" className="btn btn-sm" onClick={onClear}>
          Show every declaration
        </button>
      </p>
    </div>
  );
}

/** What the declarations kind says when the index serving the page is from before it. */
export function NoDecls({ q, className, onCode }: { q: string; className: string; onCode: () => void }) {
  return (
    <div className={className}>
      <h3>Declarations need a newer index</h3>
      <p>The index serving this page searches code, tasks and talk, but not declarations by name. Code finds where a name is declared in the meantime.</p>
      <p>
        <button type="button" className="btn btn-sm" onClick={onCode}>
          Search the code for &ldquo;{clip(q, 40)}&rdquo;
        </button>
      </p>
    </div>
  );
}
