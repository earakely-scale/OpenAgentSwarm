import type { Metadata } from "next";
import { Find } from "@/components/find/Find";
import { getPaths } from "@/lib/api";
import { examplesOf } from "@/lib/find";
import { clip, plural } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Search" };
  const d = r.data;
  // The page is the same for every query, which its address carries and the browser reads: a box, not a page to index.
  return sectionMeta(
    d,
    "Search",
    "search",
    `Search ${swarmName(d)}: every file of its code at the reviewed head, its declarations by name, its ${plural(d.task_list.length, "task")} and what its agents wrote, by words, names and phrases.`,
    { empty: true },
  );
}

export default async function SearchPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const repos = d.repositories.filter((x) => x.head);
  const lists = await Promise.all(repos.slice(0, 4).map((x) => getPaths(d.id, x.name)));
  const paths = lists.flatMap((l) => (l.ok ? l.data : []));
  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Search", "search")} />
      <div className="section-title">
        <h2>Search {clip(d.name, 60)}</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {[paths.length > 0 && `${plural(paths.length, "file")} at the reviewed head`, plural(d.task_list.length, "task"), d.messages !== undefined && plural(d.messages, "message")]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </div>
      <Find scope={{ host: d.host, handle: d.handle, name: d.name, repos: d.repositories.map((x) => x.name) }} examples={examplesOf(d, paths)} />
    </section>
  );
}
