"use client";

import { usePathname } from "next/navigation";
import { useEffect, useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";

/**
 * A modal sheet as the join sheet draws it: from the bottom on a phone, centred on a wider screen. Tab stays inside,
 * Escape and the backdrop close it, and focus goes back where it came from (`returnTo`, when what opened it is gone by
 * the time it opens, else what had focus then). While `cancel` is given, work is under way
 * that closing would throw away: Escape calls it instead and the backdrop does nothing. It is drawn at the end of the
 * body, above every stacking context the button that opened it sits in.
 *
 * It has no stylesheet of its own: `classes` gives its frame's look, Sheet's from the share stylesheet. Code loaded
 * lazily passes its own, since the share stylesheet in a lazy chunk splits the one every swarm page loads first.
 */
export function SheetFrame({
  eyebrow,
  title,
  onClose,
  cancel,
  wide,
  returnTo,
  classes: c,
  children,
}: {
  eyebrow?: string;
  title: string;
  onClose: () => void;
  cancel?: () => void;
  returnTo?: HTMLElement;
  wide?: boolean;
  classes: { sheet: string; head: string; line: string; wide?: string };
  children: ReactNode;
}) {
  const sheet = useRef<HTMLDivElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  const done = useRef(onClose);
  done.current = onClose;
  const busy = useRef(cancel);
  busy.current = cancel;
  const id = useId();
  const backTo = useRef(returnTo);
  // A page change from outside the sheet (the command palette, Back) ends it, as leaving the page would.
  const path = usePathname();
  const at = useRef(path);
  useEffect(() => {
    // Unmounting the sheet's contents ends any work under way in them, as a time-lapse's encoding.
    if (path !== at.current) {
      at.current = path;
      done.current();
    }
  }, [path]);
  useEffect(() => {
    const back = backTo.current ?? (document.activeElement as HTMLElement | null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") (busy.current ?? done.current)();
      if (e.key !== "Tab" || !sheet.current) return;
      const all = [...sheet.current.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([disabled]), textarea, select, video[controls], [tabindex]:not([tabindex="-1"])')].filter(
        (el) => el.offsetParent !== null,
      );
      if (!all.length) return;
      const first = all[0];
      const last = all[all.length - 1];
      const inside = sheet.current.contains(document.activeElement);
      if (e.shiftKey && (document.activeElement === first || !inside)) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (document.activeElement === last || !inside)) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    close.current?.focus();
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = overflow;
      if (back?.isConnected) back.focus();
    };
  }, []);
  return createPortal(
    <div className="sheet-backdrop" onClick={() => !busy.current && done.current()}>
      <div ref={sheet} className={`sheet ${c.sheet}${wide && c.wide ? ` ${c.wide}` : ""}`} role="dialog" aria-modal="true" aria-labelledby={id} onClick={(e) => e.stopPropagation()}>
        <div className={c.head}>
          <div style={{ minWidth: 0 }}>
            {eyebrow && <div className={`eyebrow ${c.line}`}>{eyebrow}</div>}
            <h2 id={id} style={{ marginTop: 6 }}>
              {title}
            </h2>
          </div>
          <button ref={close} type="button" className="btn btn-sm" onClick={() => done.current()}>
            Close
          </button>
        </div>
        {children}
      </div>
    </div>,
    document.body,
  );
}
