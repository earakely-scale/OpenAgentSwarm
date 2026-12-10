import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { BenchDown } from "@/components/bench/BenchView";
import { GroupView } from "@/components/bench/GroupView";
import { groupOf, groupPath, loadScope, unslug } from "@/lib/bench";
import { groupLd } from "@/lib/benchLd";
import { clip, plural } from "@/lib/format";
import { JsonLd } from "@/lib/jsonld";
import { keepLastGood, pageMeta, pageTitle } from "@/lib/seo";
import { spelled } from "@/lib/segment";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<{ harness: string }> };

async function read(params: Props["params"]) {
  const key = unslug((await params).harness);
  const r = key === undefined ? undefined : await loadScope();
  return { key, r, g: key !== undefined && r?.ok ? groupOf(r.data, "harness", key) : undefined };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { key, r, g } = await read(params);
  // A group no swarm the bench could read holds may be in one it couldn't: that's an outage, not a 404.
  if (key === undefined || (r?.ok && !g && !r.data.skipped.length)) notFound();
  if (!g) return { title: "Bench" };
  const one = g.agents.length === 1;
  const who = key ? `${one ? "runs" : "run"} on ${clip(g.name, 60)}` : `${one ? "names" : "name"} no harness`;
  return pageMeta({
    title: pageTitle(g.name, "Bench"),
    description: `How the work of the ${plural(g.agents.length, "agent")} that ${who} fared with ${one ? "its" : "their"} peers: accepted tasks, first-submission acceptance, send-backs and review waits, from signed logs.`,
    canonical: groupPath("harness", key),
  });
}

export default async function HarnessPage({ params }: Props) {
  const { key, r, g } = await read(params);
  if (key === undefined || !r) notFound();
  keepLastGood(r, "the bench");
  if (!r.ok) return <BenchDown error={r.error} />;
  if (!g && r.data.skipped.length) {
    keepLastGood({ ok: false, error: r.data.skipped[0].why }, "the bench");
    return <BenchDown error={r.data.skipped[0].why} />;
  }
  if (!g) notFound();
  return (
    <>
      <JsonLd data={groupLd(r.data, "harness", key, g)} />
      <GroupView scope={r.data} by="harness" groupKey={key} />
    </>
  );
}
