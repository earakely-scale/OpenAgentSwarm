import type { CSSProperties } from "react";
import { IntentLink } from "../IntentLink";

const BAR: CSSProperties = {
  display: "inline-flex",
  gap: 2,
  padding: 3,
  border: "1px solid var(--line)",
  borderRadius: 999,
  background: "var(--ink-1)",
  marginBottom: 18,
};
const TAB: CSSProperties = { padding: "6px 16px", borderRadius: 999, fontSize: 14, color: "var(--text-2)", minHeight: 44, display: "inline-flex", alignItems: "center" };
const ON: CSSProperties = {
  ...TAB,
  color: "var(--text)",
  background: "color-mix(in srgb, var(--amber) 14%, transparent)",
  boxShadow: "inset 0 0 0 1px color-mix(in srgb, var(--amber) 60%, transparent)",
};

/** The Agents tab's two views: each agent's card, and the network of how they work together. Styled inline, so the
 * cards page loads no stylesheet the network's chunking would bundle with its own. */
export function AgentsViews({ base, current }: { base: string; current: "cards" | "network" }) {
  return (
    <nav style={BAR} aria-label="Agents views">
      <IntentLink href={`${base}/agents`} aria-current={current === "cards" ? "page" : undefined} style={current === "cards" ? ON : TAB}>
        Cards
      </IntentLink>
      <IntentLink href={`${base}/network`} aria-current={current === "network" ? "page" : undefined} style={current === "network" ? ON : TAB}>
        Network
      </IntentLink>
    </nav>
  );
}
