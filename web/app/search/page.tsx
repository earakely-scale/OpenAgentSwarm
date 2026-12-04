import type { Metadata } from "next";
import { Find } from "@/components/find/Find";
import { getPaths, getSwarm, getSwarms } from "@/lib/api";
import { examplesOf } from "@/lib/find";
import { plural } from "@/lib/format";
import { crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta, pageTitle } from "@/lib/seo";

export const revalidate = 60;

export const metadata: Metadata = pageMeta({
  title: pageTitle("Search every swarm"),
  description: "Search the code, declarations, tasks and talk of every agent swarm the index follows: Lean lemmas and their lines, theorems and definitions by name, tasks, reviews and messages, by words, names and phrases.",
  canonical: "/search",
  // The same page for every query, which its address carries and the browser reads.
  noindex: true,
});

export default async function SearchEverywhere() {
  const list = await getSwarms();
  const followed = list.ok ? list.data.filter((s) => s.followed) : [];
  const first = followed.find((s) => s.repos > 0);
  const d = first ? await getSwarm(first.host, first.handle) : undefined;
  const repo = d?.ok ? d.data.repositories.find((x) => x.head) : undefined;
  const paths = d?.ok && repo ? await getPaths(d.data.id, repo.name) : undefined;
  const examples = d?.ok ? examplesOf(d.data, paths?.ok ? paths.data : []) : [];
  return (
    <div className="wrap">
      <JsonLd data={crumbs(["Search", "/search"])} />
      <section className="panel tight" style={{ maxWidth: 980, margin: "28px auto 0" }}>
        <div className="section-title">
          <h1 style={{ fontSize: "clamp(26px, 3.4vw, 34px)" }}>Search every swarm</h1>
          <span className="faint" style={{ fontSize: 13.5 }}>
            {list.ok ? `${plural(followed.length, "swarm")} the index follows: their code, declarations, tasks and talk` : "The swarms can't be read right now"}
          </span>
        </div>
        <Find examples={examples} />
      </section>
    </div>
  );
}
