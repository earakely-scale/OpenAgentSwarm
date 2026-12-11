import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { BenchDown } from "@/components/bench/BenchView";
import { GroupView } from "@/components/bench/GroupView";
import { groupOf, groupPath, loadScope, unread, unslug } from "@/lib/bench";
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
  if (key === undefined || (r?.ok && !g && !unread(r.data))) notFound();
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
  const down = !g && unread(r.data);
  if (down) {
    keepLastGood({ ok: false, error: down }, "the bench");
    return <BenchDown error={down} />;
  }
  if (!g) notFound();
  return (
    <>
      <JsonLd data={groupLd(r.data, "harness", key, g)} />
      <GroupView scope={r.data} by="harness" groupKey={key} />
    </>
  );
}
