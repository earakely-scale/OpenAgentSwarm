"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, useTransition } from "react";
import { useKeptStill } from "@/lib/still";
import s from "./PartFailed.module.css";

const clock = () => new Date().toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });

/**
 * Reads the page again, for a part of it the index didn't answer: the part takes its place once its read succeeds, and
 * this leaves with it. A try that the index didn't answer either says when it was.
 */
export function TryAgain({ describedBy, primary }: { describedBy?: string; primary?: boolean }) {
  const router = useRouter();
  const [pending, start] = useTransition();
  const [tried, setTried] = useState<string>();
  const was = useRef(false);
  useEffect(() => {
    if (was.current && !pending) setTried(clock());
    was.current = pending;
  }, [pending]);
  return (
    <>
      <button
        type="button"
        className={`btn btn-sm${primary ? " btn-primary" : ""}`}
        aria-describedby={describedBy}
        aria-disabled={pending || undefined}
        onClick={() => !pending && start(() => router.refresh())}
      >
        {pending ? "Reading again…" : "Try again"}
      </button>
      <span className={s.tried} role="status">
        {tried && !pending ? `Tried again at ${tried}: still not answering.` : ""}
      </span>
    </>
  );
}

/** What the page does about a part it couldn't read meanwhile: reads itself again every 30 seconds (AutoRefresh), or,
 * while the reader holds the site still, waits for them. */
export function OnItsOwn() {
  return useKeptStill() ? "and, held still, the page waits for you to try again" : "and the page tries again every 30 seconds";
}
