/**
 * The service worker, as the text /sw.js serves. Its policy is strict, so the site online is never staler than without
 * it: pages always come from the network (the worker keeps one page, /offline, to answer a navigation the network
 * can't), the API, the Index API and the router's own requests pass through untouched, and only static files, which are
 * named by their content, are answered from its caches. Each build's worker is a new one, whose caches replace the last.
 */

import { CACHE_PREFIX, OFFLINE_PATH } from "./names";

export function workerSource(build: string): string {
  return `// OpenAgentSwarms service worker, build ${build}. Its policy is in the site's lib/pwa/worker.ts.
const BUILD = ${JSON.stringify(build)};
const PREFIX = ${JSON.stringify(CACHE_PREFIX)};
const SHELL = PREFIX + "shell-" + BUILD;
const STATIC = PREFIX + "static-" + BUILD;
const OFFLINE = ${JSON.stringify(OFFLINE_PATH)};
const STATIC_MAX = 300;
const ASSET = /\\/_next\\/static\\/[^"'\\\\\\s<>()]+/g;
const FONT = /url\\(["']?([^"')]+\\.woff2)["']?\\)/g;
const CHUNK = /"(static\\/(?:[\\w-]+\\/)*chunks\\/[\\w.-]+\\.js)"/g;
const ICON = /^\\/(icon\\.svg|apple-icon(-[\\w-]+)?(\\.png)?|icons\\/[\\w.-]+\\.png)$/;
const PASS = /^\\/(api|v1|_next\\/data|_next\\/image|_vercel|sw\\.js|app\\.webmanifest)(\\/|$)/;

self.addEventListener("install", (event) => {
  event.waitUntil(precache().then(() => self.skipWaiting()));
});

/**
 * The offline page and every static file it names, the fonts its stylesheets name, which it never preloads but a
 * swarm's name in another script needs, and the chunks its scripts load on demand (the worker's own start, which a page
 * may first load before the worker controls it, and search), each with its script's query. A file an earlier build kept
 * is copied rather than fetched again.
 */
async function precache() {
  const page = await fetch(OFFLINE, { cache: "reload" });
  if (!page.ok || page.redirected) throw new Error("the offline page answered " + page.status);
  const html = await page.clone().text();
  const urls = new Set([...html.matchAll(ASSET)].map((m) => m[0].replaceAll("&amp;", "&")));
  for (const m of html.matchAll(/href="(\\/icon\\.svg[^"]*)"/g)) urls.add(m[1].replaceAll("&amp;", "&"));
  const got = new Map();
  const get = async (url) => {
    const res = (await caches.match(url, { ignoreVary: true })) ?? (await fetch(url));
    if (!res.ok) throw new Error(url + " answered " + res.status);
    return res;
  };
  for (const url of [...urls].filter((u) => /\\.css(\\?|$)/.test(u))) {
    const res = await get(url);
    for (const m of (await res.clone().text()).matchAll(FONT)) {
      const font = new URL(m[1], self.location.origin + url);
      if (font.origin === self.location.origin) urls.add(font.pathname + font.search);
    }
    got.set(url, res);
  }
  const later = new Set();
  await Promise.all(
    [...urls]
      .filter((u) => /\\.js(\\?|$)/.test(u))
      .map(async (url) => {
        const res = await get(url);
        const query = new URL(url, self.location.origin).search;
        for (const m of (await res.clone().text()).matchAll(CHUNK)) later.add("/_next/" + m[1] + query);
        got.set(url, res);
      }),
  );
  // A name in a script that answers no file costs the offline page nothing it shows.
  await Promise.all([...later].filter((u) => !urls.has(u)).map((u) => get(u).then((res) => (got.set(u, res), urls.add(u)), () => {})));
  const shell = await caches.open(SHELL);
  await Promise.all([...urls].map(async (url) => shell.put(url, got.get(url) ?? (await get(url)))));
  await shell.put(OFFLINE, page);
  await caches.open(STATIC);
}

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      await self.registration.navigationPreload?.enable();
      const names = await caches.keys();
      await Promise.all(names.filter((n) => n.startsWith(PREFIX) && n !== SHELL && n !== STATIC).map((n) => caches.delete(n)));
      await self.clients.claim();
    })(),
  );
});

self.addEventListener("message", (event) => {
  if (event.data && event.data.type === "build") event.source?.postMessage({ type: "build", build: BUILD });
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin || PASS.test(url.pathname)) return;
  if (req.mode === "navigate") return event.respondWith(navigate(event));
  // The router's requests go to the network; offline, a failed one makes the router load the page in full, which the
  // offline page answers.
  if (req.headers.has("rsc") || url.searchParams.has("_rsc")) return;
  if ((url.pathname.startsWith("/_next/static/") || ICON.test(url.pathname)) && !req.headers.has("range")) event.respondWith(fromCache(event));
});

async function navigate(event) {
  try {
    return (await event.preloadResponse) ?? (await fetch(event.request));
  } catch (err) {
    const page = await caches.match(OFFLINE, { cacheName: SHELL });
    if (page) return page;
    throw err;
  }
}

async function fromCache(event) {
  const req = event.request;
  const hit = (await caches.match(req, { cacheName: SHELL, ignoreVary: true })) ?? (await caches.match(req, { cacheName: STATIC, ignoreVary: true }));
  if (hit) return hit;
  const res = await fetch(req);
  if (res.ok && res.type === "basic") event.waitUntil(keep(req, res.clone()));
  return res;
}

/**
 * Keeps a static file, and only the newest STATIC_MAX: a page from an older build asks for files this one never will.
 * Once a newer worker has deleted this one's caches, it keeps nothing, so a page still on this worker can't bring them
 * back: caches.open would make the cache again, as a read through it would, which is why reads go through caches.match.
 */
async function keep(req, res) {
  if (!(await caches.has(STATIC))) return;
  const cache = await caches.open(STATIC);
  await cache.put(req, res);
  const keys = await cache.keys();
  await Promise.all(keys.slice(0, Math.max(0, keys.length - STATIC_MAX)).map((k) => cache.delete(k)));
}
`;
}

/** The worker the kill switch serves in place of the real one: it clears every cache the site made and unregisters itself. */
export function killSource(): string {
  return `// OpenAgentSwarms service worker, switched off: it clears the site's caches and unregisters itself.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys();
      await Promise.all(names.filter((n) => n.startsWith(${JSON.stringify(CACHE_PREFIX)})).map((n) => caches.delete(n)));
      await self.registration.unregister();
    })(),
  );
});
`;
}
