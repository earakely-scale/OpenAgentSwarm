"use client";

import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import s from "./Thread.module.css";

/** Text cut to a few lines with a fade, and a button to read all of it once it's longer than that. */
export function Clamp({ lines = 6, children }: { lines?: number; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const [over, setOver] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () => setOver(el.scrollHeight > el.clientHeight + 4);
    check();
    // The box keeps its height while the text inside reflows as the fonts arrive, so they're a reason to look again.
    const ro = new ResizeObserver(check);
    ro.observe(el);
    document.fonts.addEventListener("loadingdone", check);
    void document.fonts.ready.then(check);
    return () => {
      ro.disconnect();
      document.fonts.removeEventListener("loadingdone", check);
    };
  }, []);
  return (
    <div className={s.clampBox}>
      <div ref={ref} className={open ? undefined : `${s.clamp}${over ? ` ${s.faded}` : ""}`} style={{ "--lines": lines } as CSSProperties}>
        {children}
      </div>
      {(over || open) && (
        <button type="button" className={s.clampBtn} aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? "Show less" : "Show all"}
        </button>
      )}
    </div>
  );
}
