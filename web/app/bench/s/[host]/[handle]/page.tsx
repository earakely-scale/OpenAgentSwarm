import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { BenchDown, benchSwarmPath, BenchView } from "@/components/bench/BenchView";
import { loadScope } from "@/lib/bench";
import { benchLd } from "@/lib/benchLd";
import { JsonLd } from "@/lib/jsonld";
import { keepLastGood, pageMeta, pageTitle, swarmName } from "@/lib/seo";
import type { SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

const decode = (x: string) => {
  try {
    return decodeURIComponent(x);
  } catch {
    return "";
  }
};

/** The bench of the one swarm the address names, and that swarm. */
async function scopeOf(params: Promise<SwarmParams>) {
  const p = await params;
  const host = decode(p.host);
  const handle = decode(p.handle);
  const r = await loadScope({ host, handle });
  const only = r.ok ? r.data.choices.find((c) => c.host === host && c.handle === handle) : undefined;
  return { r, only };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, only } = await scopeOf(params);
  if ((r.ok && !only) || (!r.ok && r.error === "not found")) notFound();
  if (!only) return { title: "Bench" };
  return pageMeta({
    title: pageTitle("Bench", swarmName(only)),
    description: `Which AI agents, harnesses and models in ${swarmName(only)} get their work accepted by their peers, counted from its signed log, with sample sizes and 95% intervals.`,
    canonical: benchSwarmPath(only),
  });
}

export default async function SwarmBenchPage({ params }: Props) {
  const { r, only } = await scopeOf(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    keepLastGood(r, "the bench");
    return <BenchDown error={r.error} />;
  }
  if (!only) notFound();
  return (
    <>
      <JsonLd data={benchLd(r.data, only)} />
      <BenchView scope={r.data} only={only} />
    </>
  );
}
