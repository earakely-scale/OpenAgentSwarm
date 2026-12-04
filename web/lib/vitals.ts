import { onCLS, onFCP, onINP, onLCP, onTTFB, type MetricWithAttribution } from "web-vitals/attribution";
import { VITALS_MAX, type VitalReport } from "./vitalsShape";

const ms = (v: number | undefined) => (typeof v === "number" && Number.isFinite(v) ? Math.round(v) : undefined);
const clip = (s: string | undefined, n = 120) => (s ? s.slice(0, n) : undefined);
const pathOf = (url: string | undefined) => {
  try {
    return new URL(url ?? location.href).pathname;
  } catch {
    return location.pathname;
  }
};
/** A script's address as its path, and any address in what invoked it, so a report carries no query strings. */
const scriptOf = (url: string, fn: string) => {
  const path = (u: string) => {
    try {
      return new URL(u).pathname;
    } catch {
      return "";
    }
  };
  return clip(`${path(url)} ${fn.replace(/https?:\/\/[^\s)]+/g, path)}`.trim());
};

/** What explains a metric, by its parts: what was largest or shifted most, what was interacted with, and where the time went. */
function why(m: MetricWithAttribution): VitalReport["why"] {
  switch (m.name) {
    case "LCP":
      return { target: clip(m.attribution.target), ttfb: ms(m.attribution.timeToFirstByte), loadDelay: ms(m.attribution.resourceLoadDelay), loadTime: ms(m.attribution.resourceLoadDuration), renderDelay: ms(m.attribution.elementRenderDelay) };
    case "INP": {
      const long = m.attribution.longestScript;
      return {
        target: clip(m.attribution.interactionTarget),
        type: m.attribution.interactionType,
        inputDelay: ms(m.attribution.inputDelay),
        processing: ms(m.attribution.processingDuration),
        presentation: ms(m.attribution.presentationDelay),
        state: m.attribution.loadState,
        script: long && scriptOf(long.entry.sourceURL, long.entry.sourceFunctionName || long.entry.invoker),
        scriptTime: ms(long?.intersectingDuration),
      };
    }
    case "CLS":
      return { target: clip(m.attribution.largestShiftTarget), at: ms(m.attribution.largestShiftTime), state: m.attribution.loadState };
    case "FCP":
      return { ttfb: ms(m.attribution.timeToFirstByte), state: m.attribution.loadState };
    case "TTFB":
      return { waiting: ms(m.attribution.waitingDuration), cache: ms(m.attribution.cacheDuration), connect: ms(m.attribution.dnsDuration + m.attribution.connectionDuration) };
  }
}

/**
 * Watches this page load's Core Web Vitals, and those of each page a link leads to without reloading where the browser
 * tells them apart, and sends what it has to /api/vitals each time the page is hidden: by path, never its query.
 */
export function reportVitals() {
  const queue: VitalReport[] = [];
  const add = (m: MetricWithAttribution) => {
    if (m.name === "TTFB" && m.navigationType === "soft-navigation") return;
    queue.push({ path: pathOf(m.navigationURL), name: m.name, value: m.name === "CLS" ? Math.round(m.value * 1000) / 1000 : Math.round(m.value), nav: m.navigationType, why: why(m) });
  };
  const flush = () => {
    if (!queue.length) return;
    const conn = (navigator as Navigator & { connection?: { effectiveType?: string } }).connection;
    const body = JSON.stringify({ width: innerWidth, net: conn?.effectiveType, m: queue.splice(0, VITALS_MAX) });
    try {
      if (!navigator.sendBeacon?.("/api/vitals", new Blob([body], { type: "application/json" })))
        void fetch("/api/vitals", { method: "POST", body, keepalive: true, headers: { "Content-Type": "application/json" } }).catch(() => {});
    } catch {}
  };
  const opts = { reportSoftNavs: true };
  onTTFB(add, opts);
  onFCP(add, opts);
  onLCP(add, opts);
  onCLS(add, opts);
  onINP(add, opts);
  addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") flush();
  });
  addEventListener("pagehide", flush);
}
