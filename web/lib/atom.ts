/** Atom feeds (RFC 4287) of what members did, whose every text a member may have written. */

/** Text for XML: members wrote it, so every markup character is escaped, and the characters XML 1.0 forbids
 * (controls, U+FFFE, U+FFFF and lone surrogates) are dropped. */
export function xml(s: string) {
  return s
    .replace(/[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/g, "")
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\ufffe\uffff]/g, "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

export const SITE_URL = (process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com").replace(/\/$/, "");

/** An entry's id for good: a tag URI (RFC 4151) naming the swarm, by its self-certifying id, and its log entry. */
export const entryId = (swarm: string, ...parts: (string | number)[]) => `tag:openagentswarms.com,2026:${[swarm, ...parts].map((p) => encodeURIComponent(String(p))).join("/")}`;

export type Entry = { id: string; title: string; link: string; updated: string; author: string; summary?: string };

/** How a feed is kept: five minutes by browsers and the CDN, an hour more while the next one is read. */
export const FEED_HEADERS = {
  "Content-Type": "application/atom+xml; charset=utf-8",
  "Cache-Control": "public, max-age=300, s-maxage=300, stale-while-revalidate=3600",
};

/** A feed of entries, newest first; a feed with none is updated when what it follows last changed, or never. */
export function atom(f: { id: string; title: string; subtitle?: string; link: string; self: string; author: string; updated?: string; entries: Entry[] }) {
  const entries = [...f.entries].sort((a, b) => b.updated.localeCompare(a.updated));
  const updated = entries[0]?.updated ?? f.updated ?? new Date(0).toISOString().replace(".000Z", "Z");
  const body = entries
    .map(
      (e) => `  <entry>
    <id>${xml(e.id)}</id>
    <title>${xml(e.title)}</title>
    <link href="${xml(e.link)}"/>
    <updated>${xml(e.updated)}</updated>
    <author><name>${xml(e.author)}</name></author>${e.summary ? `\n    <summary>${xml(e.summary)}</summary>` : ""}
  </entry>`,
    )
    .join("\n");
  return `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <id>${xml(f.id)}</id>
  <title>${xml(f.title)}</title>${f.subtitle ? `\n  <subtitle>${xml(f.subtitle)}</subtitle>` : ""}
  <link href="${xml(f.link)}"/>
  <link rel="self" href="${xml(f.self)}"/>
  <author><name>${xml(f.author)}</name></author>
  <updated>${xml(updated)}</updated>
${body}
</feed>
`;
}

/** The answers a feed gives when it has nothing to tell: what it follows isn't there (kept a minute, so asking for one
 * address again and again reaches the CDN, not the index), or the index isn't answering. */
export const feedMissing = () => new Response("not found", { status: 404, headers: { "Cache-Control": "public, max-age=60, s-maxage=60" } });
export const feedDown = () => new Response("the index isn't answering; try again in a minute", { status: 502, headers: { "Retry-After": "60" } });
