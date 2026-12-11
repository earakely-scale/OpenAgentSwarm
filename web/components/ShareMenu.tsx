"use client";

import { lazy, Suspense, useId, useRef, useState } from "react";
import type { ShareSwarm } from "@/lib/share";
import s from "./ShareButtons.module.css";

const load = () => import("./ShareMenuBody");
const Body = lazy(load);

/**
 * The swarm header's Share button: a menu to copy its link, post it, take its badge or embed, cite it, or make a
 * time-lapse. Every swarm page carries the button, few readers open it: the menu's code loads as a pointer or focus
 * reaches the button (ShareMenuBody), and stays once it has.
 */
export function ShareMenu({ swarm }: { swarm: ShareSwarm }) {
  const [open, setOpen] = useState(false);
  const [wanted, setWanted] = useState(false);
  const [note, setNote] = useState("");
  const trigger = useRef<HTMLButtonElement>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const id = useId();
  const show = (o: boolean) => {
    setWanted(true);
    setOpen(o);
  };
  return (
    <div ref={wrap} className={s.menuWrap}>
      <button
        ref={trigger}
        type="button"
        className={`btn ${s.trigger}`}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => show(!open)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && !open) {
            e.preventDefault();
            show(true);
          }
        }}
        onPointerEnter={() => void load()}
        onFocus={() => void load()}
      >
        <ShareIcon />
        <span aria-live="polite">{note || "Share"}</span>
        <svg className={s.caret} width="12" height="12" viewBox="0 0 12 12" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round">
          <path d="M3 4.5 6 7.5 9 4.5" />
        </svg>
      </button>
      {wanted && (
        <Suspense>
          <Body swarm={swarm} id={id} open={open} setOpen={setOpen} trigger={trigger} wrap={wrap} say={setNote} />
        </Suspense>
      )}
    </div>
  );
}

export function ShareIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M9 11.5V2.5M5.5 6 9 2.5 12.5 6M4 9.5v5h10v-5" />
    </svg>
  );
}
