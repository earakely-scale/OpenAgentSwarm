"use client";

import { useId } from "react";
import { Glyph } from "./Glyph";
import { StateStyle } from "./StateStyle";
import { FAILED_CSS } from "./styles";

/**
 * A part a page reads in the browser that couldn't be read, as PartFailed says it of a part the server read: which part,
 * why, and a try of that read alone. `busy` while it is tried again.
 */
export function ReadFailed({ what, why, retry, busy, style }: { what: string; why: string; retry: () => void; busy?: boolean; style?: React.CSSProperties }) {
  const id = useId();
  return (
    <div className="state-failed" data-state="partial" role="alert" style={style}>
      <StateStyle name="failed" css={FAILED_CSS} />
      <Glyph kind="partial" size={18} />
      <p className="state-failed-text" id={id}>
        {what} can&apos;t be read right now: {why}. Everything else here was read as usual.
      </p>
      <button type="button" className="btn btn-sm" aria-describedby={id} aria-disabled={busy || undefined} onClick={() => !busy && retry()}>
        {busy ? "Reading again…" : "Try again"}
      </button>
    </div>
  );
}
