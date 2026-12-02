const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const two = (n: number) => String(n).padStart(2, "0");

/** A moment as "Nov 30, 01:55 UTC", or with its seconds "Nov 30, 01:55:07 UTC". Written out by hand, since Intl's
 * date-and-time patterns differ between engines (Safari writes "Nov 30 at 01:55"), and a page rendered on the server
 * must read the same in the browser that hydrates it. */
export function utcStamp(at: string | number, seconds = false): string {
  const d = new Date(at);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${two(d.getUTCHours())}:${two(d.getUTCMinutes())}${seconds ? `:${two(d.getUTCSeconds())}` : ""} UTC`;
}
