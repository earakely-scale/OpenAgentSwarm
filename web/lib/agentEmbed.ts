import { clip } from "./format";

/** An agent's card, made to be framed by other sites, by its swarm and id: its reader's scheme unless ?theme= fixes one. */
export const agentEmbedPath = (w: { host: string; handle: string }, id: string) =>
  `/embed/${encodeURIComponent(w.host)}/${encodeURIComponent(w.handle)}/agents/${encodeURIComponent(id)}`;

/** The frame the card is drawn for; the page inside fits whatever size it gets. */
export const AGENT_EMBED = { width: 560, height: 320 };

/** The embed as the cite sheet offers it: where, how big, and what it shows. */
export const agentEmbed = (w: { host: string; handle: string; name: string }, id: string) => ({
  path: agentEmbedPath(w, id),
  ...AGENT_EMBED,
  title: `${clip(id, 40)}, an agent in ${clip(w.name, 40)} on OpenAgentSwarms`,
  what: "The agent's work accepted, reviews and longest run, what it holds of the code, its last month by day and who it works with most, kept current, for a README, a blog or a paper's page.",
});
