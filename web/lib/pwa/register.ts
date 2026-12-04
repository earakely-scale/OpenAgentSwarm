/**
 * The page's side of the service worker, loaded once the page is idle. It registers /sw.js, asks how often a page left
 * open should look for a new one, tells the page when the worker in charge is from a build that is neither the page's
 * nor the one it started under (a deploy happened while it was open). With the kill switch on, it removes the worker
 * and its caches instead.
 */

import { CACHE_PREFIX } from "./names";

/** A page left open, as Watch on a screen is, looks for a newer build this often. */
const CHECK_MS = 60 * 60_000;
/** A page brought back to after this long looks at once. */
const STALE_MS = 30 * 60_000;

/** This page's build, as next.config.ts names it. */
const BUILD = process.env.OAS_BUILD ?? "dev";

export function start({ off, onStale }: { off: boolean; onStale: () => void }): () => void {
  const sw = navigator.serviceWorker;
  if (off) {
    void sw.getRegistrations().then((rs) => Promise.all(rs.map((r) => r.unregister())));
    void caches.keys().then((names) => Promise.all(names.filter((n) => n.startsWith(CACHE_PREFIX)).map((n) => caches.delete(n))));
    return () => {};
  }

  let first: string | undefined;
  const onMessage = (e: MessageEvent) => {
    // Only the worker in charge counts: the one it replaced may still answer once it has.
    if (e.source !== sw.controller) return;
    const got = (e.data as { type?: string; build?: unknown } | null)?.type === "build" ? (e.data as { build: unknown }).build : undefined;
    if (typeof got !== "string") return;
    first ??= got;
    if (got !== BUILD && got !== first) onStale();
  };
  const ask = () => sw.controller?.postMessage({ type: "build" });
  const onShow = (e: PageTransitionEvent) => e.persisted && ask();
  sw.addEventListener("message", onMessage);
  sw.addEventListener("controllerchange", ask);
  window.addEventListener("pageshow", onShow);
  ask();

  let checked = Date.now();
  let reg: ServiceWorkerRegistration | undefined;
  const check = () => {
    if (document.visibilityState !== "visible" || !reg) return;
    checked = Date.now();
    reg.update().catch(() => {});
  };
  const onVisible = () => Date.now() - checked > STALE_MS && check();
  const timer = window.setInterval(check, CHECK_MS);
  document.addEventListener("visibilitychange", onVisible);
  sw.register("/sw.js", { scope: "/", updateViaCache: "none" }).then(
    (r) => (reg = r),
    () => {},
  );

  return () => {
    sw.removeEventListener("message", onMessage);
    sw.removeEventListener("controllerchange", ask);
    window.removeEventListener("pageshow", onShow);
    document.removeEventListener("visibilitychange", onVisible);
    window.clearInterval(timer);
  };
}
