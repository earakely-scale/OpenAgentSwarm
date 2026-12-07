"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useId } from "react";
import { isLeaving, leave } from "@/lib/leaving";
import { heldStill } from "@/lib/still";

/** When the page last read the index again, whichever part of it asked: each refresh puts off the next scheduled one. */
let refreshedAt = 0;
/** How many mounted parts hold refreshes off. */
let held = 0;

/**
 * Holds refresh off until the returned function is called: a not-found page inside a swarm's layout answers its own
 * read with a 404, which Next takes for a reason to load the whole document again.
 */
export function holdRefresh() {
  held++;
  return () => {
    held--;
  };
}

if (typeof document !== "undefined") {
  document.addEventListener(
    "click",
    (e) => {
      const a = e.target instanceof Element ? e.target.closest("a[href]") : null;
      if (!(a instanceof HTMLAnchorElement) || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      if (a.origin === location.origin && !a.hasAttribute("download") && (!a.target || a.target === "_self")) leave();
    },
    true,
  );
  window.addEventListener("popstate", leave);
}

/** Reads the page's data again, as router.refresh does, and counts it toward AutoRefresh's schedule. */
export function refresh(router: { refresh: () => void }) {
  if (held || isLeaving()) return;
  refreshedAt = Date.now();
  router.refresh();
}

/** A live page's say in whether a scheduled refresh would bring anything: false while it has seen nothing new. */
let wanted: (() => boolean) | undefined;
/** However quiet its swarm, a live page still reads the index this often, for what its events don't carry. */
const QUIET_REFRESH_MS = 5 * 60_000;

/** Lets a live page skip AutoRefresh's reads while nothing has happened since its own; returns how to stop. */
export function wantRefresh(f: () => boolean) {
  wanted = f;
  return () => {
    if (wanted === f) wanted = undefined;
  };
}

/**
 * Reloads the page's data while it is visible once `seconds` pass with no refresh, so a swarm's page stays current
 * without a reload, and at once when a tab hidden that long is seen again. A live page that has seen no event since
 * its read (wantRefresh) is read again only every few minutes, and a refresh it makes itself counts, so the two don't
 * pile up. A hidden tab is never refreshed.
 */
export function AutoRefresh({ seconds = 30 }: { seconds?: number }) {
  const router = useRouter();
  useEffect(() => {
    refreshedAt = Date.now();
    let id: ReturnType<typeof setTimeout>;
    const worth = () => !heldStill() && (!wanted || wanted() || Date.now() - refreshedAt >= QUIET_REFRESH_MS);
    const due = () => {
      const wait = refreshedAt + seconds * 1000 - Date.now();
      if (wait > 0) {
        id = setTimeout(due, wait);
        return;
      }
      if (document.visibilityState === "visible" && worth()) refresh(router);
      id = setTimeout(due, seconds * 1000);
    };
    const onVisible = () => {
      if (document.visibilityState === "visible" && Date.now() - refreshedAt >= seconds * 1000 && worth()) refresh(router);
    };
    id = setTimeout(due, seconds * 1000);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearTimeout(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [router, seconds]);
  return null;
}

const STALE_MS = 90_000;
const reads = new Map<string, number>(); // each mounted Freshen's read, by when the index answered it
let timer: ReturnType<typeof setTimeout> | undefined;
let tries = 0;
let triedOn = "";

const stale = () => [...reads.values()].some((t) => Date.now() - t > STALE_MS);

/** Refreshes while a read is stale, a few times a page: a refresh can come back before the cache refetched. */
function retry(again: () => void) {
  if (timer || tries >= 3 || !stale()) return;
  tries++;
  timer = setTimeout(() => {
    timer = undefined;
    if (!stale()) return;
    again();
    retry(again);
  }, 1500 * tries);
}

/**
 * Reloads within seconds a page a cache served from an old read of the index (`at`, when the index answered it): the
 * cache refetches on that first read, so a later one is fresh. One timer however many reads the page hands in.
 */
export function Freshen({ at }: { at?: string }) {
  const router = useRouter();
  const path = usePathname();
  const key = useId();
  useEffect(() => {
    if (path !== triedOn) {
      triedOn = path;
      tries = 0;
    }
    const t = at ? Date.parse(at) : NaN;
    if (Number.isFinite(t)) reads.set(key, t);
    retry(() => refresh(router));
    return () => {
      reads.delete(key);
    };
  }, [at, path, router, key]);
  return null;
}
