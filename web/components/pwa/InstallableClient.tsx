"use client";

import { useEffect, useState } from "react";
import { UpdateNotice } from "./UpdateNotice";

/**
 * Starts the service worker's side of the page once the page has loaded and gone idle, so it never competes with what
 * the visitor came for; an embed in another site's frame, and the dev server, start none. The update notice ships with
 * the page rather than on demand: it shows after a deploy, when the files of the build this page came with may be gone.
 */
export function InstallableClient({ off }: { off: boolean }) {
  const [stale, setStale] = useState(false);
  useEffect(() => {
    if (process.env.NODE_ENV !== "production" || !("serviceWorker" in navigator) || window.top !== window.self || location.pathname.startsWith("/embed/")) return;
    let stop: (() => void) | undefined;
    let gone = false;
    let idle: number | undefined;
    const go = () =>
      void import("@/lib/pwa/register")
        .then((m) => {
          if (!gone) stop = m.start({ off, onStale: () => setStale(true) });
        })
        .catch(() => {});
    // Safari has no idle callbacks.
    const idles = typeof window.requestIdleCallback === "function";
    const later = () => {
      idle = idles ? window.requestIdleCallback(go, { timeout: 5000 }) : window.setTimeout(go, 2000);
    };
    if (document.readyState === "complete") later();
    else window.addEventListener("load", later, { once: true });
    return () => {
      gone = true;
      stop?.();
      window.removeEventListener("load", later);
      if (idle !== undefined) {
        if (idles) window.cancelIdleCallback(idle);
        else window.clearTimeout(idle);
      }
    };
  }, [off]);
  return stale ? <UpdateNotice /> : null;
}
