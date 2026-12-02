import "server-only";
import { request as httpRequest, type IncomingMessage } from "node:http";
import { request as httpsRequest } from "node:https";
import { brotliDecompressSync, gunzipSync, inflateSync } from "node:zlib";
import type { Read } from "./types";

const INDEX = (process.env.OAS_INDEX_URL || "http://localhost:8094").replace(/\/$/, "");

/** How long a page waits for the index to start answering, as its other reads do, and for all of a large answer. */
const FIRST_BYTE_MS = 3500;
const WHOLE_MS = 15_000;
/** Bytes of answers kept, the least recently read dropped first: a swarm ten times erdos's size is 8 MB. */
const BUDGET = 64 << 20;

type Kept = { at: number; read: Read<unknown>; bytes: number };

const kept = new Map<string, Kept>();
const flying = new Map<string, Promise<Read<unknown>>>();
let held = 0;

/**
 * A read of the index this process keeps, for the answers that outgrow Next's data cache: it keeps nothing over 2 MB
 * (as base64), so a big swarm's detail, timeline or map would be read and parsed again by every page that renders.
 * Kept here instead, a read is shared by everyone who asks while it's in flight, is fresh for `revalidate` seconds,
 * and is served stale for a while after while a fresh one is read behind it, as Next's cache serves its own. A failed
 * read is never kept, so a page sees an outage as it would without this.
 */
export function keptRead<T>(path: string, revalidate: number): Promise<Read<T>> {
  const url = INDEX + path;
  // A read kept an hour, as the open data's, is its own copy: its page and its files show the same moment.
  const key = `${revalidate} ${url}`;
  const k = kept.get(key);
  const age = k ? Date.now() - k.at : Infinity;
  if (k) {
    kept.delete(key);
    kept.set(key, k);
  }
  if (k && age < revalidate * 1000) return Promise.resolve(k.read as Read<T>);
  if (k && age < Math.max(5 * revalidate, 120) * 1000) {
    load(key, url).catch(() => {});
    return Promise.resolve(k.read as Read<T>);
  }
  return load(key, url) as Promise<Read<T>>;
}

function load(key: string, url: string): Promise<Read<unknown>> {
  const now = flying.get(key);
  if (now) return now;
  const p = fetchJson(url)
    .then(({ read, bytes }) => {
      if (read.ok) keep(key, { at: Date.now(), read, bytes });
      return read;
    })
    .finally(() => flying.delete(key));
  flying.set(key, p);
  return p;
}

function keep(key: string, k: Kept) {
  const old = kept.get(key);
  if (old) held -= old.bytes;
  kept.delete(key);
  if (k.bytes > BUDGET / 2) return;
  kept.set(key, k);
  held += k.bytes;
  for (const [u, x] of kept) {
    if (held <= BUDGET) break;
    kept.delete(u);
    held -= x.bytes;
  }
}

const statusError = (status: number) =>
  status === 404 ? "not found" : status === 400 ? "bad request" : status === 503 ? "not ready" : `the index answered ${status}`;

/** One GET of the index outside Next's fetch, which would try to cache it: its JSON and its Date header. */
function fetchJson(url: string): Promise<{ read: Read<unknown>; bytes: number }> {
  const unreachable = { read: { ok: false as const, error: "the index isn't reachable" }, bytes: 0 };
  return new Promise((resolve) => {
    const u = new URL(url);
    const req = (u.protocol === "https:" ? httpsRequest : httpRequest)(u, { headers: { Accept: "application/json", "Accept-Encoding": "gzip, br, deflate" } });
    const first = setTimeout(() => req.destroy(), FIRST_BYTE_MS);
    const whole = setTimeout(() => req.destroy(), WHOLE_MS);
    const done = (v: { read: Read<unknown>; bytes: number }) => {
      clearTimeout(first);
      clearTimeout(whole);
      resolve(v);
    };
    req.on("error", () => done(unreachable));
    req.on("response", (res: IncomingMessage) => {
      clearTimeout(first);
      const status = res.statusCode ?? 0;
      if (status < 200 || status > 299) {
        res.resume();
        done({ read: { ok: false, error: statusError(status) }, bytes: 0 });
        return;
      }
      const parts: Buffer[] = [];
      res.on("data", (b: Buffer) => parts.push(b));
      res.on("error", () => done(unreachable));
      res.on("end", () => {
        try {
          const raw = Buffer.concat(parts);
          const enc = String(res.headers["content-encoding"] ?? "");
          const body = enc === "gzip" ? gunzipSync(raw) : enc === "br" ? brotliDecompressSync(raw) : enc === "deflate" ? inflateSync(raw) : raw;
          const at = typeof res.headers.date === "string" ? res.headers.date : undefined;
          done({ read: { ok: true, data: JSON.parse(body.toString("utf8")), at }, bytes: body.length });
        } catch {
          done(unreachable);
        }
      });
    });
    req.end();
  });
}
