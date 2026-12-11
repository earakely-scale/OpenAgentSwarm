/**
 * The states' styles (lib/states.ts, docs/ux-states.md), each part's written into the page by StateStyle as one hoisted
 * <style> that React dedupes by its href, only where the part is drawn, its text carried by whatever draws it. As
 * stylesheets of their own they blocked the first paint of every page that might draw a state, drawn or not: on a
 * phone on a slow network, one more stylesheet is one more round trip before the page paints. A state's tone colours
 * its mark and eyebrow, never its text, so every state reads in either scheme as the page around it does.
 */

/** A state's mark: it takes its colour from where it's drawn. Reading's dots breathe, unless the reader asks for less
 * motion. */
export const GLYPH_CSS = `
.state-mark { flex: none; display: block; }
@media (prefers-reduced-motion: no-preference) {
  .state-dot { animation: state-breathe 1.6s ease-in-out infinite; }
  .state-dot:nth-child(2) { animation-delay: 0.2s; }
  .state-dot:nth-child(3) { animation-delay: 0.4s; }
}
@keyframes state-breathe { 50% { opacity: 0.45; } }`;

/** A state of a page or a part, in the one shape every state takes. */
export const CARD_CSS = `
.state-card { --tone: var(--text-3); display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 0 18px; align-items: start; }
.state-card[data-state="slow"], .state-card[data-state="busy"], .state-card[data-state="old"] { --tone: var(--h-other); }
.state-card[data-state="partial"], .state-card[data-state="down"] { --tone: var(--warn); }
.state-part { padding: 22px 24px; }
.state-page { grid-template-columns: minmax(0, 1fr); justify-items: center; gap: 14px; padding: 44px 28px 40px; text-align: center; }
.state-badge {
  display: grid; place-items: center; width: 44px; height: 44px; border-radius: 12px; color: var(--tone);
  background: color-mix(in srgb, var(--tone) 10%, var(--ink-2)); border: 1px solid color-mix(in srgb, var(--tone) 32%, var(--line));
}
.state-page .state-badge { width: 56px; height: 56px; border-radius: 16px; }
.state-body { min-width: 0; }
.state-eyebrow {
  margin: 0; font-family: var(--font-mono); font-size: 12px; letter-spacing: 0.06em; text-transform: uppercase;
  color: color-mix(in srgb, var(--tone) 70%, var(--text-2));
}
.state-title { margin: 4px 0 0; font-size: 20px; line-height: 1.3; overflow-wrap: anywhere; }
.state-page .state-title { font-size: 23px; }
.state-lead { margin-top: 8px; color: var(--text-2); max-width: 42em; }
.state-page .state-lead { margin-inline: auto; }
.state-lead > p { margin: 0; }
.state-lead > p + p { margin-top: 8px; }
.state-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 12px; margin-top: 16px; }
.state-page .state-actions { justify-content: center; }
.state-actions > a:not(.btn) {
  display: inline-flex; align-items: center; min-height: 44px; font-size: 14.5px; color: var(--text-2);
  text-decoration: underline; text-underline-offset: 3px;
}
.state-actions > a:not(.btn):hover { color: var(--amber-2); }
.state-foot { margin: 12px 0 0; font-size: 13.5px; color: var(--text-3); }
@media (max-width: 640px) {
  .state-part { grid-template-columns: minmax(0, 1fr); gap: 12px; padding: 20px; }
}`;

/** Nothing in a part: a dashed frame, so it reads as a space left empty rather than as a card of content. */
export const NOTHING_CSS = `
.state-nothing {
  --tone: var(--text-3); display: flex; align-items: center; flex-wrap: wrap; gap: 6px 12px; padding: 14px 18px;
  border: 1px dashed var(--line-2); border-radius: var(--radius); color: var(--tone);
}
.state-nothing p { flex: 1 1 14em; margin: 0; color: var(--text-2); font-size: 14.5px; }
.state-nothing-action { font-size: 14px; }
.state-nothing-action a {
  display: inline-flex; align-items: center; min-height: 44px; color: var(--text-2); text-decoration: underline;
  text-underline-offset: 3px;
}
.state-nothing-action a:hover { color: var(--amber-2); }`;

/** A part that couldn't be read, among those that could: its words, and the try beside them or, where the part is
 * narrow, under them. Empty, what a try says takes no room but stays a live region, so that it's announced. */
export const FAILED_CSS = `
.state-failed {
  --tone: var(--warn); display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; padding: 14px 16px;
  border: 1px solid color-mix(in srgb, var(--tone) 40%, var(--line)); border-left-width: 3px; border-radius: 12px;
  background: color-mix(in srgb, var(--tone) 6%, var(--ink-1)); color: var(--tone);
}
.state-failed-text { flex: 1 1 16em; min-width: 0; margin: 0; color: var(--text); font-size: 14.5px; }
.state-failed[data-state="old"] { --tone: var(--h-other); border-left-width: 1px; }
.state-tried { flex-basis: 100%; margin: 0; font-size: 13px; color: var(--text-3); }
.state-tried:empty { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }`;

/** A part read in the browser, while it's read: its shape, faint, breathing unless the reader asks for less motion. */
export const READING_CSS = `
.state-reading {
  --tone: var(--text-3); display: grid; gap: 14px; padding: 18px 20px; border: 1px solid var(--line);
  border-radius: var(--radius); background: var(--ink-1);
}
.state-reading[data-state="slow"] { --tone: var(--h-other); }
.state-reading-lines { display: grid; gap: 10px; }
.state-bar { display: block; max-width: 100%; height: 11px; border-radius: 6px; background: var(--ink-3); }
.state-reading-said { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 13.5px; color: var(--text-2); }
.state-reading-said > svg { color: var(--tone); }
@media (prefers-reduced-motion: no-preference) {
  .state-bar { animation: state-breathe 1.6s ease-in-out infinite; }
}
@keyframes state-breathe { 50% { opacity: 0.45; } }`;

/** A move waiting on the server past SLOW_MS, over the page it leaves; hidden until it speaks, but never out of the
 * accessibility tree, as a live region has to be there before it changes. */
export const SLOW_MOVE_CSS = `
.state-slow-move {
  position: fixed; left: 50%; bottom: calc(18px + env(safe-area-inset-bottom)); z-index: 40; display: flex;
  align-items: center; gap: 10px; width: max-content; max-width: min(560px, calc(100vw - 32px)); padding: 11px 16px;
  border: 1px solid color-mix(in srgb, var(--h-other) 40%, var(--line-2)); border-radius: 12px; background: var(--ink-2);
  box-shadow: 0 10px 30px color-mix(in srgb, var(--shadow) 35%, transparent); color: var(--h-other); font-size: 14px;
  transform: translateX(-50%); pointer-events: none;
}
.state-slow-move span { color: var(--text); }
.state-slow-move:not([data-on]) { opacity: 0; }
.state-slow-move svg { flex: none; }
@media (prefers-reduced-motion: no-preference) {
  .state-slow-move[data-on] { animation: state-rise 180ms cubic-bezier(0, 0, 0.2, 1); }
}
@keyframes state-rise { from { opacity: 0; transform: translate(-50%, 8px); } }`;

/** What a page that couldn't be read adds to its state: when it tries again, and where to read what's down. */
export const DOWN_CSS = `
.state-retry-note { flex-basis: 100%; font-size: 13.5px; color: var(--text-3); }
.state-links { display: flex; flex-wrap: wrap; justify-content: center; gap: 4px 18px; font-size: 14px; }
.state-links a {
  display: inline-flex; align-items: center; min-height: 44px; color: var(--text-2); text-decoration: underline;
  text-underline-offset: 3px;
}
.state-links a:hover { color: var(--amber-2); }`;
