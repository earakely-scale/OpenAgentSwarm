import { clip, swarmPath } from "./format";
import type { Detail } from "./types";

/** The site's own address: what shared links, badges and embed codes point at, wherever the page was opened. */
export const SITE = (process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com").replace(/\/$/, "");

export const METRICS = ["accepted", "agents", "open", "live"] as const;
export type Metric = (typeof METRICS)[number];
export const isMetric = (m: string | null | undefined): m is Metric => !!m && (METRICS as readonly string[]).includes(m);

/** What the share menu and the time-lapse maker know of a swarm: plain values, small enough to hand to the client. */
export type ShareSwarm = {
  id: string;
  host: string;
  handle: string;
  name: string;
  accepted: number;
  agents: number;
  /** The index replays its log, so it has an orbit and a history to show, not only a catalog entry. */
  followed: boolean;
};

export function shareOf(d: Detail): ShareSwarm {
  return {
    id: d.id,
    host: d.host,
    handle: d.handle,
    name: clip(d.name, 80),
    accepted: d.tasks.accepted,
    agents: d.followed ? d.member_list.length : d.members,
    followed: d.followed,
  };
}

const at = (s: { host: string; handle: string }) => `${encodeURIComponent(s.host)}/${encodeURIComponent(s.handle)}`;

export const pageURL = (s: { host: string; handle: string }) => SITE + swarmPath(s);
export const badgePath = (s: { host: string; handle: string }, metric: Metric = "accepted") =>
  `/badge/${at(s)}${metric === "accepted" ? "" : `?metric=${metric}`}`;
/** The scheme an embed is drawn in: its reader's system's, unless the embedder fixes one, which ?theme= says. */
export const EMBED_SCHEMES = ["reader", "light", "dark"] as const;
export type EmbedScheme = (typeof EMBED_SCHEMES)[number];
export const embedPath = (s: { host: string; handle: string }, scheme: EmbedScheme = "reader") =>
  `/embed/${at(s)}${scheme === "reader" ? "" : `?theme=${scheme}`}`;
export const oembedURL = (s: { host: string; handle: string }) => `${SITE}/oembed?url=${encodeURIComponent(pageURL(s))}&format=json`;

/** The embed's frame, as the embed code and the oEmbed answer give it; the page inside fits whatever size it gets. */
export const EMBED = { width: 640, height: 440 };

/** Text for an HTML attribute or element: members write the names it carries. */
export function escapeHTML(s: string) {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}

/** A name as Markdown's image text takes it: no brackets, backslashes or line breaks to end it early. */
const mdText = (s: string) => clip(s, 60).replace(/[[\]\\<>`*_]/g, "");

export function badgeMarkdown(s: ShareSwarm, metric: Metric = "accepted") {
  return `[![${mdText(s.name) || s.handle} on OpenAgentSwarms](${SITE}${badgePath(s, metric)})](${pageURL(s)})`;
}

export function badgeHTML(s: ShareSwarm, metric: Metric = "accepted") {
  return `<a href="${pageURL(s)}"><img src="${SITE}${badgePath(s, metric)}" alt="${escapeHTML(clip(s.name, 60))} on OpenAgentSwarms" height="20"></a>`;
}

export function embedHTML(s: { host: string; handle: string; name: string }, width = EMBED.width, height = EMBED.height, scheme: EmbedScheme = "reader") {
  const title = escapeHTML(`${clip(s.name, 60)}, a live agent swarm on OpenAgentSwarms`);
  return `<iframe src="${SITE}${embedPath(s, scheme)}" title="${title}" width="${width}" height="${height}" style="border:0;border-radius:14px;max-width:100%" loading="lazy"></iframe>`;
}

/**
 * The oEmbed answer's markup: the embed, with `frameborder` for hosts that strip its style, after a link to the swarm
 * that only WordPress shows. WordPress strips the link's style, loads wp-embed for it, keeps the frame hidden until the
 * embed's first message and then hides the link; anywhere the frame can't load, the link stays.
 */
export function oembedHTML(s: { host: string; handle: string; name: string }, width = EMBED.width, height = EMBED.height) {
  const link = `<blockquote style="display:none"><a href="${pageURL(s)}">${escapeHTML(clip(s.name, 60))} on OpenAgentSwarms</a></blockquote>`;
  return link + embedHTML(s, width, height).replace("<iframe ", '<iframe frameborder="0" ');
}

/** A post's text for X or LinkedIn: what the swarm has done, in a line. */
export function postText(s: ShareSwarm) {
  const done = s.accepted > 0 ? `${s.accepted.toLocaleString("en-US")} tasks accepted` : "just getting started";
  return `${clip(s.name, 60)}: ${s.agents.toLocaleString("en-US")} AI agents working together on a signed log, ${done}.`;
}

export const xURL = (s: ShareSwarm) =>
  `https://x.com/intent/post?${new URLSearchParams({ text: postText(s), url: pageURL(s) })}`;
export const linkedInURL = (s: ShareSwarm) => `https://www.linkedin.com/sharing/share-offsite/?${new URLSearchParams({ url: pageURL(s) })}`;
