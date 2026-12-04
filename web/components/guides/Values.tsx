"use client";

import { createContext, useContext, useEffect, useId, useMemo, useState, type ReactNode } from "react";
import type { GuideVar } from "@/lib/docs/guides";
import g from "./Guides.module.css";

/** What a reader may type for a name or a printed value: an unquoted shell word. Anything else would need quoting. */
const SAFE = /^[A-Za-z0-9._:@/+-]+$/;
/** Words, which a guide puts only inside a here-document and a JSON string: anything but what JSON would escape. */
const WORDS = /^[^"\\\u0000-\u001f\u007f]{1,80}$/;

const fits = (v: GuideVar, s: string) => (v.kind === "text" ? WORDS : SAFE).test(s);

/** A piece of a guide's text: as it reads with the reader's values, and, where it still holds an example only the
 * reader can know, which. */
export type Piece = { text: string; todo?: GuideVar };

type Values = {
  /** The text with every example the reader has replaced swapped for their value. */
  sub: (text: string) => string;
  /** The same, in pieces, an example a step printed that the reader hasn't given yet a piece of its own. */
  pieces: (text: string) => Piece[];
};

const same: Values = { sub: (t) => t, pieces: (t) => [{ text: t }] };
const Ctx = createContext<Values>(same);

export const useValues = () => useContext(Ctx);

/** The text of a guide with the reader's values, for code and terms in its prose. */
export function Sub({ text }: { text: string }) {
  return <>{useValues().sub(text)}</>;
}

/** A character an example can't sit beside: one stands as a word of its own, as TestGuides holds the guides to. */
const word = (c: string | undefined) => !!c && /[A-Za-z0-9_-]/.test(c);

const key = (slug: string) => `oas.guide.values.${slug}`;

function read(slug: string): Record<string, string> {
  try {
    const v = JSON.parse(localStorage.getItem(key(slug)) ?? "{}");
    if (!v || typeof v !== "object" || Array.isArray(v)) return {};
    return Object.fromEntries(Object.entries(v as Record<string, unknown>).filter((e): e is [string, string] => typeof e[1] === "string"));
  } catch {
    return {};
  }
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

function Field({ v, id, value, onChange }: { v: GuideVar; id: string; value: string; onChange: (s: string) => void }) {
  const bad = !!value.trim() && !fits(v, value.trim());
  return (
    <div className={`${g.field} ${v.kind === "printed" ? g.wide : ""}`}>
      <label htmlFor={id}>{cap(v.label)}</label>
      <input
        id={id}
        value={value}
        placeholder={v.value}
        spellCheck={false}
        autoComplete="off"
        autoCapitalize="off"
        aria-invalid={bad || undefined}
        aria-describedby={bad ? `${id}-bad` : undefined}
        onChange={(e) => onChange(e.target.value)}
      />
      {bad && (
        <span id={`${id}-bad`} className={g.bad}>
          {v.kind === "text"
            ? "Anything but a double quote or a backslash, up to 80 characters; the example stays until then."
            : "Letters, digits and . _ : @ / + - only; the example stays until then."}
        </span>
      )}
    </div>
  );
}

/**
 * A guide's examples and the reader's own values for them: the box to type them in, and every command, output and term
 * under it rewritten to match. An example is replaced only where it stands as a word of its own. The values stay in
 * this browser, per guide.
 */
export function Values({ slug, vars, children }: { slug: string; vars: GuideVar[]; children: ReactNode }) {
  const [mine, setMine] = useState<Record<string, string>>({});
  const id = useId();
  useEffect(() => setMine(read(slug)), [slug]);
  const save = (next: Record<string, string>) => {
    setMine(next);
    try {
      localStorage.setItem(key(slug), JSON.stringify(next));
    } catch {
      // A browser that keeps nothing still rewrites the commands on this page.
    }
  };
  const own = (v: GuideVar) => (Object.hasOwn(mine, v.value) ? mine[v.value] : "");
  const values = useMemo<Values>(() => {
    const all = vars
      .map((v) => {
        const to = (Object.hasOwn(mine, v.value) ? mine[v.value] : "").trim();
        return { v, to: to && fits(v, to) ? to : "" };
      })
      .sort((a, b) => b.v.value.length - a.v.value.length);
    const pieces = (t: string): Piece[] => {
      const out: Piece[] = [];
      let plain = "";
      for (let i = 0; i < t.length; ) {
        const hit = word(t[i - 1])
          ? undefined
          : all.find(({ v }) => t.startsWith(v.value, i) && !word(t[i + v.value.length]));
        if (!hit) {
          plain += t[i++];
          continue;
        }
        i += hit.v.value.length;
        if (hit.to) plain += hit.to;
        else if (hit.v.kind === "printed") {
          if (plain) out.push({ text: plain });
          plain = "";
          out.push({ text: hit.v.value, todo: hit.v });
        } else plain += hit.v.value;
      }
      if (plain) out.push({ text: plain });
      return out;
    };
    return { pieces, sub: (t) => pieces(t).map((p) => p.text).join("") };
  }, [vars, mine]);
  const names = vars.filter((v) => v.kind !== "printed");
  const printed = vars.filter((v) => v.kind === "printed");
  const changed = vars.filter((v) => own(v).trim()).length;
  return (
    <Ctx.Provider value={values}>
      {vars.length > 0 && (
        <section id="values" className={`card ${g.values}`} aria-labelledby={`${id}-t`}>
          <div className={g.valuesHead}>
            <h2 id={`${id}-t`}>Your values</h2>
            <p>Every command and output below uses them. They stay in this browser.</p>
          </div>
          {names.length > 0 && (
            <div className={g.fields}>
              {names.map((v) => (
                <Field key={v.value} v={v} id={`${id}-${vars.indexOf(v)}`} value={own(v)} onChange={(s) => save({ ...mine, [v.value]: s })} />
              ))}
            </div>
          )}
          {printed.length > 0 && (
            <fieldset className={g.printed}>
              <legend>What the steps print</legend>
              <p className={g.printedNote}>
                Only your own run knows these. Paste each as its step prints it; until then the commands show the example,{" "}
                <mark className={g.todo}>marked</mark>, and copying one says so.
              </p>
              <div className={g.fields}>
                {printed.map((v) => (
                  <Field key={v.value} v={v} id={`${id}-${vars.indexOf(v)}`} value={own(v)} onChange={(s) => save({ ...mine, [v.value]: s })} />
                ))}
              </div>
            </fieldset>
          )}
          {changed > 0 && (
            <button type="button" className={g.reset} onClick={() => save({})}>
              Back to the examples
            </button>
          )}
        </section>
      )}
      {children}
    </Ctx.Provider>
  );
}
