/**
 * A jump the keyboard asked for, to a line of a file and a name's column on it: once that file's names are linked, the
 * name there takes focus, so the keyboard carries on from where it went rather than from the page's top.
 */
type Jump = { key: string; line?: number; col?: number; at: number };

let wanted: Jump | undefined;

/** How long a noted jump waits for its file: a page that never came, or a later visit, isn't it. */
const WAITS_MS = 20_000;

const keyOf = (host: string, handle: string, repo: string, path: string) => `${host}\n${handle}\n${repo}\n${path}`;

export function noteKeyJump(host: string, handle: string, repo: string, path: string, line?: number, col?: number) {
  wanted = { key: keyOf(host, handle, repo, path), line, col, at: Date.now() };
}

/** The jump noted for this file, taken once. */
export function takeKeyJump(host: string, handle: string, repo: string, path: string): Omit<Jump, "key" | "at"> | undefined {
  if (wanted && Date.now() - wanted.at > WAITS_MS) wanted = undefined;
  if (!wanted || wanted.key !== keyOf(host, handle, repo, path)) return undefined;
  const { line, col } = wanted;
  wanted = undefined;
  return { line, col };
}

/** Whether a click came from the keyboard: no pointer made it (Firefox counts Enter on a link as one click). */
export const byKeyboard = (e: MouseEvent) => e.detail === 0 || (e as PointerEvent).pointerType === "";
