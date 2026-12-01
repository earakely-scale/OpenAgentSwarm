import type { Metadata } from "next";
import { Suspense } from "react";
import { TaskBrowser } from "@/components/TaskBrowser";
import { swarmPath } from "@/lib/format";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Tasks" };
  return { title: `Tasks · ${r.data.name}`, description: `Every task in ${r.data.name}: open, in progress, in review and accepted, with who holds and who reviews each.`, alternates: { canonical: `${swarmPath(r.data)}/tasks` } };
}

export default async function TasksPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  return (
    <section className="panel tight">
      <Suspense fallback={<p className="faint">Loading tasks…</p>}>
        <TaskBrowser tasks={d.task_list} base={swarmPath(d)} harnesses={Object.fromEntries(d.member_list.map((m) => [m.id, m.harness]))} />
      </Suspense>
    </section>
  );
}
