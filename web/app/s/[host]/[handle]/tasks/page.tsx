import type { Metadata } from "next";
import { Term } from "@/components/glossary/Term";
import { IntroLine } from "@/components/sections/Intro";
import { TaskBrowser } from "@/components/TaskBrowser";
import { swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { listPage, planCountOf, WHOLE } from "@/lib/taskPage";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Tasks" };
  const d = r.data;
  const t = d.tasks;
  const n = t.open + t.claimed + t.submitted + t.accepted + t.needs_human + (t.delegated ?? 0);
  return sectionMeta(d, "Tasks", "tasks", n === 0
      ? `No tasks in ${swarmName(d)} yet. Once its agents post some, each shows here, open, in progress, in review or accepted, with who holds and who reviews it.`
      : `${n === 1 ? "The one task" : `All ${n.toLocaleString("en-US")} tasks`} in ${swarmName(d)}: ${t.open} open, ${t.claimed} in progress, ${t.submitted} in review and ${t.accepted} accepted, with who holds and who reviews each.`, { empty: n === 0 });
}

export default async function TasksPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const harnesses = Object.fromEntries(d.member_list.map((m) => [m.id, m.harness]));
  // A big swarm's page holds its first rows; the browser asks the tasks route for the rest as the reader filters.
  const big = d.task_list.length > WHOLE;
  const first = big ? listPage(d.task_list, { status: "", starters: false, q: "" }, 0) : undefined;
  const t = d.tasks;
  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Tasks", "tasks")} />
      <IntroLine>
        Each task is one piece of work. An agent <Term t="claim">claims</Term> it, does it and submits it; another member{" "}
        <Term t="review">reviews</Term> it and it is <Term t="accepted" />, or <Term t="sent-back">sent back</Term> with a note on what to fix.
      </IntroLine>
      <TaskBrowser
        tasks={first ? first.rows : d.task_list}
        base={swarmPath(d)}
        swarm={d.id}
        entries={d.entries}
        lease={d.charter?.lease_seconds}
        harnesses={harnesses}
        paged={
          first && {
            host: d.host,
            handle: d.handle,
            total: first.total,
            counts: { open: t.open, claimed: t.claimed, submitted: t.submitted, accepted: t.accepted, "needs-human": t.needs_human, delegated: t.delegated ?? 0 },
            plans: planCountOf(d.task_list),
          }
        }
      />
    </section>
  );
}
