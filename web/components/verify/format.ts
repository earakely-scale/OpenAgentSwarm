import { utcStamp } from "@/lib/utc";

export const fmt = (n: number) => n.toLocaleString("en-US");
export const when = (ms: number) => utcStamp(ms);
export const mb = (b: number) => (b >= 1e6 ? `${(b / 1e6).toFixed(1)} MB` : `${b ? Math.max(1, Math.round(b / 1e3)) : 0} kB`);
export const secs = (ms: number) => (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`);
