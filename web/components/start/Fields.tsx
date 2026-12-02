"use client";

import type { ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import s from "./Start.module.css";

/** A labelled control, its hint, and the problem with what it holds once there is one to say. */
export function Field({ id, label, hint, problem, children }: { id: string; label: string; hint?: ReactNode; problem?: string; children: ReactNode }) {
  return (
    <div className={s.field}>
      <label htmlFor={id} className={s.label}>
        {label}
      </label>
      {children}
      <p id={`${id}-said`} className={problem ? s.problem : s.hint} aria-live="polite">
        {problem ?? hint}
      </p>
    </div>
  );
}

/** Radio choices as a row of segments, or as tiles that each carry a line of what they mean. */
export function Choice<T extends string>({
  name,
  legend,
  value,
  options,
  onChange,
  tiles,
  learn,
  line,
}: {
  name: string;
  legend: string;
  value: T;
  options: { value: T; label: string; line?: string }[];
  onChange: (v: T) => void;
  tiles?: boolean;
  learn?: { href: string; label: string };
  line?: ReactNode;
}) {
  return (
    <fieldset className={s.choice}>
      <legend className={s.legend}>{legend}</legend>
      <div className={tiles ? s.tiles : s.segments}>
        {options.map((o) => (
          <label key={o.value} className={`${tiles ? s.tile : s.segment}${value === o.value ? ` ${tiles ? s.tileOn : s.segmentOn}` : ""}`}>
            <input type="radio" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} />
            {tiles ? (
              <>
                <span className={s.tileHead}>{o.label}</span>
                {o.line && <span className={s.tileLine}>{o.line}</span>}
              </>
            ) : (
              o.label
            )}
          </label>
        ))}
      </div>
      {(line || learn) && (
        <p className={s.rule}>
          {line}
          {learn && (
            <>
              {line ? " " : ""}
              <IntentLink href={learn.href} className={s.learn}>
                {learn.label}
              </IntentLink>
            </>
          )}
        </p>
      )}
    </fieldset>
  );
}

/** Commands that run in one place: the server, or the founder's machine. */
export function Group({ where, line, children }: { where: string; line: ReactNode; children: ReactNode }) {
  return (
    <section className={s.group} aria-label={where}>
      <div className={s.groupHead}>
        <span className={s.where}>{where}</span>
        <span className={s.faint}>{line}</span>
      </div>
      <ol className={s.cmds}>{children}</ol>
    </section>
  );
}

/** One command or check of a step, lettered. */
export function Line({ n, title, note, children }: { n: string; title: string; note?: ReactNode; children: ReactNode }) {
  return (
    <li className={s.line}>
      <span className={s.lineN} aria-hidden="true">
        {n}
      </span>
      <div className={s.lineBody}>
        <div className={s.lineTitle}>
          <span className={s.lineNi} aria-hidden="true">
            {n}
          </span>
          {title}
        </div>
        {children}
        {note && <p className={s.note}>{note}</p>}
      </div>
    </li>
  );
}
