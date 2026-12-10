/**
 * A marked word's styles, which Term writes into the page as one hoisted <style> (React dedupes it by its href): a
 * stylesheet of their own would be one more request before a page that marks words can paint, and a phone on a slow
 * network pays a round trip for it.
 */
export const TERM_CSS = `
.gloss-term { display: inline; }
.gloss-word {
  display: inline; padding: 0; margin: 0; border: 0; background: none;
  color: inherit; font: inherit; letter-spacing: inherit; text-align: inherit;
  -webkit-text-decoration: underline dotted; text-decoration: underline dotted;
  -webkit-text-decoration-color: color-mix(in srgb, var(--text-3) 85%, transparent);
  text-decoration-color: color-mix(in srgb, var(--text-3) 85%, transparent);
  text-decoration-thickness: 1.5px; text-underline-offset: 0.22em; cursor: help;
}
.gloss-word:hover, .gloss-word[aria-expanded="true"] { -webkit-text-decoration-color: var(--amber); text-decoration-color: var(--amber); }
.gloss-word:focus-visible { outline: 2px solid var(--amber); outline-offset: 2px; border-radius: 3px; }
.gloss-tip {
  position: fixed; z-index: 40; display: block; width: max-content; max-width: min(320px, calc(100vw - 24px));
  padding: 11px 13px 12px; background: var(--ink-1); border: 1px solid var(--line-2); border-radius: 10px;
  box-shadow: 0 10px 30px color-mix(in srgb, var(--shadow) 45%, transparent);
  color: var(--text-2); font-family: var(--font-body); font-size: 14px; font-weight: 400; font-style: normal;
  line-height: 1.5; letter-spacing: 0; text-align: left; text-transform: none; white-space: normal;
}
.gloss-tip b { color: var(--text); font-weight: 600; }
.gloss-more {
  display: block; width: fit-content; margin-top: 6px; color: var(--text); font-size: 13.5px;
  text-decoration: underline; text-underline-offset: 3px;
}
.gloss-more::after { content: "\\00a0→"; }
@media (pointer: coarse) {
  .gloss-more { display: flex; align-items: center; min-height: 44px; margin: 0; }
}
@media (prefers-reduced-motion: no-preference) {
  .gloss-tip { animation: gloss-rise 140ms ease-out; }
}
@keyframes gloss-rise { from { opacity: 0; translate: 0 3px; } }
`;
