import { LATE_MS } from "@/lib/nav";

/**
 * The styles of a move between a swarm's pages, which matter only once the page answers a reader, so they are put in
 * the page's head as it hydrates (NavProgress) rather than linked before its first paint.
 *
 * A move by a link (lib/nav.ts, while the root carries data-moving): the page fades out quickly and the next fades in,
 * while the header and tabs, captured apart from it, take their new form at once rather than fading through the old one
 * (the overview's full header gives way to the compact one); their names exist only during such a move, so they never
 * make a stacking context for the tabs' menu to sit in. Any other view transition, which React starts whenever a
 * swarm's page is placed anew (Back, a refresh), runs still. A move that takes a moment shows a bar across the top, but
 * only once it has taken LATE_MS, so an instant move shows none. A reader who asks for less motion sees neither move
 * nor sweep.
 */
export const NAV_STYLE = `
:root[data-moving] .swarm-head { view-transition-name: swarm-head }
:root[data-moving] .swarm-tabs-bar { view-transition-name: swarm-tabs }
:root:not([data-moving])::view-transition-group(*),
:root:not([data-moving])::view-transition-old(*),
:root:not([data-moving])::view-transition-new(*) { animation: none }
::view-transition-group(swarm-head), ::view-transition-group(swarm-tabs),
::view-transition-new(swarm-head), ::view-transition-new(swarm-tabs) { animation: none }
::view-transition-old(swarm-head), ::view-transition-old(swarm-tabs) { animation: none; opacity: 0 }
::view-transition-group(.swarm-page) { animation-duration: 200ms; animation-timing-function: cubic-bezier(0.2, 0, 0, 1) }
::view-transition-old(.swarm-page) { animation: 90ms cubic-bezier(0.4, 0, 1, 1) both swarm-page-out }
::view-transition-new(.swarm-page) { animation: 170ms cubic-bezier(0, 0, 0.2, 1) 30ms both swarm-page-in }
@keyframes swarm-page-out { to { opacity: 0 } }
@keyframes swarm-page-in { from { opacity: 0 } }
.nav-progress { position: fixed; inset: 0 0 auto; height: 2px; z-index: 30; overflow: hidden; pointer-events: none; opacity: 0; transition: opacity 120ms }
.nav-progress::before {
  content: ""; position: absolute; inset: 0; width: 40%; transform: translateX(-100%);
  background: linear-gradient(90deg, transparent, var(--amber) 35%, var(--amber) 65%, transparent);
}
.nav-progress[data-on] { opacity: 1; transition: opacity 160ms ${LATE_MS}ms }
.nav-progress[data-on]::before { animation: nav-progress 1.1s cubic-bezier(0.4, 0, 0.2, 1) ${LATE_MS}ms infinite }
@keyframes nav-progress { to { transform: translateX(250%) } }
@media (prefers-reduced-motion: reduce) {
  .nav-progress[data-on]::before { animation: none; width: auto; transform: none; background: var(--amber) }
  ::view-transition-group(*), ::view-transition-old(*), ::view-transition-new(*) { animation: none !important }
}
`;
