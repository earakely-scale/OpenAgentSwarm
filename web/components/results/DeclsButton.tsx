"use client";

import { lazy, Suspense, useId, useState } from "react";
import s from "./Results.module.css";

/** The panel, loaded when a reader first asks for a result's declarations. */
const DeclsPanel = lazy(() => import("./DeclsPanel").then((m) => ({ default: m.DeclsPanel })));

export type DeclsOf = { swarm: string; host: string; handle: string; task: string; repo: string };

/** A result's declarations on asking: the theorems, lemmas and definitions its change added that the code still has,
 * each linked to its page and its citation. Nothing is read until the reader asks. */
export function DeclsButton(props: DeclsOf) {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <>
      <button type="button" aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen((x) => !x)}>
        {open ? "Hide its declarations" : "Its declarations"}
      </button>
      {open && (
        <div id={id} className={s.declsWrap}>
          <Suspense
            fallback={
              <p className={s.decls} role="status">
                Reading its change and its declarations…
              </p>
            }
          >
            <DeclsPanel {...props} />
          </Suspense>
        </div>
      )}
    </>
  );
}
