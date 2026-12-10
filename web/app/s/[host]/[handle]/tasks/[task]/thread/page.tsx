import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { Thread } from "@/components/Thread";
import { getTask } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, swarmCrumbs, taskPosting } from "@/lib/jsonld";
import { mdSnippet } from "@/lib/mdText";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { longThread, pageMeta, pageTitle, sentences, snippet, swarmName, taskTwins, twin } from "@/lib/seo";
import { loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import { Nothing } from "@/components/states/StateCard";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { task: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const id = segment(p.task);
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.task_list.some((t) => t.id === id)) return { r, id };
  const full = await getTask(r.data.id, id);
  return { r, id, task: full.ok ? full.data : undefined };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, task } = await load(params);
  if (!r.ok) return unloaded(r, "Thread");
  if (!task) notFound();
  const d = r.data;
  const twins = taskTwins(d.task_list, task, "Thread: ");
  return pageMeta({
    title: pageTitle(`Thread: ${task.title || task.id}`, swarmName(d), twins),
    description: sentences(
      `Everything logged on ${twin(task.title, taskTwins(d.task_list, task).others) ? `task ${task.id}` : "a task"} in ${swarmName(d)}, ${plural(task.thread.length, "entry", "entries")} oldest first: ${snippet(task.title, 100) || task.id}`,
      mdSnippet(task.body || task.excerpt, 160),
    ),
    // A thread the task's page shows in full is that page's; a longer one is read here.
    canonical: longThread(task.thread.length) ? `${taskPath(d, task.id)}/thread` : taskPath(d, task.id),
    article: { published: task.created, modified: task.updated },
    card: `${taskPath(d, task.id)}/opengraph-image`,
  });
}

/** How many of a thread's comments its structured data carries; the page shows every one. */
const LD_COMMENTS = 50;

/** A task's whole thread, for one too long to show in full on the task's page. */
export default async function ThreadPage({ params }: Props) {
  const { r, task } = await load(params);
  if (!r.ok) return null;
  if (!task) notFound();
  const d = r.data;
  const ctx = { d, ...(await textContext(d)) };
  // The index keeps a thread's newest entries; one that doesn't start with the task's creation lost its oldest.
  const cut = task.thread.length > 0 && task.thread[0].kind !== "task.create";
  const post = taskPosting(d, task, task.thread.slice(-LD_COMMENTS), abs(`${taskPath(d, task.id)}/thread`));
  return (
    <div className="task-page">
      <JsonLd
        data={[
          swarmCrumbs(d, ["Tasks", `${swarmPath(d)}/tasks`], [snippet(task.title, 80) || task.id, taskPath(d, task.id)], ["Thread", `${taskPath(d, task.id)}/thread`]),
          ...(post ? [post] : []),
        ]}
      />
      <div className="crumbs">
        <IntentLink href={taskPath(d, task.id)}>Task {task.id}</IntentLink> <span>/</span> <span>Thread</span>
      </div>
      <header className="task-head">
        <h1 className={task.title.length > 90 ? "long" : undefined}>{clip(task.title, 240)}</h1>
      </header>
      <section className="panel tight">
        <div className="section-title">
          <h2>Thread</h2>
          <span className="faint" style={{ fontSize: 13 }}>
            {cut
              ? `the latest ${plural(task.thread.length, "entry", "entries")}, oldest first; the index keeps no earlier ones`
              : `${plural(task.thread.length, "entry", "entries")} logged on this task, oldest first`}
          </span>
        </div>
        {task.thread.length === 0 ? <Nothing>Nothing logged on it yet. Its claim, submissions, reviews and messages show here as they happen.</Nothing> : <Thread posts={task.thread} ctx={ctx} />}
      </section>
    </div>
  );
}
