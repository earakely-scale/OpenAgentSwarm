"use client";

import { usePathname, useRouter } from "next/navigation";
import { startTransition, useCallback, useEffect, useRef, useState } from "react";
import { isBusy } from "@/lib/leaving";
import { RETRY_S } from "@/lib/states";
import { heldStill, useKeptStill } from "@/lib/still";
import s from "./Down.module.css";

/** The reader's last try of a page, kept across the boundary's renders: a try the server answers but whose render fails
 * again in the browser mounts this afresh, within moments. */
let lastTry: { path: string; at: string; t: number } | undefined;
const LAST_TRY_MS = 10_000;

const clock = () => new Date().toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });

/** Whether the server renders the page now, the page or that it isn't there. Next takes a read of the page that
 * answers with an error for one it can't take in place and loads the whole document again, so a page that failed is
 * asked first, without its body. */
async function answers() {
  try {
    return (await fetch(location.href, { method: "HEAD", cache: "no-store" })).status < 500;
  } catch {
    return false;
  }
}

/**
 * What a page that couldn't be read does about it: it asks the server for itself again every RETRY_S seconds while it's
 * on screen and the reader isn't busy with it or holding the site still, offers to now, and takes the page in place
 * once the server renders it. A try the reader made that fails again says when it was. With `every` 0 it only offers:
 * a render that failed fails the same way until what it shows changes.
 */
export function Retry({ reset, label = "Try again now", every = RETRY_S }: { reset: () => void; label?: string; every?: number }) {
  const router = useRouter();
  const path = usePathname() ?? "";
  const [tried, setTried] = useState(() => (lastTry?.path === path && Date.now() - lastTry.t < LAST_TRY_MS ? lastTry.at : undefined));
  const [trying, setTrying] = useState(false);
  const inFlight = useRef(false);
  const held = useKeptStill();
  const again = useCallback(
    async (asked: boolean) => {
      if (inFlight.current) return;
      inFlight.current = true;
      setTrying(true);
      const at = clock();
      if (asked) lastTry = { path, at, t: Date.now() };
      const ok = await answers();
      inFlight.current = false;
      setTrying(false);
      if (ok)
        return startTransition(() => {
          router.refresh();
          reset();
        });
      if (asked) setTried(at);
    },
    [router, reset, path],
  );
  useEffect(() => {
    if (!every) return;
    const t = setInterval(() => {
      // Never over a reader on their way elsewhere, typing or reading a selection, nor one holding the site still: the
      // next try comes soon enough.
      if (document.visibilityState !== "visible" || isBusy() || heldStill()) return;
      void again(false);
    }, every * 1000);
    return () => clearInterval(t);
  }, [again, every]);
  return (
    <>
      <button type="button" className="btn btn-sm btn-primary" aria-disabled={trying || undefined} onClick={() => void again(true)}>
        {trying ? "Trying…" : label}
      </button>
      <span className={s.retryNote} role="status">
        {tried && !trying ? `Tried at ${tried}; ${every ? "still not answering" : "it failed again"}. ` : ""}
        {!every ? "" : held ? "Held still, it waits for you to try again." : `It tries again every ${every} seconds on its own.`}
      </span>
    </>
  );
}
