export const VITALS = ["CLS", "FCP", "INP", "LCP", "TTFB"] as const;
export type VitalName = (typeof VITALS)[number];

/** Good up to the first, poor past the second, as Chrome's field data rates a page. */
export const THRESHOLDS: Record<VitalName, readonly [number, number]> = {
  CLS: [0.1, 0.25],
  FCP: [1800, 3000],
  INP: [200, 500],
  LCP: [2500, 4000],
  TTFB: [800, 1800],
};

/** The most metrics one report holds: a page load's five, and those of the pages its links led to without a reload. */
export const VITALS_MAX = 12;

/** One metric as a page reports it: where, what, how much (milliseconds, or the layout shift score) and why. */
export type VitalReport = {
  path: string;
  name: VitalName;
  value: number;
  nav: string;
  why?: Record<string, string | number | undefined>;
};

export const rating = (name: VitalName, value: number) => (value <= THRESHOLDS[name][0] ? "good" : value <= THRESHOLDS[name][1] ? "needs-improvement" : "poor");
