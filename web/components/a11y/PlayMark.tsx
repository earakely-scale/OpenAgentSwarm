import type { ReactNode } from "react";

/** A play button's word after a ▶ that a screen reader would read out as a triangle: its name is the word alone. One
 * inline box, so the space after the glyph holds in a flex button with no gap. */
export const PlayMark = ({ children }: { children: ReactNode }) => (
  <span>
    <span aria-hidden="true">▶ </span>
    {children}
  </span>
);
