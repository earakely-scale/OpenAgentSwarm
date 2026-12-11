"use client";

import { useEffect, useState } from "react";
import { SLOW_MS } from "@/lib/states";
import { Glyph } from "./Glyph";
import { StateStyle } from "./StateStyle";
import { READING_CSS } from "./styles";

/** The widths of a placeholder's lines: a paragraph's ragged edge. */
const WIDTHS = ["94%", "82%", "68%", "88%", "56%"];

/**
 * A part read in the browser, while it's read: the shape of what comes, faint, and a line that says what is read. Past
 * SLOW_MS the line says the read is slow, and that the part will say so if it doesn't come.
 */
export function Reading({ what, lines = 3, style }: { what: string; lines?: number; style?: React.CSSProperties }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setSlow(true), SLOW_MS);
    return () => clearTimeout(t);
  }, []);
  return (
    <div className="state-reading" data-state={slow ? "slow" : "loading"} aria-busy="true" style={style}>
      <StateStyle name="reading" css={READING_CSS} />
      <div className="state-reading-lines" aria-hidden="true">
        {Array.from({ length: lines }, (_, i) => (
          <span key={i} className="state-bar" style={{ width: WIDTHS[i % WIDTHS.length] }} />
        ))}
      </div>
      <p className="state-reading-said" role="status">
        <Glyph kind={slow ? "slow" : "loading"} size={16} />
        <span>{slow ? `Still reading ${what}: it's taking longer than usual. This says so if it can't be read.` : `Reading ${what}…`}</span>
      </p>
    </div>
  );
}
