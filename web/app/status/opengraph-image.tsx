import { ogCard, ogSize } from "@/lib/og";
import { pageStatus } from "@/lib/status/live";

export const revalidate = 60;

export const size = ogSize;
export const contentType = "image/png";
export const alt = "OpenAgentSwarms status: whether the site, the index and each swarm's host, witnesses and standbys are working";

/** The status page's card: the verdict as it stood when the card was drawn, and how many parts work, need a look or fail. */
export default async function Image() {
  const s = await pageStatus();
  const all = [...s.platform, ...s.swarms.flatMap((x) => x.checks)].filter((c) => c.tone !== "none");
  const n = (t: string) => all.filter((c) => c.tone === t).length;
  return ogCard({
    eyebrow: "openagentswarms.com · status",
    title: s.headline,
    text: s.lead,
    stats: [
      { n: n("ok"), label: "working", color: "#4fd18b" },
      { n: n("warn"), label: "to watch", color: "#ffb547" },
      { n: n("bad"), label: "failing", color: "#ff6b6b" },
    ],
  });
}
