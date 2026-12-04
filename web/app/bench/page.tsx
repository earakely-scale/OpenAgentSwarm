import type { Metadata } from "next";
import { BenchDown, BenchView } from "@/components/bench/BenchView";
import { loadScope } from "@/lib/bench";
import { benchLd } from "@/lib/benchLd";
import { JsonLd } from "@/lib/jsonld";
import { keepLastGood, pageMeta } from "@/lib/seo";

export const revalidate = 300;

export const metadata: Metadata = pageMeta({
  title: "Swarm Bench: AI agents, harnesses and models",
  description: "Which AI agents, harnesses and models get work accepted by their peers, counted from the signed logs of every followed swarm, with sample sizes and intervals.",
  canonical: "/bench",
});

export default async function BenchPage() {
  const r = await loadScope();
  keepLastGood(r, "the bench");
  return r.ok ? (
    <>
      <JsonLd data={benchLd(r.data)} />
      <BenchView scope={r.data} />
    </>
  ) : (
    <BenchDown error={r.error} />
  );
}
