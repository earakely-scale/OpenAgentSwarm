"use client";

import { useRouter } from "next/navigation";
import { startTransition, useEffect, useState } from "react";
import { isBusy } from "@/lib/leaving";
import { RETRY_S } from "@/lib/states";
import { heldStill, useKeptStill } from "@/lib/still";
import s from "./Down.module.css";

/** When the reader last tried this page again, across the boundary's renders: one that fails again mounts this
 * afresh. A try of its own the page doesn't say: the note says how often it makes them. */
let lastTry: string | undefined;

const clock = () => new Date().toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });

function tryAgain(router: { refresh: () => void }, reset: () => void, asked = true) {
  if (asked) lastTry = clock();
  startTransition(() => {
    router.refresh();
    reset();
  });
}

/**
 * What a page that couldn't be read does about it: it reads itself again every RETRY_S seconds while it's on screen and
 * the reader isn't busy with it or holding the site still, and offers to now. A try that fails again says when it was. With `every` 0 it only
 * offers: a render that failed fails the same way until what it shows changes.
 */
export function Retry({ reset, label = "Try again now", every = RETRY_S }: { reset: () => void; label?: string; every?: number }) {
  const router = useRouter();
  const [tried] = useState(lastTry);
  const held = useKeptStill();
  useEffect(() => {
    if (!every) return;
    const t = setInterval(() => {
      // Never over a reader on their way elsewhere, typing or reading a selection, nor one holding the site still: the
      // next try comes soon enough.
      if (document.visibilityState !== "visible" || isBusy() || heldStill()) return;
      tryAgain(router, reset, false);
    }, every * 1000);
    return () => clearInterval(t);
  }, [router, reset, every]);
  return (
    <>
      <button type="button" className="btn btn-sm btn-primary" onClick={() => tryAgain(router, reset)}>
        {label}
      </button>
      <span className={s.retryNote} role="status">
        {tried ? `Tried at ${tried}; ${every ? "still not answering" : "it failed again"}. ` : ""}
        {!every ? "" : held ? "Held still, it waits for you to try again." : `It tries again every ${every} seconds on its own.`}
      </span>
    </>
  );
}
