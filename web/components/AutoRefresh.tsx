"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useId, useTransition } from "react";
import { isLanding, setLanding } from "@/lib/landing";
import { isBusy, isLeaving, leave } from "@/lib/leaving";
import type { LiveEvent } from "@/lib/live";
import type { FeedSnap } from "./live/feed";
import { readAgain } from "@/lib/readAgain";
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

/** What a Navigation API navigate event says, where the browser has one. */
type Navigate = Event & {
  navigationType: "push" | "replace" | "reload" | "traverse";
  userInitiated: boolean;
  destination: { url: string; sameDocument: boolean };
};

/** Until when the reader is on the way to a page the browser loads itself (beforeunload). */
let unloadingUntil = 0;
function unload() {
  leave();
  unloadingUntil = Date.now() + 10_000;
}

/**
 * As a navigation the browser starts (an address typed, a bookmark, Reload) sets off, Safari and Firefox cancel the
 * page's requests in flight, before pagehide. Next takes a refresh cancelled so for one that failed and loads the page
 * again, which calls off the reader's navigation and keeps them where they were. While they leave, such a load of the
 * page they're leaving, which the page starts itself, is called off. At an address with a fragment (a picked agent, a
 * moment) that load is of the very address the page is at, which Safari carries out within the page and still calls
 * the reader's navigation off for: while the browser loads another page, the page goes nowhere it already is.
 */
function stayGone(e: Event) {
  const n = e as Navigate;
  if (!isLeaving() || n.userInitiated || !n.cancelable || (n.navigationType !== "push" && n.navigationType !== "replace")) return;
  if (n.destination.sameDocument) {
    if (Date.now() < unloadingUntil && n.destination.url === location.href) n.preventDefault();
    return;
  }
  const to = new URL(n.destination.url);
  if (to.origin === location.origin && to.pathname + to.search === location.pathname + location.search) n.preventDefault();
}

type Router = { refresh: () => void };
/** The refresh waiting for the reader to be still, and the page it is of: a move to another page drops it. */
let pending: { router: Router; path: string } | undefined;
let pendingTimer: ReturnType<typeof setTimeout> | undefined;
const STILL_CHECK_MS = 2000;
/** AutoRefresh's transition, which says when a refresh it starts has landed (setLanding). */
let land: ((read: () => void) => void) | undefined;
/** However long a refresh takes to land, the next one waits no longer than this for it. */
const LANDING_MS = 15_000;
let landingSince = 0;

/**
 * Marks the document (data-reading) while the page has a read of itself decided on and still to go out: a copy a cache
 * kept from long ago catching up (Freshen), or a read waiting for the reader to be still. Once it's gone, a read that
 * follows is one the page decided on later, for what it heard since.
 */
function marked() {
  document.documentElement.toggleAttribute("data-reading", !!(pending || timer));
}

function attempt() {
  tryRead();
  marked();
}

function tryRead() {
  clearTimeout(pendingTimer);
  const p = pending;
  if (!p) return;
  if (held || p.path !== location.pathname) {
    pending = undefined;
    return;
  }
  // One at a time: a read that starts while the last is landing can leave Next with parts of the page that neither
  // answer fills, which it takes for a tree it doesn't know and puts right by loading the whole page again.
  if (document.visibilityState !== "visible" || isBusy() || (isLanding() && Date.now() - landingSince < LANDING_MS)) {
    pendingTimer = setTimeout(attempt, STILL_CHECK_MS);
    return;
  }
  pending = undefined;
  refreshedAt = Date.now();
  // The router reads the address it knows, and lands with it: the page may have written its own since (a filter, a
  // picked item), which the router hasn't heard of, and the read would take the reader's back.
  history.replaceState(null, "", location.href);
  if (!land) return p.router.refresh();
  landingSince = Date.now();
  setLanding(true);
  land(() => p.router.refresh());
}

/**
 * Reads the page's data again, as router.refresh does, once the reader is still on it (lib/leaving.ts isBusy): never
 * while they leave it, type, select or scroll. It counts toward AutoRefresh's schedule.
 */
export function refresh(router: Router) {
  if (held) return;
  pending = { router, path: location.pathname };
  attempt();
}

/**
 * A part of the page that follows its swarm's events (components/live): the swarm, the newest event its read of the
 * index already holds, and which events it shows in place. AutoRefresh reads the page again only for what no part
 * shows, and then rarely.
 */
export type Follower = {
  swarm: string;
  after: number;
  snap: () => FeedSnap | undefined;
  shows?: (e: LiveEvent) => boolean;
  /** Events the page's server-drawn parts contradict the live ones over until it's read again: it is, soon. */
  soon?: (e: LiveEvent) => boolean;
  due?: () => number | undefined;
};
const followers = new Set<Follower>();
/** Something only a read of the index puts right: the feed missed events. */
let wanted = 0;

/** Registers a part that follows its swarm; returns how to stop. */
export function follow(f: Follower) {
  followers.add(f);
  return () => {
    followers.delete(f);
  };
}

/** Asks for a read of the page soon, once the reader is still: the live parts lack what only the index has. */
export function wantRead() {
  wanted = Date.now();
}

/** However quiet its swarm, a live page whose feed brought something no part of it shows reads the index at most this
 * often, a minute after the first such event at the soonest. A read that came back no newer (a cache that hasn't
 * caught up yet) puts the next one off twice as long, up to RARE_MAX_MS. */
const RARE_MS = 5 * 60_000;
const RARE_MAX_MS = 20 * 60_000;
const SETTLE_MS = 60_000;
/** A page whose feed has been unreachable this long falls back to reading the index every `seconds`. */
const DOWN_MS = 20_000;
let downSince = 0;

/** What the page's feed says now: whether it's down, the first event since the page's read that no part shows, the
 * latest a part wants the page read again for soon, and when the read goes out of date without an event saying so (a
 * lease that runs out). */
function followed(): { down: boolean; unshown?: LiveEvent; soon?: LiveEvent; due?: number; read?: string } | undefined {
  const all = [...followers];
  if (!all.length) return undefined;
  const swarm = all[0].swarm;
  const snap = all[0].snap();
  if (!snap) return undefined;
  if (snap.status === "offline") {
    downSince ||= Date.now();
    if (Date.now() - downSince >= DOWN_MS) return { down: true };
  } else downSince = 0;
  const mine = all.filter((f) => f.swarm === swarm);
  const after = Math.min(...mine.map((f) => f.after));
  const unshown = snap.events.find((e) => e.index > after && !mine.some((f) => e.index > f.after && f.shows?.(e)));
  let soon: LiveEvent | undefined;
  for (let i = snap.events.length - 1; i >= 0 && !soon; i--) {
    const e = snap.events[i];
    if (e.index > after && mine.some((f) => e.index > f.after && f.soon?.(e))) soon = e;
  }
  const due = Math.min(...mine.map((f) => f.due?.() ?? Infinity));
  return { down: false, unshown, soon, due, read: `${after} ${due}` };
}

/** An event no part shows that the page heard this soon after it was read: the read was behind already, as a page a
 * cache kept is, and the page reads itself again once, a moment later. */
const BEHIND_MS = 10_000;
const BEHIND_WAIT_MS = 2000;
/** A read wanted soon waits this long after its event, past the 30 seconds the caches between keep a read, and twice as
 * long again once if that read came back without it; after that, it waits its turn as any other, rarely. Each read is
 * the whole page, so two at most an event. */
const SOON_MS = 35_000;
const SOON_TRIES = 2;

/**
 * Keeps a page current. A swarm's page whose parts follow its events (follow) is read again only for what they can't
 * show: soon after the feed missed events, once soon after a read that was behind when it came, soon after an event
 * a part says the rest of the page would contradict it over, and otherwise at most every few minutes, once something
 * no part shows arrived or a lease the page shows ran out. A page that follows nothing, whose feed is down or one of
 * whose parts couldn't be read (lib/readAgain.ts), reads the index every `seconds` while it's visible, and as soon as
 * a tab hidden that long is seen again. Every read waits for the reader to be still (refresh), and none goes out while
 * they hold the site still (lib/still.ts).
 */
export function AutoRefresh({ seconds = 30 }: { seconds?: number }) {
  const router = useRouter();
  const path = usePathname();
  const [reading, read] = useTransition();
  useEffect(() => {
    land = read;
    return () => {
      if (land === read) land = undefined;
    };
  }, [read]);
  // A swarm's page, which reads itself again, hears of a navigation the browser starts: beforeunload is the reader
  // leaving. The feed's stream it holds open keeps it out of the back-forward cache already, which a listener for it
  // would in Firefox. An embed leaves with the page around it, which it mustn't keep out of that cache.
  useEffect(() => {
    if (window.top !== window) return;
    const nav = (window as { navigation?: EventTarget }).navigation;
    window.addEventListener("beforeunload", unload);
    nav?.addEventListener("navigate", stayGone);
    return () => {
      window.removeEventListener("beforeunload", unload);
      nav?.removeEventListener("navigate", stayGone);
    };
  }, []);
  useEffect(() => setLanding(reading), [reading]);
  useEffect(() => {
    readAgain.scheduling++;
    return () => {
      readAgain.scheduling--;
    };
  }, []);
  useEffect(() => {
    refreshedAt = Date.now();
    wanted = 0;
    let behind = false;
    let firedOn: string | undefined;
    let misses = 0;
    let soonOn: LiveEvent | undefined;
    let soonTries = 0;
    const tick = () => {
      if (pending || document.visibilityState !== "visible" || heldStill()) return;
      const now = Date.now();
      const f = followed();
      if (f?.soon !== soonOn) {
        soonOn = f?.soon;
        soonTries = 0;
      }
      if (!f || f.down || readAgain.unread) {
        if (now - refreshedAt >= seconds * 1000) refresh(router);
      } else if (wanted > refreshedAt) refresh(router);
      else if (f.unshown && !behind && f.unshown.received - refreshedAt < BEHIND_MS) {
        if (now - f.unshown.received < BEHIND_WAIT_MS) return;
        behind = true;
        refresh(router);
      } else if (f.soon && soonTries < SOON_TRIES) {
        if (now - Math.max(f.soon.received, refreshedAt) < SOON_MS * 2 ** soonTries) return;
        soonTries++;
        refresh(router);
      } else {
        const same = firedOn === f.read;
        if (now - refreshedAt < Math.min(RARE_MAX_MS, RARE_MS * 2 ** (same ? misses + 1 : 0))) return;
        if ((f.unshown && now - f.unshown.received >= SETTLE_MS) || (f.due ?? Infinity) <= now) {
          misses = same ? misses + 1 : 0;
          firedOn = f.read;
          refresh(router);
        }
      }
    };
    const id = setInterval(tick, 2500);
    document.addEventListener("visibilitychange", tick);
    return () => {
      clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [router, seconds, path]);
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
  if (timer || tries >= 3 || !stale() || heldStill()) return;
  tries++;
  timer = setTimeout(() => {
    timer = undefined;
    marked();
    if (!stale()) return;
    again();
    retry(again);
  }, 1500 * tries);
  marked();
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
