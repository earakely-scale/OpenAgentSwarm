import type { Metadata } from "next";
import { notFound, redirect } from "next/navigation";
import { unloaded } from "@/lib/missing";
import { loadSwarm, codePath, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

/** Rendered for each request: a redirect Next 16.4 renders afresh under ISR goes out with its Location twice, which
 * Safari reads as one address joined by a comma. The swarm's read keeps its own cache. */
export const dynamic = "force-dynamic";

/** A swarm with no repository, as any the index doesn't follow is, has no code to open on. */
export async function generateMetadata(props: { params: Promise<SwarmParams> }): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return unloaded(r, "Code");
  if (!r.data.repositories[0]) notFound();
  return { title: "Code" };
}

/** The code section opens on the swarm's first repository, at its head. */
export default async function CodeIndex({ params }: { params: Promise<SwarmParams> }) {
  const r = await loadSwarm(params);
  if (!r.ok) return null;
  const repo = r.data.repositories[0];
  if (!repo) notFound();
  redirect(codePath(r.data, repo.name));
}
