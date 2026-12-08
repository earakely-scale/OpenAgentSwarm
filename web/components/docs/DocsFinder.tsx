"use client";

import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import s from "./Finder.module.css";

/** One thing the finder finds: a command, a flag of one, or a variable, with where its documentation is; a command
 * is also found by the values its arguments take, such as host.move. A guide, one of its steps, or a fix it gives for
 * an error, by the error's words. */
export type Findable = {
  kind: "command" | "flag" | "variable" | "guide" | "step" | "fix";
  name: string;
  of?: string;
  about: string;
  takes?: string;
  href: string;
};

const BONUS: Record<Findable["kind"], number> = { command: 5, flag: 0, variable: 2, guide: 6, step: 3, fix: 1 };

const SHOWN = 24;

const fold = (t: string) => t.toLowerCase();

/** How well an item matches every word: its name first, then what it belongs to, then what it says. A name that holds
 * every word, as --witness-url holds "witness url", outranks one that is a single word of them. */
function score(it: Findable, words: string[]): number {
  const name = fold(it.name);
  const of = fold(it.of ?? "");
  const about = fold(it.about);
  const takes = fold(it.takes ?? "");
  let total = 0;
  let inName = 0;
  for (const w of words) {
    const bare = w.replace(/^-+/, "");
    if (name === w || name === `--${bare}` || name === bare) total += 100;
    else if (name.includes(bare)) total += name.startsWith(bare) || name.startsWith(`--${bare}`) ? 60 : 40;
    else if (of.includes(bare)) total += 20;
    else if (about.includes(bare) || takes.includes(bare)) total += 8;
    else return 0;
    if (name.includes(bare)) inName++;
  }
  if (words.length > 1 && inName === words.length) total += 50;
  return total + BONUS[it.kind];
}

/** The text with each word's first match marked. */
function Marked({ text, words }: { text: string; words: string[] }) {
  const f = fold(text);
  const on = new Uint8Array(text.length);
  for (const w of words) {
    const bare = w.replace(/^-+/, "");
    const i = bare ? f.indexOf(bare) : -1;
    if (i >= 0) on.fill(1, i, i + bare.length);
  }
  const out: { t: string; m: boolean }[] = [];
  for (let i = 0; i < text.length; i++) {
    const m = on[i] === 1;
    if (out.length && out[out.length - 1].m === m) out[out.length - 1].t += text[i];
    else out.push({ t: text[i], m });
  }
  return (
    <>
      {out.map((p, i) => (p.m ? <mark key={i}>{p.t}</mark> : <span key={i}>{p.t}</span>))}
    </>
  );
}

/** A result's link: a flag's is a plain one, so the page it opens marks the flag as its target. */
function Go({ href, children }: { href: string; children: ReactNode }) {
  return href.includes("#") ? <a href={href}>{children}</a> : <IntentLink href={href}>{children}</IntentLink>;
}

/** Finds a command, a flag or a variable as you type, across the whole CLI, and the guides' steps and fixes. */
export function DocsFinder({
  items,
  label = "Find a command, a flag, a variable or a guide",
  placeholder = "witness, --listen, OAS_HOME, standby lag…",
}: {
  items: Findable[];
  label?: string;
  placeholder?: string;
}) {
  const [q, setQ] = useState("");
  const box = useRef<HTMLInputElement>(null);
  const id = useId();
  // What a reader typed before the page hydrated is in the box, and React never heard it.
  useEffect(() => {
    if (box.current?.value) setQ(box.current.value);
  }, []);
  const words = useMemo(() => fold(q).split(/\s+/).filter(Boolean), [q]);
  const found = useMemo(() => {
    if (!words.length) return [];
    return items
      .map((it) => ({ it, n: score(it, words) }))
      .filter((x) => x.n > 0)
      .sort((a, b) => b.n - a.n || a.it.name.length - b.it.name.length)
      .map((x) => x.it);
  }, [items, words]);
  return (
    <div role="search" className={s.finder}>
      <label htmlFor={`${id}-q`}>{label}</label>
      <div className={s.finderBox}>
        <input
          ref={box}
          id={`${id}-q`}
          type="search"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") setQ("");
          }}
          placeholder={placeholder}
          autoComplete="off"
          spellCheck={false}
          aria-describedby={`${id}-n`}
        />
        {q && (
          <button type="button" className={s.clear} onClick={() => setQ("")} aria-label="Clear the search">
            ×
          </button>
        )}
      </div>
      <p id={`${id}-n`} className={s.found} role="status">
        {words.length ? (found.length ? `${found.length} ${found.length === 1 ? "match" : "matches"}${found.length > SHOWN ? `, the first ${SHOWN} shown` : ""}` : "Nothing matches every word.") : ""}
      </p>
      {found.length > 0 && (
        <ul className={s.results} aria-label="What matches">
          {found.slice(0, SHOWN).map((it) => (
            <li key={`${it.kind} ${it.of ?? ""} ${it.name}`}>
              <Go href={it.href}>
                <span className={s.resultHead} data-kind={it.kind}>
                  <span>
                    <Marked text={it.name} words={words} />
                  </span>{" "}
                  {it.of && (
                    <>
                      <span className={s.oas}>
                        <Marked text={it.of} words={words} />
                      </span>{" "}
                    </>
                  )}
                  <span className={s.resultKind}>{it.kind}</span>{" "}
                </span>
                <span className={s.resultSub}>{it.about}</span>
              </Go>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
