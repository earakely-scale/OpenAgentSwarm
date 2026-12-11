import { useId } from "react";
import { why } from "@/lib/states";
import { Glyph } from "./Glyph";
import { StateStyle } from "./StateStyle";
import { FAILED_CSS } from "./styles";
import { OnItsOwn } from "./Again";
import { TryAgain } from "./TryAgain";

/**
 * One part of a page that couldn't be read while the rest was: it says which part, why, that the rest of the page is
 * as read, and offers to read the page again. The page reads itself again every 30 seconds too (useReadAgain), and
 * the part takes its place once its read succeeds. A part an older index doesn't serve says so, and offers nothing to try.
 */
export function PartFailed({ what, error, endpoint, style }: { what: string; error: string; endpoint?: boolean; style?: React.CSSProperties }) {
  const id = useId();
  const w = why(error, endpoint);
  if (w.old) {
    return (
      <div className="state-failed" data-state="old" style={style}>
      <StateStyle name="failed" css={FAILED_CSS} />
        <Glyph kind="old" size={18} />
        <p className="state-failed-text">
          {what} needs a newer index: {w.said}. Everything else here is as the index gave it.
        </p>
      </div>
    );
  }
  return (
    <div className="state-failed" data-state="partial" style={style}>
      <StateStyle name="failed" css={FAILED_CSS} />
      <Glyph kind="partial" size={18} />
      <p className="state-failed-text" id={id}>
        {what} can&apos;t be read right now: {w.said}. Everything else here was read as usual, <OnItsOwn />.
      </p>
      <TryAgain describedBy={id} />
    </div>
  );
}
