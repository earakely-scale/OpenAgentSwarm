/**
 * A dynamic segment of the address, as a page or route reads it. Next hands one on percent-encoded or already decoded
 * once, by the kind of route, so one decode is tried; a segment that isn't valid percent-encoding (a literal `%` in a
 * file's name, or an address encoded twice) is read as it is, which names nothing that isn't there, rather than
 * failing the render with a 500.
 */
export function segment(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}
