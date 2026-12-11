"use client";

import { useEffect, useState } from "react";
import { CiteControls } from "@/components/cite/CiteControls";
import { IntentLink } from "@/components/IntentLink";
import { DECL_KIND_LABEL } from "@/lib/declKinds";
import { declPath } from "@/lib/declPaths";
import { clip, swarmPath } from "@/lib/format";
import type { IntelAnswer, IntelSymbol, Symbols } from "@/lib/intelTypes";
import { cutShort, declaredIn, matchDecls, MAX_FILES } from "@/lib/resultDecls";
import type { ReviewChange } from "@/lib/reviewTypes";
import type { DeclsOf } from "./DeclsButton";
import s from "./Results.module.css";

/** The most declarations a result shows; its change has the rest. */
const SHOWN = 12;

type Found = { sym: IntelSymbol; path: string };
type State =
  | { state: "reading" }
  | { state: "ok"; found: Found[]; declared: number; cut: boolean }
  | { state: "wait"; why: string; retry: number }
  | { state: "failed"; why: string };

const enc = encodeURIComponent;

/** One read through the site's own routes, which say past their budget when to try again. */
async function read<T>(url: string, signal: AbortSignal): Promise<{ busy: number } | { data: T }> {
  const res = await fetch(url, { signal });
  if (res.status === 429) return { busy: Number(res.headers.get("retry-after")) || 5 };
  return { data: (await res.json()) as T };
}

/** Reads a result's change through /api/diff, then the outline of each Lean file it added declarations to through
 * /api/intel, and keeps the declarations the head still has. */
async function load(p: DeclsOf, signal: AbortSignal): Promise<State> {
  const diff = await read<ReviewChange | { error: string }>(`/api/diff?${new URLSearchParams({ swarm: p.swarm, task: p.task })}`, signal);
  if ("busy" in diff) return { state: "wait", why: "Too many reads at once.", retry: diff.busy };
  if ("error" in diff.data) {
    const e = diff.data.error;
    return { state: "failed", why: e === "not ready" ? "The index is still reading its code." : e === "not found" ? "The index doesn't hold its change." : "The index can't give its change just now." };
  }
  const change = diff.data;
  const files = declaredIn(change).slice(0, MAX_FILES);
  const found: Found[] = [];
  for (const f of files) {
    const q = new URLSearchParams({ op: "symbols", in: `${p.host}/${p.handle}`, repo: p.repo, path: f.path });
    const r = await read<IntelAnswer<Symbols>>(`/api/intel?${q}`, signal);
    if ("busy" in r) return { state: "wait", why: "Too many reads at once.", retry: r.busy };
    const a = r.data;
    if (a.state === "building") return { state: "wait", why: "The index is still reading the code at its latest change.", retry: a.retry };
    if (a.state === "busy") return { state: "wait", why: "Too many reads at once.", retry: a.retry };
    if (a.state === "old") return { state: "failed", why: "This index doesn't map the code's declarations yet." };
    if (a.state === "down" || a.state === "bad") return { state: "failed", why: "The index can't give the code's declarations just now." };
    if (a.state === "ok") for (const sym of matchDecls(f.names, a.data.symbols)) found.push({ sym, path: f.path });
  }
  return { state: "ok", found, declared: files.reduce((n, f) => n + f.names.length, 0), cut: cutShort(change) };
}

/** A result's declarations, each linked to its own page, with a button that cites it. */
export function DeclsPanel(p: DeclsOf) {
  const [st, setSt] = useState<State>({ state: "reading" });
  const [round, setRound] = useState(0);
  useEffect(() => {
    const ctl = new AbortController();
    setSt({ state: "reading" });
    load(p, ctl.signal)
      .then(setSt)
      .catch((e) => {
        if (e?.name !== "AbortError") setSt({ state: "failed", why: "The site couldn't reach the index." });
      });
    return () => ctl.abort();
  }, [p.swarm, p.task, round]);
  const changes = `${swarmPath(p)}/tasks/${enc(p.task)}/changes`;
  if (st.state === "reading")
    return (
      <p className={s.decls} role="status">
        Reading its change…
      </p>
    );
  if (st.state !== "ok")
    return (
      <div className={s.decls} role="status">
        <p>
          {st.why}
          {st.state === "wait" ? ` Try again in ${st.retry} s.` : ""}
        </p>
        <p>
          <button type="button" className="btn btn-sm" onClick={() => setRound((x) => x + 1)}>
            Try again
          </button>
        </p>
      </div>
    );
  const shown = st.found.slice(0, SHOWN);
  const more = st.found.length - shown.length;
  return (
    <div className={s.decls} role="status">
      {shown.length === 0 ? (
        <p>
          {st.declared ? "None of the declarations its change added is in the code under that name now." : "Its change added no Lean declaration."}{" "}
          {st.cut && "The index read only the start of its change, so it may hold more. "}
          <IntentLink href={changes}>Read its change</IntentLink>
        </p>
      ) : (
        <>
          <p>
            {st.found.length === 1 ? "The declaration its change added, as the code has it now:" : `The ${st.found.length} declarations its change added, as the code has them now:`}
          </p>
          <ul>
            {shown.map(({ sym, path }) => (
              <li key={`${path}\n${sym.full}`}>
                <span className={s.declKind}>{Object.hasOwn(DECL_KIND_LABEL, sym.kind) ? DECL_KIND_LABEL[sym.kind] : sym.kind}</span>
                <IntentLink className={s.declName} href={declPath(p, p.repo, sym.full)}>
                  <bdi>{clip(sym.full, 120)}</bdi>
                </IntentLink>
                <CiteControls load={`/api/cite/${enc(p.host)}/${enc(p.handle)}?${new URLSearchParams({ of: "decl", repo: p.repo, name: sym.full, path })}`} name={sym.full} />
              </li>
            ))}
          </ul>
          {(more > 0 || st.cut) && (
            <p>
              {more > 0 ? `And ${more.toLocaleString("en-US")} more in ` : "The index read only the start of "}
              <IntentLink href={changes}>its change</IntentLink>
              {more > 0 ? "." : ", so it may hold more."}
            </p>
          )}
        </>
      )}
    </div>
  );
}
