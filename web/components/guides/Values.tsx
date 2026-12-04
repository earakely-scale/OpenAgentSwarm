"use client";

import { createContext, useContext, useEffect, useId, useMemo, useState, type ReactNode } from "react";
import type { GuideVar } from "@/lib/docs/guides";
import g from "./Guides.module.css";

/** What a reader may type in place of an example: a name, an address, an id. Anything else would need quoting. */
const SAFE = /^[A-Za-z0-9._:@/+-]*$/;

type Sub = (text: string) => string;
const Ctx = createContext<Sub>((t) => t);

/** The text with each example the reader has replaced swapped for their value, longest example first. */
export const useSub = () => useContext(Ctx);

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

/**
 * A guide's examples and the reader's own values for them: the box to type them in, and every command block under it
 * rewritten to match. The values stay in this browser, per guide.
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
  const sub = useMemo<Sub>(() => {
    const pairs = vars
      .map((v) => [v.value, (Object.hasOwn(mine, v.value) ? mine[v.value] : "").trim()] as const)
      .filter(([, to]) => to && SAFE.test(to))
      .sort((a, b) => b[0].length - a[0].length);
    if (!pairs.length) return (t: string) => t;
    return (t: string) => {
      let out = "";
      for (let i = 0; i < t.length; ) {
        const hit = pairs.find(([from]) => t.startsWith(from, i));
        if (hit) {
          out += hit[1];
          i += hit[0].length;
        } else out += t[i++];
      }
      return out;
    };
  }, [vars, mine]);
  const changed = vars.filter((v) => Object.hasOwn(mine, v.value) && mine[v.value].trim()).length;
  return (
    <Ctx.Provider value={sub}>
      {vars.length > 0 && (
        <section className={`card ${g.values}`} aria-labelledby={`${id}-t`}>
          <div className={g.valuesHead}>
            <h2 id={`${id}-t`}>Your values</h2>
            <p>Every command and output below uses them. They stay in this browser.</p>
          </div>
          <div className={g.fields}>
            {vars.map((v, i) => {
              const val = Object.hasOwn(mine, v.value) ? mine[v.value] : "";
              const bad = !!val && !SAFE.test(val.trim());
              return (
                <div key={v.value} className={g.field}>
                  <label htmlFor={`${id}-${i}`}>{v.label.charAt(0).toUpperCase() + v.label.slice(1)}</label>
                  <input
                    id={`${id}-${i}`}
                    value={val}
                    placeholder={v.value}
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    aria-invalid={bad || undefined}
                    aria-describedby={bad ? `${id}-${i}-bad` : undefined}
                    onChange={(e) => save({ ...mine, [v.value]: e.target.value })}
                  />
                  {bad && (
                    <span id={`${id}-${i}-bad`} className={g.bad}>
                      Letters, digits and . _ : @ / + - only; the example stays until then.
                    </span>
                  )}
                </div>
              );
            })}
          </div>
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
