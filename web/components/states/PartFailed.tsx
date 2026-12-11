import { useId } from "react";
import { why } from "@/lib/states";
import { Glyph } from "./Glyph";
import s from "./PartFailed.module.css";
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
      <div className={s.partFailed} data-state="old" style={style}>
        <Glyph kind="old" size={18} />
        <p className={s.partText}>
          {what} needs a newer index: {w.said}. Everything else here is as the index gave it.
        </p>
      </div>
    );
  }
  return (
    <div className={s.partFailed} data-state="partial" style={style}>
      <Glyph kind="partial" size={18} />
      <p className={s.partText} id={id}>
        {what} can&apos;t be read right now: {w.said}. Everything else here was read as usual, <OnItsOwn />.
      </p>
      <TryAgain describedBy={id} />
    </div>
  );
}
