"use client";

import { useId } from "react";
import { Glyph } from "./Glyph";
import s from "./PartFailed.module.css";

/**
 * A part a page reads in the browser that couldn't be read, as PartFailed says it of a part the server read: which part,
 * why, and a try of that read alone. `busy` while it is tried again.
 */
export function ReadFailed({ what, why, retry, busy, style }: { what: string; why: string; retry: () => void; busy?: boolean; style?: React.CSSProperties }) {
  const id = useId();
  return (
    <div className={s.partFailed} data-state="partial" role="alert" style={style}>
      <Glyph kind="partial" size={18} />
      <p className={s.partText} id={id}>
        {what} can&apos;t be read right now: {why}. Everything else here was read as usual.
      </p>
      <button type="button" className="btn btn-sm" aria-describedby={id} aria-disabled={busy || undefined} onClick={() => !busy && retry()}>
        {busy ? "Reading again…" : "Try again"}
      </button>
    </div>
  );
}
