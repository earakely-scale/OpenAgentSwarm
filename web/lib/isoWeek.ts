import { DAY_MS, keyOf, startOf } from "./days";

const WEEK_MS = 7 * DAY_MS;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** An ISO 8601 week, as an address names it (2026-W50): Monday to Sunday in UTC, its year's first week the one that
 * holds the year's first Thursday, so a week's year may be the one before or after some of its days'. */
export type IsoWeek = { key: string; year: number; n: number; start: number; end: number; days: string[] };

/** The Monday a moment's week begins on, at midnight UTC. */
function mondayOf(t: number) {
  const day = startOf(keyOf(t));
  return day - ((new Date(day).getUTCDay() + 6) % 7) * DAY_MS;
}

function made(year: number, n: number, start: number): IsoWeek {
  return {
    key: `${year}-W${String(n).padStart(2, "0")}`,
    year,
    n,
    start,
    end: start + WEEK_MS,
    days: Array.from({ length: 7 }, (_, i) => keyOf(start + i * DAY_MS)),
  };
}

/** The week a moment is in. */
export function weekOf(t: number): IsoWeek {
  const start = mondayOf(t);
  const year = new Date(start + 3 * DAY_MS).getUTCFullYear();
  const first = mondayOf(Date.UTC(year, 0, 4));
  return made(year, Math.round((start - first) / WEEK_MS) + 1, start);
}

/** The week an address names, when it is a real one: a year's 53rd only where the year has one. */
export function parseWeek(s: string): IsoWeek | undefined {
  const m = /^(\d{4})-W(\d\d)$/.exec(s);
  if (!m) return undefined;
  const year = Number(m[1]);
  const n = Number(m[2]);
  if (year < 1970 || n < 1) return undefined;
  const w = weekOf(mondayOf(Date.UTC(year, 0, 4)) + (n - 1) * WEEK_MS);
  return w.key === s ? w : undefined;
}

/** The week before or after. */
export const weekBefore = (w: IsoWeek) => weekOf(w.start - WEEK_MS);
export const weekAfter = (w: IsoWeek) => weekOf(w.end);

/** Its seven days as a span: "7–13 Dec 2026", "30 Nov – 6 Dec 2026", "28 Dec 2026 – 3 Jan 2027". */
export function weekSpan(w: IsoWeek): string {
  const a = new Date(w.start);
  const b = new Date(w.end - DAY_MS);
  const [ad, am, ay] = [a.getUTCDate(), MONTHS[a.getUTCMonth()], a.getUTCFullYear()];
  const [bd, bm, by] = [b.getUTCDate(), MONTHS[b.getUTCMonth()], b.getUTCFullYear()];
  if (ay !== by) return `${ad} ${am} ${ay} – ${bd} ${bm} ${by}`;
  return am === bm ? `${ad}–${bd} ${bm} ${by}` : `${ad} ${am} – ${bd} ${bm} ${by}`;
}

/** "Week 50 of 2026", or "Week 50" where the year goes without saying. */
export const weekName = (w: IsoWeek, year = true) => `Week ${w.n}${year ? ` of ${w.year}` : ""}`;
