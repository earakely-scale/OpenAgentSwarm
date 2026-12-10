"use client";

import { useId, useState } from "react";
import { clip } from "@/lib/format";
import st from "./Goal.module.css";

/** Past this many characters a goal takes more than three lines of a phone's width. */
const LONG = 120;
/** Past this many a wide screen shows the start of the goal and a button for the rest, as a phone does past LONG. */
const CUT = 420;

/**
 * The swarm's goal in its header. On a phone a long one shows its first three lines, so the swarm's sections and what
 * it is reach the first screen; a wider screen shows up to CUT characters. A button shows the whole goal, as the index
 * serves it.
 */
export function Goal({ text }: { text: string }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const long = text.length > LONG;
  const cut = text.length > CUT;
  return (
    <div className={st.goal}>
      <p id={id} className={`goal${long && !open ? ` ${st.clamp}` : ""}`}>
        {open ? text : clip(text, CUT)}
      </p>
      {long && (
        <button type="button" className={`${st.more}${cut ? ` ${st.cut}` : ""}`} aria-expanded={open} aria-controls={id} onClick={() => setOpen((x) => !x)}>
          {open ? "Show less of the goal" : "Read the whole goal"}
        </button>
      )}
    </div>
  );
}
