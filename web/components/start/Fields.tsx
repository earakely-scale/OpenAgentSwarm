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

/** What the page says while it waits for the directory's word on a host and name, past step 1 or 3. */
export function Checking({ host, name }: { host?: string; name: string }) {
  return (
    <span id="start-checking" className={s.faint} role="status">
      Asking the directory whether {host ?? "its host"} has a swarm named {name}…
    </span>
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
