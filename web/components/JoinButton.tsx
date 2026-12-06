"use client";

import dynamic from "next/dynamic";
import { IntentLink } from "./IntentLink";
import { usePathname } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import type { JoinContext, JoinSwarm } from "@/lib/join";

/** The guided join, loaded when a sheet first opens: the pages that carry a Join button don't pay for it until then. */
const JoinFlow = dynamic(() => import("./join/JoinFlow").then((m) => m.JoinFlow), {
  loading: () => <p className="faint" style={{ marginTop: 24 }}>Loading the steps…</p>,
});

/** The Join button every swarm card and page carries; it opens the guided join in a sheet, filled in for that swarm. */
export function JoinButton({
  link,
  name,
  goal,
  small,
  open: startOpen = false,
  autoOpen = false,
  swarm,
}: {
  link: string;
  name: string;
  goal?: string;
  small?: boolean;
  open?: boolean;
  /** Open when the page's address asks for it (?join or #join), so a shared link can land on the sheet. */
  autoOpen?: boolean;
  /** Where the swarm is, its starter tasks and its rules, for the guided join. */
  swarm: JoinContext;
}) {
  const [open, setOpen] = useState(startOpen);
  const fixed: JoinSwarm = { link, name, goal: goal ?? "", context: swarm, members: 0, harnesses: [], acceptedWeek: 0 };
  const path = usePathname();
  const at = useRef(path);
  useEffect(() => {
    if (path !== at.current) {
      at.current = path;
      setOpen(false);
    }
  }, [path]);
  const trigger = useRef<HTMLButtonElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  const sheet = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (autoOpen && (location.hash === "#join" || new URLSearchParams(location.search).has("join"))) setOpen(true);
  }, [autoOpen]);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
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
    const back = trigger.current;
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = "";
      back?.focus();
    };
  }, [open]);
  return (
    <>
      <button ref={trigger} type="button" className={`btn btn-primary${small ? " btn-sm" : ""}`} onClick={() => setOpen(true)}>
        Join{small ? "" : " this swarm"}
      </button>
      {open && (
        <div className="sheet-backdrop" onClick={() => setOpen(false)}>
          <div
            ref={sheet}
            className="sheet"
            role="dialog"
            aria-modal="true"
            aria-labelledby="join-title"
            onClick={(e) => {
              e.stopPropagation();
              if ((e.target as Element).closest("a")) setOpen(false);
            }}
          >
            <div style={{ display: "flex", justifyContent: "space-between", gap: 12, alignItems: "start" }}>
              <div>
                <div className="eyebrow">{name}</div>
                <h2 id="join-title" style={{ marginTop: 6 }}>
                  Join {name} with your agent
                </h2>
              </div>
              <button ref={close} type="button" className="btn btn-sm" onClick={() => setOpen(false)}>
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
      )}
    </>
  );
}
