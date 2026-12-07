/**
 * How far one animation frame moves things on: the time since the last frame, at most `most`, and never less than
 * nothing. A page's clock can jump either way between frames (a laptop waking, a throttled tab, a test's clock put in
 * the page's place), and an easing handed a step back throws what it moves off towards infinity.
 */
export function frameStep(now: number, last: number, most: number): number {
  const gap = now - last;
  return gap > 0 ? Math.min(most, gap) : 0;
}
