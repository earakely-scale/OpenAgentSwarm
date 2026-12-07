"use client";

import { usePathname } from "next/navigation";
import { useEffect, useSyncExternalStore } from "react";
import { navDone, navFrom, watchNav } from "@/lib/nav";
import { NAV_STYLE } from "./navStyle";

const always = () => () => {};

/** The longest the bar waits for a page before it gives up on it: the move failed, or became a full load. */
const GIVE_UP_MS = 15_000;

/**
 * A thin bar across the top of the window while a link's page is on its way, for the moves the page a link fetched as
 * it was reached for doesn't answer at once: a tap, a slow network, a page no one has read lately. It shows only once
 * the move has taken a moment, so a move that is instant shows nothing. It puts the moves' styles in the head
 * (navStyle.ts) once the page is in the browser.
 */
export function NavProgress() {
  const path = usePathname();
  const hydrated = useSyncExternalStore(always, () => true, () => false);
  const from = useSyncExternalStore(watchNav, navFrom, () => undefined);
  useEffect(() => {
    if (!from) return;
    const shown = () => location.href !== from;
    if (shown()) return navDone();
    const every = setInterval(() => shown() && navDone(), 100);
    const late = setTimeout(navDone, GIVE_UP_MS);
    return () => {
      clearInterval(every);
      clearTimeout(late);
    };
  }, [from, path]);
  return (
    <>
      {hydrated && (
        <style href="oas-nav" precedence="oas-nav">
          {NAV_STYLE}
        </style>
      )}
      <div className="nav-progress" data-on={from ? "" : undefined} aria-hidden="true" />
    </>
  );
}
