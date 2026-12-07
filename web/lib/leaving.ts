/** Where the reader set off from, and until when a refresh of it waits: a refresh Next starts while the router is
 * moving to another page can take that move's place, leaving the reader where they were. */
let leaving = { from: "", until: 0 };
const here = () => location.pathname + location.search;

/** Marks the reader as leaving this page, as a link, Back or a key does, so no refresh of it starts meanwhile. */
export function leave() {
  leaving = { from: here(), until: Date.now() + 10_000 };
}

/** Whether the reader is on the way from this page to another. */
export const isLeaving = () => Date.now() < leaving.until && here() === leaving.from;
