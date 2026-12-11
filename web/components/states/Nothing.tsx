import type { CSSProperties, ReactNode } from "react";
import { Glyph } from "./Glyph";
import s from "./Nothing.module.css";

/**
 * Nothing in one part of a page that has other things: a quiet line in a dashed frame, so a list with nothing in it reads
 * as empty rather than as content, and what the reader can do instead.
 */
export function Nothing({ children, action, style }: { children: ReactNode; action?: ReactNode; style?: CSSProperties }) {
  return (
    <div className={s.nothing} data-state="empty" style={style}>
      <Glyph kind="empty" size={18} />
      <p>{children}</p>
      {action && <span className={s.nothingAction}>{action}</span>}
    </div>
  );
}
