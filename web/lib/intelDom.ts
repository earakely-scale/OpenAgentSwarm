/**
 * The file view's code, made navigable in the browser. React renders the code once, on the server; the links go into
 * a copy of it shown in its place, so React's own nodes are never moved and a refresh that patches them can't break.
 */

export type TakenOver = { pre: HTMLPreElement; lines: HTMLElement[]; restore: () => void };

/** Shows a copy of the code under host in place of its own, which stays where React rendered it, hidden. */
export function takeOver(host: HTMLElement): TakenOver | undefined {
  const orig = host.querySelector<HTMLPreElement>("pre:not([data-intel])");
  if (!orig) return undefined;
  const pre = orig.cloneNode(true) as HTMLPreElement;
  pre.setAttribute("data-intel", "");
  // The copy holds the line ids while it shows, so a link to #L12 finds its line in it; the original gets them back.
  const ids = [...orig.querySelectorAll<HTMLElement>("[id]")].map((el) => [el, el.id] as const);
  for (const [el] of ids) el.removeAttribute("id");
  orig.before(pre);
  orig.hidden = true;
  const lines = [...pre.querySelectorAll<HTMLElement>(".line")];
  return {
    pre,
    lines,
    restore: () => {
      pre.remove();
      for (const [el, id] of ids) el.id = id;
      orig.hidden = false;
    },
  };
}

/**
 * Wraps the part of a line from column col, len long (in UTF-16 code units, as the index counts them), in an element
 * make gives, when one text node holds all of it and it reads as expected; else leaves the line be.
 */
export function wrapRange(line: HTMLElement, col: number, len: number, expect: string, make: () => HTMLElement): HTMLElement | undefined {
  const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
  let at = 0;
  for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
    const end = at + n.data.length;
    if (col >= at && col + len <= end) {
      const from = col - at;
      if (n.data.slice(from, from + len) !== expect) return undefined;
      const mid = from > 0 ? n.splitText(from) : n;
      if (len < mid.data.length) mid.splitText(len);
      const el = make();
      mid.parentNode!.replaceChild(el, mid);
      el.appendChild(mid);
      return el;
    }
    if (col < end) return undefined;
    at = end;
  }
  return undefined;
}

/** Runs work over items a slice per frame's idle time, so a long file stays responsive while it is linked. */
export function inSlices<T>(items: T[], each: (x: T) => void, done?: () => void): () => void {
  let i = 0;
  let stopped = false;
  const step = () => {
    if (stopped) return;
    const until = performance.now() + 12;
    while (i < items.length && performance.now() < until) each(items[i++]);
    if (i < items.length) setTimeout(step, 0);
    else done?.();
  };
  step();
  return () => {
    stopped = true;
  };
}

/** The line, from 1, at a height of the viewport, read from where the code's lines are: each is one line high. */
export function lineAt(lines: HTMLElement[], y: number): number {
  if (!lines.length) return 0;
  const first = lines[0].getBoundingClientRect();
  const last = lines[lines.length - 1].getBoundingClientRect();
  const h = lines.length > 1 ? (last.top - first.top) / (lines.length - 1) : first.height;
  if (!h) return 1;
  return Math.max(1, Math.min(lines.length, Math.floor((y - first.top) / h) + 1));
}
