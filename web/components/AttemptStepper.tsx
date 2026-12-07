"use client";

import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import s from "./Attempts.module.css";
import { isStill } from "@/lib/still";

export type AttemptMeta = { n: number; tone: string; label: string; short: string; gap?: string };

const ATTEMPT = /^#attempt-(\d+)$/;

/**
 * Flips through a task's attempts, or shows one beside the one before it. `#attempt-<n>` in the address picks one, and
 * the address follows the attempt shown; a link to an attempt on the page picks it and scrolls to it, even when the
 * address already names it.
 */
export function AttemptStepper({ metas, panels }: { metas: AttemptMeta[]; panels: ReactNode[] }) {
  const last = metas.length - 1;
  const [at, setAt] = useState(last);
  const [pair, setPair] = useState(false);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);
  const track = useRef<HTMLDivElement>(null);
  const [jump, setJump] = useState(0);

  useEffect(() => {
    const pick = (hash: string) => {
      const m = ATTEMPT.exec(hash);
      const i = m ? Number(m[1]) - 1 : -1;
      if (i < 0 || i > last) return false;
      setAt(i);
      setJump((j) => j + 1);
      return true;
    };
    const onHash = () => pick(window.location.hash);
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element | null)?.closest?.("a[href^='#attempt-']");
      const hash = a?.getAttribute("href") ?? "";
      if (!a || !pick(hash)) return;
      e.preventDefault();
      if (window.location.hash !== hash) window.history.pushState(null, "", hash);
    };
    onHash();
    window.addEventListener("hashchange", onHash);
    document.addEventListener("click", onClick);
    return () => {
      window.removeEventListener("hashchange", onHash);
      document.removeEventListener("click", onClick);
    };
  }, [last]);

  useEffect(() => {
    if (!jump) return;
    const smooth = !isStill();
    document.getElementById("attempts")?.scrollIntoView({ behavior: smooth ? "smooth" : "auto", block: "start" });
  }, [jump]);

  useEffect(() => {
    const t = tabs.current[at];
    const box = track.current;
    if (!t || !box) return;
    const l = t.offsetLeft - box.clientWidth / 2 + t.offsetWidth / 2;
    box.scrollTo({ left: Math.max(0, l) });
  }, [at]);

  const lo = pair && last > 0 ? 1 : 0;
  const right = Math.max(lo, at);
  const left = pair ? right - 1 : -1;

  const go = (i: number, focus = false) => {
    const j = Math.max(lo, Math.min(last, i));
    setAt(j);
    if (focus) tabs.current[j]?.focus();
    const hash = `#attempt-${metas[j].n}`;
    if (window.location.hash !== hash) window.history.replaceState(null, "", hash);
  };
  const key = (e: KeyboardEvent) => {
    const to = e.key === "ArrowRight" ? right + 1 : e.key === "ArrowLeft" ? right - 1 : e.key === "Home" ? lo : e.key === "End" ? last : undefined;
    if (to === undefined) return;
    e.preventDefault();
    go(to, true);
  };

  return (
    <div className={s.box}>
      <div className={s.bar}>
        <div className={s.tools}>
          <span className={s.where} aria-live="polite">
            {pair ? `Attempt ${metas[left]?.n} beside attempt ${metas[right].n}` : `Attempt ${metas[right].n} of ${metas.length}`}
          </span>
          <button className={s.tool} onClick={() => right > lo && go(right - 1)} aria-disabled={right <= lo || undefined} aria-label="The attempt before">
            ←
          </button>
          <button className={s.tool} onClick={() => right < last && go(right + 1)} aria-disabled={right === last || undefined} aria-label="The attempt after">
            →
          </button>
          <button
            className={`${s.tool} ${s.pairTool}`}
            aria-pressed={pair}
            onClick={() => {
              setPair(!pair);
              if (!pair && at === 0 && last > 0) setAt(1);
            }}
          >
            Side by side
          </button>
        </div>
        <div className={s.track} ref={track}>
          <div role="tablist" aria-label="Attempts" className={s.tabs} onKeyDown={key}>
            {metas.map((m, i) => (
              <div key={m.n} className={s.step}>
                {i > 0 && (
                  <span className={s.link} aria-hidden="true">
                    {m.gap && <span>{m.gap}</span>}
                  </span>
                )}
                <button
                  ref={(el) => {
                    tabs.current[i] = el;
                  }}
                  role="tab"
                  id={`attempt-tab-${m.n}`}
                  aria-selected={i === right}
                  aria-controls={`attempt-${m.n}`}
                  title={m.label !== m.short ? m.label : undefined}
                  tabIndex={i === right ? 0 : -1}
                  className={`${s.tab} ${m.tone ? s[m.tone] : ""}${i === left ? ` ${s.paired}` : ""}`}
                  onClick={() => go(i)}
                >
                  <span className="sr-only">Attempt</span>
                  <span className={s.bead}>{m.n}</span>
                  <span className={s.tabLabel}>{m.short}</span>
                </button>
              </div>
            ))}
          </div>
        </div>
      </div>
      <div className={pair ? s.pairView : undefined}>
        {panels.map((p, i) => {
          const shown = i === right || i === left;
          return (
            <div
              key={metas[i].n}
              id={`attempt-${metas[i].n}`}
              role="tabpanel"
              aria-labelledby={`attempt-tab-${metas[i].n}`}
              hidden={!shown}
              className={i === left ? s.before : undefined}
            >
              {p}
            </div>
          );
        })}
      </div>
    </div>
  );
}
