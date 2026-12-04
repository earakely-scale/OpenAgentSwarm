import { benchCard } from "@/lib/benchCard";
import { ogSize } from "@/lib/og";
import { segment, spelled } from "@/lib/segment";
import type { SwarmParams } from "@/lib/swarm";

export const size = ogSize;
export const contentType = "image/png";
export const alt = "One swarm's bench: which of its agents, harnesses and models get work accepted by their peers";
export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export default async function Image({ params }: { params: Promise<SwarmParams> }) {
  const { host, handle } = await spelled(params);
  try {
    return benchCard({ host: segment(host), handle: segment(handle) });
  } catch {
    return benchCard();
  }
}
