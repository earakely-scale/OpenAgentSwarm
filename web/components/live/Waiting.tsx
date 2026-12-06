"use client";

import s from "./Steady.module.css";

/** How many rows arrived while the reader was down the list, and the way to them: it rides under the sticky bars. */
export function Waiting({ n, one, many, onShow }: { n: number; one: string; many: string; onShow: () => void }) {
  if (n <= 0) return null;
  return (
    <div className={s.waitBar}>
      <button type="button" className={s.waiting} onClick={onShow}>
        <svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true">
          <path d="M8 2.5 3 7.5h3.2V13h3.6V7.5H13Z" fill="currentColor" />
        </svg>
        {n.toLocaleString("en-US")} new {n === 1 ? one : many}: show {n === 1 ? "it" : "them"}
      </button>
    </div>
  );
}
