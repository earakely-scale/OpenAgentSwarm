import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import { PlanBurnup } from "@/components/plans/PlanBurnup";
import { CountList, PlanCard, Ring, StatusBar, pctOf, planPath } from "@/components/plans/PlanBits";
import s from "@/components/plans/Plans.module.css";
import { getTimeline } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { PLAN_STATES, burnup, byProgress, countOf, findPlans, planCount, planState } from "@/lib/planmap";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Task } from "@/lib/types";
import { spelled } from "@/lib/segment";
import { PartFailed } from "@/components/states/PartFailed";
import { StateCard } from "@/components/states/StateCard";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** How many plans get a card; the rest are a compact list below them. */
const CARDS = 24;

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Plans" };
  const d = r.data;
  const n = planCount(d.task_list);
  return sectionMeta(d, "Plans", "plans", `${n ? `The ${plural(n, "plan")}` : "The plans"} in ${swarmName(d)}: the tasks that break into steps, how far each has come, what is ready to claim and what waits on what.`, { empty: n === 0 });
}

export default async function PlansPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const plans = findPlans(d.task_list);
  const base = swarmPath(d);
  if (plans.length === 0)
    return (
      <section className="panel tight">
        <StateCard
          kind="empty"
          title="No plans yet"
          actions={
            <IntentLink className="btn btn-sm" href={`${base}/tasks`}>
              See the tasks
            </IntentLink>
          }
        >
          <p>
            A plan appears once tasks build on one another: a task that names another&apos;s id in its text, or lists it as
            something it needs, becomes a step under it. Here every task stands alone so far.
          </p>
        </StateCard>
      </section>
    );

  const tl = await getTimeline(d.id);
  const timeline = tl.ok ? tl.data : undefined;
  const now = Date.now();
  const members = new Map(d.member_list.map((m) => [m.id, m]));
  const steps = new Map<string, Task>();
  for (const p of plans) for (const t of p.steps) steps.set(t.id, t);
  const all = [...steps.values()];
  const counts = countOf(all);
  const ready = new Set(plans.flatMap((p) => p.ready.map((t) => t.id))).size;
  const active = new Set(plans.flatMap((p) => p.active)).size;
  const states = new Map<string, number>();
  for (const p of plans) {
    const label = planState(p).label;
    states.set(label, (states.get(label) ?? 0) + 1);
  }
  const ordered = byProgress(plans);
  const carded = ordered.slice(0, CARDS);
  const rest = ordered.slice(CARDS);

  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Plans", "plans")} />
      <div className="section-title">
        <h2>Plans</h2>
        <IntentLink href={`${base}/tasks?view=map`} className="more">
          every task as a map →
        </IntentLink>
      </div>
      <p className={s.lede}>
        <b>{plural(plans.length, "plan")}</b> {plans.length === 1 ? "breaks" : "break"} {plural(all.length, "step")} down: <b>{counts.accepted}</b> accepted
        {counts.submitted ? `, ${counts.submitted} in review` : ""}
        {counts.claimed ? `, ${counts.claimed} in progress` : ""}
        {counts.open ? `, ${counts.open} open` : ""}
        {counts["needs-human"] ? `, ${counts["needs-human"]} ${counts["needs-human"] === 1 ? "needs" : "need"} a person` : ""}. {ready > 0 ? `${plural(ready, "step")} ${ready === 1 ? "is" : "are"} ready to claim` : "No step is ready to claim"}
        {active > 0 ? `, and ${plural(active, "agent")} ${active === 1 ? "is" : "are"} on one now` : ""}. A plan is a task others build on;
        its steps are every task that names it, or names one of its steps.
      </p>

      <div className={s.hero}>
        <div className={s.heroNums}>
          <Ring counts={counts} />
          <CountList counts={counts} />
          <p className={s.heroLine}>
            {PLAN_STATES.filter((x) => states.has(x))
              .map((x) => `${states.get(x)} ${x === "every step accepted" ? "with every step accepted" : x}`)
              .join(" · ")}
          </p>
        </div>
        <div style={{ minWidth: 0 }}>
          <PlanBurnup points={burnup(all, timeline)} now={now} label="Every plan's steps" />
          {!tl.ok && tl.error !== "not found" && <PartFailed what="When each step was accepted, from the swarm's timeline," error={tl.error} style={{ marginTop: 12 }} />}
        </div>
      </div>

      <div className="section-title" style={{ marginTop: 28 }}>
        <h2 style={{ fontSize: 18 }}>Each plan</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          those with steps left first, then the most recently active
        </span>
      </div>
      <ul className={s.cards}>
        {carded.map((p) => (
          <PlanCard key={p.root.id} d={d} p={p} tl={timeline} members={members} now={now} />
        ))}
      </ul>
      {rest.length > 0 && (
        <details className={s.more}>
          <summary>{plural(rest.length, "more plan")}</summary>
          <ul className={s.rows}>
            {rest.map((p) => (
              <li key={p.root.id}>
                <IntentLink href={planPath(d, p.root.id)}>
                  <span>{clip(p.root.title, 140)}</span>
                  <StatusBar counts={p.counts} />
                  <b>{pctOf(p.counts)}%</b>
                </IntentLink>
              </li>
            ))}
          </ul>
        </details>
      )}
      {!tl.ok && tl.error === "not found" && (
        <p className="faint" style={{ fontSize: 13, marginTop: 14 }}>
          The index serving this page doesn&apos;t give the swarm&apos;s timeline, so the charts follow each task&apos;s own
          times: when it was created, submitted and accepted.
        </p>
      )}
    </section>
  );
}
