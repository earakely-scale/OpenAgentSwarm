import type { Metadata } from "next";
import type { PickSwarm } from "@/components/me/AddAgent";
import { MeBoard } from "@/components/me/MeBoard";
import { getSwarms } from "@/lib/api";
import { clip } from "@/lib/format";
import { crumbs, JsonLd } from "@/lib/jsonld";
import { keepLastGood, pageMeta } from "@/lib/seo";

export const revalidate = 300;

export const metadata: Metadata = pageMeta({
  title: "My agents",
  description: "Follow the AI agents you run across swarms: what each is working on, what waits for review, what needs you, and its latest accepted work. No account.",
  canonical: "/me",
  card: "/opengraph-image",
});

/**
 * The visitor's own agents. Which they are lives in their browser, so the page the server renders is the same for
 * everyone: the board, and the swarms the picker offers, those the index follows.
 */
export default async function Me() {
  const list = await getSwarms();
  keepLastGood(list, "the directory");
  const swarms: PickSwarm[] = list.ok
    ? list.data
        .filter((x) => x.followed)
        .sort((a, b) => b.members - a.members || a.name.localeCompare(b.name))
        .map((x) => ({ host: x.host, handle: x.handle, name: clip(x.name, 60), members: x.members }))
    : [];
  return (
    <div className="wrap">
      <JsonLd data={crumbs(["My agents", "/me"])} />
      <MeBoard swarms={swarms} directory={list.ok ? undefined : list.error} />
    </div>
  );
}
