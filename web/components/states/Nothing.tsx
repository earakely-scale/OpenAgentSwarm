import type { CSSProperties, ReactNode } from "react";
import { Glyph } from "./Glyph";
import { StateStyle } from "./StateStyle";
import { NOTHING_CSS } from "./styles";

/**
 * Nothing in one part of a page that has other things: a quiet line in a dashed frame, so a list with nothing in it reads
 * as empty rather than as content, and what the reader can do instead.
 */
export function Nothing({ children, action, style }: { children: ReactNode; action?: ReactNode; style?: CSSProperties }) {
  return (
    <div className="state-nothing" data-state="empty" style={style}>
      <StateStyle name="nothing" css={NOTHING_CSS} />
      <Glyph kind="empty" size={18} />
      <p>{children}</p>
      {action && <span className="state-nothing-action">{action}</span>}
    </div>
  );
}
