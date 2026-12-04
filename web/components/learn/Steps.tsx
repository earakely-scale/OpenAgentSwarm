"use client";

import { useEffect, useState, type ButtonHTMLAttributes } from "react";
import { REPO } from "@/lib/format";
import s from "./Learn.module.css";

/** A step-through: where it is, and whether it plays on its own. Changing `reset` starts it over. */
export function useStepper(n: number, reset?: unknown) {
  const [i, setI] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [last, setLast] = useState(reset);
  if (last !== reset) {
    setLast(reset);
    setI(0);
    setPlaying(false);
  }
  useEffect(() => {
    if (!playing) return;
    if (i >= n - 1) {
      setPlaying(false);
      return;
    }
    const t = setTimeout(() => setI((x) => Math.min(n - 1, x + 1)), 2600);
    return () => clearTimeout(t);
  }, [playing, i, n]);
  return { i: Math.min(i, n - 1), setI, playing, setPlaying };
}

/**
 * A button that stays focusable while it can't be used (aria-disabled, not disabled), so pressing the one that then
 * becomes unusable, as Next at the last step, keeps keyboard focus where it was instead of dropping it to the page.
 */
export function Btn({ off, onClick, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { off?: boolean }) {
  return <button type="button" {...rest} aria-disabled={off || undefined} onClick={off ? undefined : onClick} />;
}

export function StepControls({ st, n, label }: { st: ReturnType<typeof useStepper>; n: number; label: string }) {
  const { i, setI, playing, setPlaying } = st;
  return (
    <div className={s.controls} role="group" aria-label={`Step through ${label}`}>
      <Btn className={s.btn} onClick={() => setI(Math.max(0, i - 1))} off={i === 0}>
        ← Back
      </Btn>
      <Btn className={`${s.btn} ${s.btnPrimary}`} onClick={() => setI(Math.min(n - 1, i + 1))} off={i >= n - 1}>
        Next →
      </Btn>
      <button
        type="button"
        className={s.btn}
        aria-pressed={playing}
        onClick={() => {
          if (i >= n - 1) setI(0);
          setPlaying(!playing);
        }}
      >
        {playing ? "Pause" : i >= n - 1 ? "Play again" : "Play"}
      </button>
      <span className={s.stepCount} aria-live="off">
        Step {i + 1} of {n}
      </span>
    </div>
  );
}

/** Where a step's rule lives: a file of the repository, and the function that holds it. */
export function RuleLine({ file, sym }: { file: string; sym?: string }) {
  return (
    <span className={s.ruleLine}>
      rule:{" "}
      <a href={`${REPO}/blob/main/${file}`}>
        {file}
        {sym ? ` · ${sym}` : ""}
      </a>
    </span>
  );
}

/** Scenario chips: one pressed at a time. */
export function Chips<T extends string>({ value, options, onChange, label }: { value: T; options: { id: T; label: string }[]; onChange: (v: T) => void; label: string }) {
  return (
    <div className={s.chips} role="group" aria-label={label}>
      {options.map((o) => (
        <button key={o.id} type="button" className={s.chip} aria-pressed={o.id === value} onClick={() => onChange(o.id)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}
