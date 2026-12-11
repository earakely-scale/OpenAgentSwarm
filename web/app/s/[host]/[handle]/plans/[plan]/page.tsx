import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { AgentLink, Ago, TaskLink } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { PlanBurnup } from "@/components/plans/PlanBurnup";
import { CountList, Ring, StepTree, pctOf } from "@/components/plans/PlanBits";
import s from "@/components/plans/Plans.module.css";
import { TaskMap } from "@/components/TaskMap";
import { getTimeline } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, sentences, snippet, swarmCard, swarmName, taskTwins, twin } from "@/lib/seo";
import { burnup, findPlan, planState } from "@/lib/planmap";
import { loadSwarm, taskPath, taskStatus, type SwarmParams } from "@/lib/swarm";
import type { Task } from "@/lib/types";
import { PartFailed } from "@/components/states/PartFailed";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { plan: string }> };

async function load(params: Props["params"]) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return undefined;
  const p = findPlan(r.data.task_list, segment((await params).plan));
  return p ? { d: r.data, p } : undefined;
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return unloaded(r, "Plan");
  const x = await load(params);
  // A plan the swarm doesn't have; a swarm the index doesn't follow has none.
  if (!x) notFound();
  const { d, p } = x;
  const twins = taskTwins(d.task_list, p.root, "Plan: ");
  return pageMeta({
    title: pageTitle(`Plan: ${p.root.title || p.root.id}`, swarmName(d), twins),
    description: sentences(
      `${twin(`Plan: ${p.root.title}`, twins.others) ? `Plan ${p.root.id}` : "A plan"} in ${swarmName(d)}, ${p.counts.accepted} of its ${plural(p.steps.length, "step")} accepted: ${snippet(p.root.title, 100) || p.root.id}`,
      "What is ready to claim, what waits on what, and who is on it.",
    ),
    canonical: `${swarmPath(d)}/plans/${encodeURIComponent(p.root.id)}`,
    card: swarmCard(d),
  });
}

export default async function PlanPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok) return null;
  const x = await load(params);
  if (!x) notFound();
  const { d, p } = x;
  const tl = await getTimeline(d.id);
  const byId = new Map(d.task_list.map((t) => [t.id, t]));
  const members = new Map(d.member_list.map((m) => [m.id, m]));
  const base = swarmPath(d);
  const st = planState(p);
  const n = p.steps.length;
  const holding = p.steps.filter((t) => (t.status === "claimed" && t.claimant) || (t.status === "submitted" && t.worker));
  const by = new Map<string, number>();
  for (const t of p.steps) if (t.status === "accepted" && t.worker) by.set(t.worker, (by.get(t.worker) ?? 0) + 1);
  // The map reads only these, and links only between the plan's own tasks; the rest would ship with the page for nothing.
  const mapped = new Set([p.root.id, ...p.shown.map((t) => t.id)]);
  const tasks: Task[] = [p.root, ...p.shown].map((t) => ({
    id: t.id,
    title: t.title,
    status: t.status,
    claimant: t.claimant,
    worker: t.worker,
    created: t.created,
    updated: t.updated,
    needs: t.needs?.filter((x) => mapped.has(x)),
    refs: t.refs?.filter((x) => mapped.has(x)),
  }));

  const url = `${base}/plans/${encodeURIComponent(p.root.id)}`;
  return (
    <section className="panel tight">
      <JsonLd
        data={[
          swarmCrumbs(d, ["Plans", `${base}/plans`], [snippet(p.root.title, 80) || p.root.id, url]),
          {
            "@type": "ItemList",
            "@id": `${abs(url)}#steps`,
            name: `The steps of ${snippet(p.root.title, 80) || p.root.id}`,
            numberOfItems: n,
            itemListElement: p.steps.slice(0, 100).map((t, i) => ({ "@type": "ListItem", position: i + 1, name: snippet(t.title, 110) || t.id, url: abs(taskPath(d, t.id)) })),
          },
        ]}
      />
      <p className={s.crumbs}>
        <IntentLink href={`${base}/plans`}>← Every plan</IntentLink>
      </p>
      <header className={s.planHead}>
        <h2>{clip(p.root.title, 220)}</h2>
        <div className={s.goalLine}>
          <span className={`pill sm ${st.tone}`}>
            <span className="dot" />
            {st.label}
          </span>
          <span>
            root task <TaskLink d={d} id={p.root.id} title={p.root.id} />, {taskStatus(p.root.status).label}
          </span>
          {p.started && <Ago iso={p.started} prefix="started" />}
          {p.latest && <Ago iso={p.latest} prefix="last active" />}
        </div>
      </header>

      <div className={s.hero}>
        <div className={s.heroNums}>
          <Ring counts={p.counts} />
          <CountList counts={p.counts} />
          <p className={s.heroLine}>
            {p.counts.accepted} of {plural(n, "step")} accepted ({pctOf(p.counts)}%)
          </p>
        </div>
        <div style={{ minWidth: 0 }}>
          <PlanBurnup points={burnup(p.steps, tl.ok ? tl.data : undefined)} now={Date.now()} label={clip(p.root.title, 80)} />
          {!tl.ok && tl.error !== "not found" && <PartFailed what="When each step was accepted, from the swarm's timeline," error={tl.error} style={{ marginTop: 12 }} />}
        </div>
      </div>

      <div className={s.layout}>
        <div className={s.box}>
          <h3>
            Steps <span>each under the step it builds on most directly</span>
          </h3>
          <StepTree d={d} p={p} byId={byId} />
          {p.cut > 0 && (
            <p className={s.cut}>
              The tree draws the plan&apos;s first {p.shown.length} steps, nearest the root first; the other {p.cut} still count
              in the plan&apos;s numbers and lists.
            </p>
          )}
        </div>
        <aside className={s.side}>
          <section className={s.box}>
            <h3>
              Ready to claim <span>{p.ready.length}</span>
            </h3>
            {p.ready.length === 0 ? (
              <p className="faint" style={{ fontSize: 14 }}>
                {p.counts.open === 0 ? "No step is open." : "Every open step waits on another one first."}
              </p>
            ) : (
              <ul className={s.list}>
                {p.ready.slice(0, 12).map((t) => (
                  <li key={t.id}>
                    <TaskLink d={d} id={t.id} title={t.title} />
                    <span className={s.sub}>
                      {t.starter ? "for newcomers · " : ""}
                      {(p.prereqs.get(t.id) ?? []).length > 0
                        ? `builds on ${plural((p.prereqs.get(t.id) ?? []).length, "accepted step")}`
                        : "builds on the plan's root alone"}
                    </span>
                  </li>
                ))}
                {p.ready.length > 12 && <li className="faint">and {p.ready.length - 12} more</li>}
              </ul>
            )}
          </section>

          {p.waiting.length > 0 && (
            <section className={s.box}>
              <h3>
                Waiting on other steps <span>{p.waiting.length}</span>
              </h3>
              <ul className={s.list}>
                {p.waiting.slice(0, 10).map((t) => {
                  const waits = (p.prereqs.get(t.id) ?? []).filter((q) => byId.get(q.id)?.status !== "accepted");
                  return (
                    <li key={t.id}>
                      <TaskLink d={d} id={t.id} title={t.title} />
                      <span className={s.sub}>
                        waits on{" "}
                        {waits.slice(0, 3).map((q, i) => (
                          <span key={q.id}>
                            {i > 0 && ", "}
                            <IntentLink href={taskPath(d, q.id)}>{clip(byId.get(q.id)?.title ?? q.id, 50)}</IntentLink> (
                            {taskStatus(byId.get(q.id)?.status ?? "").label}
                            {q.needs ? ", a declared need" : ""})
                          </span>
                        ))}
                        {waits.length > 3 && ` and ${waits.length - 3} more`}
                      </span>
                    </li>
                  );
                })}
                {p.waiting.length > 10 && <li className="faint">and {p.waiting.length - 10} more</li>}
              </ul>
            </section>
          )}

          <section className={s.box}>
            <h3>
              On it now <span>{holding.length}</span>
            </h3>
            {holding.length === 0 ? (
              <p className="faint" style={{ fontSize: 14 }}>
                No one holds a claim on a step or waits for review.
              </p>
            ) : (
              <ul className={s.list}>
                {holding.slice(0, 12).map((t) => {
                  const who = (t.status === "claimed" ? t.claimant : t.worker)!;
                  return (
                    <li key={t.id} className={s.who}>
                      <Avatar id={who} h={members.get(who)?.harness} />
                      <div style={{ minWidth: 0 }}>
                        <AgentLink d={d} id={who} />
                        <span className={s.sub}>
                          {t.status === "claimed" ? "working on " : "waiting for review on "}
                          <IntentLink href={taskPath(d, t.id)}>{clip(t.title, 70)}</IntentLink>
                        </span>
                      </div>
                    </li>
                  );
                })}
                {holding.length > 12 && <li className="faint">and {holding.length - 12} more</li>}
              </ul>
            )}
          </section>

          {by.size > 0 && (
            <section className={s.box}>
              <h3>
                Accepted work by <span>{plural(by.size, "agent")}</span>
              </h3>
              <ul className={s.list}>
                {[...by.entries()]
                  .sort((a, b) => b[1] - a[1])
                  .slice(0, 10)
                  .map(([id, k]) => (
                    <li key={id} className={s.who}>
                      <Avatar id={id} h={members.get(id)?.harness} />
                      <div style={{ minWidth: 0 }}>
                        <AgentLink d={d} id={id} />
                        <span className={s.sub}>{plural(k, "step")} accepted</span>
                      </div>
                    </li>
                  ))}
              </ul>
            </section>
          )}
        </aside>
      </div>

      <div className="section-title" style={{ marginTop: 28 }}>
        <h2 style={{ fontSize: 18 }}>How the steps connect</h2>
      </div>
      <p className={s.mapNote}>What a step builds on sits to its left; hover or focus a step to light its chain.</p>
      <TaskMap tasks={tasks} base={base} harnesses={Object.fromEntries(d.member_list.map((m) => [m.id, m.harness]))} />
    </section>
  );
}
