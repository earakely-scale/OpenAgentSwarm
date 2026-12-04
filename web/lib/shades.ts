import { harness } from "./format";

/** How much of its harness's colour a file's second, third and fourth agent of that harness keep, the rest --shade:
 * lighter in the dark scheme, deeper in the light one. */
const SHADES = [100, 72, 52, 38];

/**
 * Each agent's colour, in the order given: its harness's for the first agent of a harness, a shade of it for each one
 * after. Who wrote this and a file's life both colour a file's agents by it, so an agent is one colour on its page.
 */
export function agentShades(agents: readonly { agent: string; harness?: string }[]): string[] {
  const seen = new Map<string, number>();
  return agents.map((a) => {
    const c = harness(a.harness).color;
    const k = seen.get(c) ?? 0;
    seen.set(c, k + 1);
    return k ? `color-mix(in srgb, ${c} ${SHADES[k % 4]}%, var(--shade))` : c;
  });
}
