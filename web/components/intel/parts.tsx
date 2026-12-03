"use client";

import type { ReactNode } from "react";
import type { IntelSymbol } from "@/lib/intelTypes";
import s from "./CodeIntel.module.css";

/** How the outline and cards name each kind, in a word that fits a column. */
const KIND: Record<string, string> = {
  theorem: "thm", lemma: "lem", example: "ex", def: "def", abbrev: "abbr", irreducible_def: "def", instance: "inst",
  structure: "struct", class: "class", inductive: "ind", axiom: "axiom", opaque: "opaque", alias: "alias",
  namespace: "ns", module: "file", heading: "§",
};
const PROOF = new Set(["theorem", "lemma", "example"]);
const SPACE = new Set(["namespace", "module"]);

export const kindLabel = (k: string) => (Object.hasOwn(KIND, k) ? KIND[k] : k.slice(0, 6));
export const toneOf = (k: string) => (PROOF.has(k) ? s.proof : SPACE.has(k) ? s.space : s.defTone);

/** A kind as a small badge, in its tone; read out whole, as theorem or namespace. */
export function Kind({ kind }: { kind: string }) {
  return (
    <span className={`${s.kind} ${toneOf(kind)}`}>
      <span aria-hidden="true">{kindLabel(kind)}</span>
      <span className={s.sr}>{kind === "module" ? "file" : kind} </span>
    </span>
  );
}

/** A full name with the namespaces before its own name dimmed: ErdosSwarm.Erdos30.card_le_h. */
export function FullName({ sym }: { sym: IntelSymbol }) {
  const own = sym.name && sym.full.endsWith(sym.name) ? sym.name : sym.full.split(".").pop() || sym.full;
  const ns = sym.full.slice(0, sym.full.length - own.length);
  return (
    <span className={s.full}>
      {ns && <span className={s.nsPart}>{ns}</span>}
      <span className={s.own}>{own || "(anonymous)"}</span>
    </span>
  );
}

/** A doc comment's text, its `quoted` code set as code. Member-written, so text alone. */
export function DocText({ text }: { text: string }) {
  const parts = text.split("`");
  const out: ReactNode[] = [];
  parts.forEach((p, i) => out.push(i % 2 === 1 && i < parts.length - 1 ? <code key={i}>{p}</code> : p));
  return <>{out}</>;
}

/** A signature as written, its leading keyword in its kind's tone. */
export function Signature({ sym }: { sym: IntelSymbol }) {
  const sig = sym.signature ?? "";
  const m = /^(\S+)(\s[\s\S]*)?$/.exec(sig);
  return (
    <pre className={s.sig}>
      <code>
        {m ? (
          <>
            <span className={toneOf(sym.kind)}>{m[1]}</span>
            {m[2] ?? ""}
          </>
        ) : (
          sig
        )}
      </code>
    </pre>
  );
}

/** Where a symbol is: this file's line, or another file's. */
export function Where({ sym, here }: { sym: IntelSymbol; here: string }) {
  return (
    <span className={s.where}>
      {sym.path === here ? "this file" : <span className={s.wherePath}>{sym.path}</span>}
      {sym.kind !== "module" && <> · line {sym.head.toLocaleString("en-US")}</>}
    </span>
  );
}

/** How much of a line a narrow row keeps before the span it marks. */
const LEAD = 14;

/**
 * A line of a file's code with a span of it marked, in UTF-16 code units: its indent dropped, and its start cut where
 * the span would sit past a narrow row's room, so the mark always shows.
 */
export function MarkedLine({ text, col, len }: { text: string; col: number; len: number }) {
  let from = text.length - text.trimStart().length;
  if (col - from > LEAD + 4) from = col - LEAD;
  from = Math.min(from, col);
  return (
    <>
      {from > 0 && text.slice(0, from).trim() ? "…" : ""}
      {text.slice(from, col)}
      <mark>{text.slice(col, col + len)}</mark>
      {text.slice(col + len)}
    </>
  );
}
