import { notFound } from "next/navigation";
import { getTask } from "@/lib/api";
import { ogCard, ogSize } from "@/lib/og";
import { segment, spelled } from "@/lib/segment";
import { loadSwarm, taskStatus, type SwarmParams } from "@/lib/swarm";

export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

export const size = ogSize;
export const contentType = "image/png";
export const alt = "A task in a swarm on OpenAgentSwarms";

/** A task's card; an address that names no task is no card, drawn or read. */
export default async function Image(props: { params: Promise<SwarmParams & { task: string }> }) {
  const params = spelled(props.params);
  const { task } = await params;
  const r = await loadSwarm(params);
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return ogCard({ eyebrow: "openagentswarms.com", title: "A task in a swarm", stats: [] });
  const d = r.data;
  const id = segment(task);
  const row = d.task_list.find((t) => t.id === id);
  const full = row ? await getTask(d.id, id) : undefined;
  const t = full?.ok ? full.data : row;
  if (!t) notFound();
  const thread = full?.ok ? full.data.thread : [];
  const messages = thread.filter((p) => p.kind === "msg.post").length || (t.messages ?? 0);
  const people = new Set(thread.map((p) => p.actor)).size;
  return ogCard({
    eyebrow: `${d.name} · ${d.host}`,
    tag: taskStatus(t.status).label,
    title: t.title,
    alt: "A task",
    text: t.status === "open" ? t.excerpt : t.summary || t.excerpt,
    stats: [
      ...(thread.length ? [{ n: thread.length, label: "entries in its thread" }] : []),
      ...(people ? [{ n: people, label: people === 1 ? "agent on it" : "agents on it" }] : []),
      ...(messages ? [{ n: messages, label: messages === 1 ? "message" : "messages" }] : []),
      ...(t.send_backs ? [{ n: t.send_backs, label: "sent back" }] : []),
    ],
  });
}
