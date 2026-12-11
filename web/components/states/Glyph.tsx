import type { StateKind } from "@/lib/states";
import { StateStyle } from "./StateStyle";
import { GLYPH_CSS } from "./styles";

/** Each state's mark, drawn in its tone's colour: an orbit no one is on, a read's dots, a clock, a grid missing a
 * square, a link broken between two nodes, a lens over nothing, a turn waited for, and an arrow up to a newer index. */
const MARKS: Record<StateKind, React.ReactNode> = {
  empty: (
    <>
      <circle cx="12" cy="12" r="7.5" strokeDasharray="2.2 2.6" />
      <circle cx="12" cy="4.5" r="1.7" fill="currentColor" stroke="none" />
    </>
  ),
  loading: (
    <>
      <circle className="state-dot" cx="6" cy="12" r="1.8" fill="currentColor" stroke="none" />
      <circle className="state-dot" cx="12" cy="12" r="1.8" fill="currentColor" stroke="none" />
      <circle className="state-dot" cx="18" cy="12" r="1.8" fill="currentColor" stroke="none" />
    </>
  ),
  slow: (
    <>
      <circle cx="12" cy="12" r="7.5" />
      <path d="M12 7.5V12l3.2 2" />
    </>
  ),
  partial: (
    <>
      <rect x="4" y="4" width="7" height="7" rx="1.6" />
      <rect x="13" y="4" width="7" height="7" rx="1.6" />
      <rect x="4" y="13" width="7" height="7" rx="1.6" />
      <rect x="13" y="13" width="7" height="7" rx="1.6" strokeDasharray="2 2.2" />
    </>
  ),
  down: (
    <>
      <circle cx="5.5" cy="12" r="2.6" />
      <circle cx="18.5" cy="12" r="2.6" />
      <path d="M8.1 12h2.1M13.8 12h2.1M10.6 15.6l2.8-7.2" />
    </>
  ),
  missing: (
    <>
      <circle cx="10.5" cy="10.5" r="6" strokeDasharray="2.2 2.4" />
      <path d="M15 15l4.8 4.8" />
    </>
  ),
  busy: (
    <>
      <path d="M18.6 12a6.6 6.6 0 1 1-1.9-4.7" />
      <path d="M18.4 4.6v3.2h-3.2" />
    </>
  ),
  old: (
    <>
      <path d="M12 15.5V5M8 9l4-4 4 4" />
      <path d="M5 14.5V19h14v-4.5" />
    </>
  ),
};

export function Glyph({ kind, size = 22 }: { kind: StateKind; size?: number }) {
  return (
    <>
      <StateStyle name="glyph" css={GLYPH_CSS} />
      <svg className="state-mark" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
        {MARKS[kind]}
      </svg>
    </>
  );
}
