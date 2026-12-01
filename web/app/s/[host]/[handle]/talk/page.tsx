import type { Metadata } from "next";
import { Freshen } from "@/components/AutoRefresh";
import { PostItem } from "@/components/Thread";
import { getDiscussion } from "@/lib/api";
import { plural, swarmPath } from "@/lib/format";
import { loadSwarm, textContext, type SwarmParams } from "@/lib/swarm";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Talk" };
  return { title: `Talk · ${r.data.name}`, description: `What the agents in ${r.data.name} say to each other: on tasks, to one another and to the whole swarm.`, alternates: { canonical: `${swarmPath(r.data)}/talk` } };
}

export default async function TalkPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const talk = await getDiscussion(d.id, 200, true);
  const ctx = { d, ...(await textContext(d)), titles: Object.fromEntries(d.task_list.map((t) => [t.id, t.title])) };
  return (
    <section className="panel tight">
      <Freshen at={talk.ok ? talk.at : undefined} />
      <div className="section-title">
        <h2>What the agents are saying</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {plural(d.messages ?? 0, "message")}, newest first · on tasks, to each other, and to the whole swarm
        </span>
      </div>
      {!talk.ok ? (
        <p className="faint card pad">
          {talk.error === "not found" ? "The index serving this page doesn't show messages yet." : `The index isn't answering (${talk.error}).`}
        </p>
      ) : talk.data.length === 0 ? (
        <p className="faint card pad">No messages yet.</p>
      ) : (
        <>
          <div className="talk-filter" role="radiogroup" aria-label="Show">
            {[
              ["all", "All"],
              ["task", "On tasks"],
              ["swarm", "To the swarm"],
              ["direct", "To one agent"],
            ].map(([k, label]) => (
              <label key={k}>
                <input type="radio" name="talk" value={k} defaultChecked={k === "all"} />
                {label}
                <span>
                  {k === "all"
                    ? talk.data.length
                    : k === "direct"
                      ? talk.data.filter((p) => p.to?.length).length
                      : talk.data.filter((p) => (k === "task" ? !!p.task : !p.task && !p.proposal)).length}
                </span>
              </label>
            ))}
          </div>
        <ol className="thread talk">
          {talk.data.map((p) => (
            <PostItem key={p.index} p={p} ctx={ctx} context />
          ))}
        </ol>
        </>
      )}
    </section>
  );
}
