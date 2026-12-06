"use client";

import { usePathname } from "next/navigation";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import type { JoinContext, JoinSwarm } from "@/lib/join";

/** The sheet and the guided join in it, loaded as a pointer or focus reaches the button: the pages that carry a Join
 * button don't pay for them until then. */
const load = () => import("./join/JoinSheet");
const JoinSheet = lazy(load);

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
  useEffect(() => {
    if (autoOpen && (location.hash === "#join" || new URLSearchParams(location.search).has("join"))) setOpen(true);
  }, [autoOpen]);
  return (
    <>
      <button
        ref={trigger}
        type="button"
        className={`btn btn-primary${small ? " btn-sm" : ""}`}
        onClick={() => setOpen(true)}
        onPointerEnter={() => void load()}
        onFocus={() => void load()}
      >
        Join{small ? "" : " this swarm"}
      </button>
      {open && (
        <Suspense
          fallback={
            <div className="sheet-backdrop" role="status" onClick={() => setOpen(false)}>
              <p className="sheet faint">Loading the steps…</p>
            </div>
          }
        >
          <JoinSheet fixed={fixed} onClose={() => setOpen(false)} returnTo={trigger.current} />
        </Suspense>
      )}
    </>
  );
}
