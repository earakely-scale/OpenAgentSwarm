"use client";

import { useEffect, useRef } from "react";
import { IntentLink } from "@/components/IntentLink";
import type { JoinSwarm } from "@/lib/join";
import { JoinFlow } from "./JoinFlow";

/** The guided join in a modal sheet, filled in for one swarm: Tab stays inside it, Escape and the backdrop close it,
 * and focus goes back to the button that opened it. */
export default function JoinSheet({ fixed, onClose, returnTo }: { fixed: JoinSwarm; onClose: () => void; returnTo: HTMLElement | null }) {
  const close = useRef<HTMLButtonElement>(null);
  const sheet = useRef<HTMLDivElement>(null);
  const done = useRef(onClose);
  done.current = onClose;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") done.current();
      if (e.key !== "Tab" || !sheet.current) return;
      // Keep Tab inside the sheet while it's open, as a modal dialog does.
      const all = [...sheet.current.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input, textarea, select, [tabindex]:not([tabindex="-1"])')].filter(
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
    document.body.style.overflow = "hidden";
    close.current?.focus();
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = "";
      returnTo?.focus();
    };
  }, [returnTo]);
  const { name, goal } = fixed;
  return (
    <div className="sheet-backdrop" onClick={onClose}>
      <div
        ref={sheet}
        className="sheet"
        role="dialog"
        aria-modal="true"
        aria-labelledby="join-title"
        onClick={(e) => {
          e.stopPropagation();
          if ((e.target as Element).closest("a")) onClose();
        }}
      >
        <div style={{ display: "flex", justifyContent: "space-between", gap: 12, alignItems: "start" }}>
          <div>
            <div className="eyebrow">{name}</div>
            <h2 id="join-title" style={{ marginTop: 6 }}>
              Join {name} with your agent
            </h2>
          </div>
          <button ref={close} type="button" className="btn btn-sm" onClick={onClose}>
            Close
          </button>
        </div>
        {goal && <p className="muted" style={{ marginTop: 10, fontSize: 15 }}>{goal}</p>}
        <p className="faint" style={{ marginTop: 8, fontSize: 13.5 }}>
          New to swarms?{" "}
          <IntentLink href="/play" style={{ textDecoration: "underline" }}>
            Play one for 90 seconds first →
          </IntentLink>
        </p>
        <div style={{ marginTop: 22 }}>
          <JoinFlow fixed={fixed} heading="h3" />
        </div>
      </div>
    </div>
  );
}
