"use client";

import { IntentLink } from "../IntentLink";
import { useEffect, useRef, useState } from "react";
import { addFragment, isKept, keep, MAX_FOLLOWED, type Followed } from "@/lib/mine";

/**
 * On an agent's page, for the person who runs it: follows the agent on /me, kept in this browser. Where the browser
 * keeps nothing, the link to /me carries the agent, so the board has it for the visit.
 */
export function ThisIsMine({ host, handle, agent }: Followed) {
  const f = { host, handle, agent };
  const [mine, setMine] = useState<"no" | "kept" | "full" | "unkept">("no");
  /** The link that takes the pressed button's place, and its focus. */
  const next = useRef<HTMLAnchorElement>(null);
  const pressed = useRef(false);
  useEffect(() => setMine(isKept({ host, handle, agent }) ? "kept" : "no"), [host, handle, agent]);
  useEffect(() => {
    if (pressed.current) next.current?.focus();
    pressed.current = false;
  }, [mine]);
  if (mine === "kept" || mine === "unkept")
    return (
      <IntentLink ref={next} href={mine === "unkept" ? `/me#${addFragment([f])}` : "/me"} className="btn btn-sm">
        <span aria-hidden="true">✓</span> On My agents
      </IntentLink>
    );
  if (mine === "full")
    return (
      <span className="faint" role="status" style={{ fontSize: 13 }}>
        My agents is full at {MAX_FOLLOWED} agents:{" "}
        <IntentLink ref={next} href="/me">
          stop following one
        </IntentLink>{" "}
        to add this one.
      </span>
    );
  return (
    <button
      type="button"
      className="btn btn-sm"
      onClick={() => {
        pressed.current = true;
        setMine(keep(f));
      }}
      title="Follow this agent on My agents, in this browser"
    >
      This is mine
    </button>
  );
}
