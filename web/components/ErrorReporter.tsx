"use client";

import { useEffect } from "react";

const MAX_PER_PAGE = 5;
const clip = (s: unknown, n: number) => String(s ?? "").slice(0, n);
/** Addresses in a stack trace become their paths, so a report carries no query strings. */
const paths = (s: string) => s.replace(/https?:\/\/[^\s)]+/g, (u) => {
  try {
    return new URL(u).pathname;
  } catch {
    return "";
  }
});

/** One page load in this many measures its Core Web Vitals for the site's log. */
const VITALS_ONE_IN = 4;

/**
 * Sends the page's uncaught errors and rejected promises, which only the visitor's browser sees, to the site's own log:
 * a few per page load, each once, never what an extension threw. A sample of page loads also reports how fast they
 * were for the visitor (lib/vitals.ts, a chunk of its own the rest never load); an automated browser never does.
 */
export function ErrorReporter() {
  useEffect(() => {
    if (!navigator.webdriver && Math.random() * VITALS_ONE_IN < 1) void import("@/lib/vitals").then((v) => v.reportVitals(), () => {});
  }, []);
  useEffect(() => {
    const seen = new Set<string>();
    const send = (kind: "error" | "rejection", message: string, stack: string, source = "", line = 0, col = 0) => {
      if (seen.size >= MAX_PER_PAGE || /extension:\/\//.test(stack + source)) return;
      const key = `${kind}:${message}`;
      if (seen.has(key)) return;
      seen.add(key);
      const body = JSON.stringify({ kind, message: clip(message, 500), stack: clip(paths(stack), 2000), source: clip(paths(source), 200), line, col, path: clip(location.pathname, 300) });
      try {
        if (!navigator.sendBeacon?.("/api/client-error", new Blob([body], { type: "application/json" })))
          void fetch("/api/client-error", { method: "POST", body, keepalive: true, headers: { "Content-Type": "application/json" } }).catch(() => {});
      } catch {}
    };
    const onError = (e: ErrorEvent) => {
      if (e.filename && !e.filename.startsWith(location.origin)) return;
      send("error", e.message, e.error instanceof Error ? (e.error.stack ?? "") : "", e.filename, e.lineno, e.colno);
    };
    const onRejection = (e: PromiseRejectionEvent) => {
      const r = e.reason;
      send("rejection", r instanceof Error ? r.message : clip(r, 500), r instanceof Error ? (r.stack ?? "") : "");
    };
    addEventListener("error", onError);
    addEventListener("unhandledrejection", onRejection);
    return () => {
      removeEventListener("error", onError);
      removeEventListener("unhandledrejection", onRejection);
    };
  }, []);
  return null;
}
