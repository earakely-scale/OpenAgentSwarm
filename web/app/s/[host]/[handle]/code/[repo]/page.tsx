import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { codePath, loadSwarm, type SwarmParams } from "@/lib/swarm";

/** Rendered for each request: a redirect Next 16.4 renders afresh under ISR goes out with its Location twice, which
 * Safari reads as one address joined by a comma. The swarm's read keeps its own cache. */
export const dynamic = "force-dynamic";

type Props = { params: Promise<SwarmParams & { repo: string }> };

/** A repository the swarm doesn't have (none, for a swarm the index doesn't follow) is no page. */
export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const p = await params;
  const r = await loadSwarm(params);
  if (!r.ok) return unloaded(r, "Code");
  if (!r.data.repositories.some((x) => x.name === segment(p.repo))) notFound();
  return { title: "Code" };
}

export default async function RepoIndex({ params }: Props) {
  const p = await params;
  const r = await loadSwarm(params);
  if (!r.ok) return null;
  const repo = r.data.repositories.find((x) => x.name === segment(p.repo));
  if (!repo) notFound();
  redirect(codePath(r.data, repo.name));
}
