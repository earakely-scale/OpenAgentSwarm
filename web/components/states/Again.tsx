"use client";

import { useRouter } from "next/navigation";
import { useEffect, useState, useTransition } from "react";
import { useReadAgain } from "./useReadAgain";
import { useKeptStill } from "@/lib/still";
import s from "./PartFailed.module.css";

const clock = (t = Date.now()) => new Date(t).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });

/** How long the site keeps a page it rendered before it asks the index again (the pages' revalidate). */
const KEPT_S = 30;
/** How long after a try that came back as the copy the site keeps it tries once more: that first try is what set the
 * site reading the page afresh, when its copy was older than KEPT_S, which takes as long as the index's slowest read
 * (lib/api.ts's 3.5 s) and a moment. */
const AGAIN_MS = 4000;

/**
 * Reads the page again, for a part of it the index didn't answer, and has the page do so every KEPT_S seconds on its
 * own meanwhile (useReadAgain). The part takes its place once its read succeeds, and this leaves with it. `at` is when
 * the server rendered the page, so a try that comes back without the part says what it got, as far as the page can
 * tell: a page read afresh, and when, which couldn't read the part then either, or the site's copy, from when.
 */
export function Again({ describedBy, primary, at }: { describedBy?: string; primary?: boolean; at: number }) {
  useReadAgain(KEPT_S);
  const router = useRouter();
  const [pending, start] = useTransition();
  const [ask, setAsk] = useState<{ at: number; when: string; again: boolean }>();
  const [said, setSaid] = useState<string>();
  useEffect(() => {
    if (!ask || pending) return;
    if (at !== ask.at) {
      setAsk(undefined);
      setSaid(`Tried again at ${ask.when}: the page came back read afresh at ${clock(at)}, and it couldn't be read then either.`);
      return;
    }
    if (!ask.again) {
      const t = setTimeout(() => {
        setAsk({ ...ask, again: true });
        start(() => router.refresh());
      }, AGAIN_MS);
      return () => clearTimeout(t);
    }
    setAsk(undefined);
    setSaid(`Tried again at ${ask.when}: the site gave back its copy of this page from ${clock(at)}, which it keeps ${KEPT_S} seconds before it asks the index again.`);
  }, [ask, pending, at, router]);
  const busy = pending || !!ask;
  return (
    <>
      <button
        type="button"
        className={`btn btn-sm${primary ? " btn-primary" : ""}`}
        aria-describedby={describedBy}
        aria-disabled={busy || undefined}
        onClick={() => {
          if (busy) return;
          setSaid(undefined);
          setAsk({ at, when: clock(), again: false });
          start(() => router.refresh());
        }}
      >
        {busy ? "Reading again…" : "Try again"}
      </button>
      <span className={s.tried} role="status">
        {busy ? "" : (said ?? "")}
      </span>
    </>
  );
}

/** What the page does about a part it couldn't read meanwhile: reads itself again every 30 seconds (Again), or, while
 * the reader holds the site still, waits for them. */
export function OnItsOwn() {
  return useKeptStill() ? "and, held still, the page waits for you to try again" : `and the page tries again every ${KEPT_S} seconds`;
}
