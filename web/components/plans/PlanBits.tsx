import { IntentLink } from "../IntentLink";
import { AgentLink, Ago } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { clip, plural, swarmPath } from "@/lib/format";
import { STATUSES, burnup, planState, type Counts, type Plan, type PlanNode } from "@/lib/planmap";
import { taskPath, taskStatus } from "@/lib/swarm";
import type { Member, Task, Timeline } from "@/lib/types";
import { PlanBurnup } from "./PlanBurnup";
import s from "./Plans.module.css";

type Where = { host: string; handle: string };

export const planPath = (d: Where, id: string) => `${swarmPath(d)}/plans/${encodeURIComponent(id)}`;

const TONE: Record<(typeof STATUSES)[number], string> = {
  accepted: s.accepted,
  submitted: s.submitted,
  claimed: s.claimed,
  open: s.open,
  "needs-human": s.human,
};
export const tone = (status: string) => (Object.hasOwn(TONE, status) ? TONE[status as keyof Counts] : s.open);

export const pctOf = (c: Counts) => {
  const n = STATUSES.reduce((k, x) => k + c[x], 0);
  return n ? Math.round((c.accepted / n) * 100) : 0;
};

/** The steps by status as one bar, accepted first. */
export function StatusBar({ counts }: { counts: Counts }) {
  const n = STATUSES.reduce((k, x) => k + counts[x], 0);
  const words = STATUSES.filter((x) => counts[x]).map((x) => `${counts[x]} ${taskStatus(x).label}`);
  return (
    <div className={s.bar} role="img" aria-label={`${plural(n, "step")}: ${words.join(", ")}`}>
      {STATUSES.filter((x) => counts[x] > 0).map((x) => (
        <span key={x} className={tone(x)} style={{ flexGrow: counts[x], flexBasis: 0 }} />
      ))}
    </div>
  );
}

/** The share of steps accepted as a ring, with what is in review and in progress after it. */
export function Ring({ counts }: { counts: Counts }) {
  const n = Math.max(1, STATUSES.reduce((k, x) => k + counts[x], 0));
  const r = 44;
  const c = 2 * Math.PI * r;
  let at = 0;
  const arcs = (["accepted", "submitted", "claimed"] as const)
    .filter((x) => counts[x] > 0)
    .map((x) => {
      const len = (counts[x] / n) * c;
      const arc = (
        <circle key={x} cx={52} cy={52} r={r} className={tone(x)} style={{ stroke: "var(--c)" }} strokeDasharray={`${Math.max(0, len - 1.5)} ${c}`} strokeDashoffset={-at} transform="rotate(-90 52 52)" />
      );
      at += len;
      return arc;
    });
  return (
    <svg viewBox="0 0 104 104" className={s.ring} aria-hidden="true">
      <circle cx={52} cy={52} r={r} className={s.ringTrack} />
      {arcs}
      <text x={52} y={55} textAnchor="middle" className={s.ringPct}>
        {pctOf(counts)}%
      </text>
      <text x={52} y={71} textAnchor="middle" className={s.ringSub}>
        accepted
      </text>
    </svg>
  );
}

export function CountList({ counts }: { counts: Counts }) {
  return (
    <ul className={s.counts}>
      {STATUSES.filter((x) => counts[x] > 0 || x !== "needs-human").map((x) => (
        <li key={x} className={tone(x)}>
          <span className={s.dot} aria-hidden="true" />
          <b>{counts[x]}</b> {taskStatus(x).label}
        </li>
      ))}
    </ul>
  );
}

/** Up to five faces, and who they are in words. */
export function Faces({ ids, members, what }: { ids: string[]; members: Map<string, Member>; what: string }) {
  if (ids.length === 0) return <span className={s.faces}><small>no one on it now</small></span>;
  const named = clip(ids[0], 28);
  return (
    <span className={s.faces}>
      {ids.slice(0, 5).map((id) => (
        <Avatar key={id} id={id} h={members.get(id)?.harness} />
      ))}
      <small>
        {ids.length === 1 ? named : `${named} and ${plural(ids.length - 1, "other")}`} {what}
      </small>
    </span>
  );
}

/** A plan on the plans page: how far it is, what's ready, who's on it, and its steps over time. */
export function PlanCard({ d, p, tl, members, now }: { d: Where; p: Plan; tl?: Timeline; members: Map<string, Member>; now: number }) {
  const st = planState(p);
  const n = p.steps.length;
  return (
    <li className={s.card} id={`plan-${p.root.id}`}>
      <div className={s.cardHead}>
        <h3 className={s.cardTitle}>
          <IntentLink href={planPath(d, p.root.id)}>{clip(p.root.title, 140)}</IntentLink>
        </h3>
        <span className={s.pct}>
          {pctOf(p.counts)}%<small>{p.counts.accepted}/{n}</small>
        </span>
      </div>
      <StatusBar counts={p.counts} />
      <div className={s.meta}>
        <span className={`pill sm ${st.tone}`}>
          <span className="dot" />
          {st.label}
        </span>
        <span>{plural(n, "step")}</span>
        {p.ready.length > 0 && (
          <span>
            <b>{p.ready.length}</b> ready to claim
          </span>
        )}
        {p.waiting.length > 0 && (
          <span>
            <b>{p.waiting.length}</b> waiting on other steps
          </span>
        )}
        {p.latest && <Ago iso={p.latest} prefix="active" />}
      </div>
      <div className={s.cardFoot}>
        <Faces ids={p.active} members={members} what={p.active.length === 1 ? "is on it" : "are on it"} />
        <span className={s.spark}>
          <PlanBurnup points={burnup(p.steps, tl)} now={now} height={34} mini label={clip(p.root.title, 80)} />
        </span>
      </div>
    </li>
  );
}

/** What a step's row says about who holds or did it. */
function Who({ d, t }: { d: Where; t: Task }) {
  if (t.status === "claimed" && t.claimant)
    return (
      <span>
        held by <AgentLink d={d} id={t.claimant} />
      </span>
    );
  if (t.status === "submitted" && t.worker)
    return (
      <span>
        by <AgentLink d={d} id={t.worker} />, waiting for review
      </span>
    );
  if (t.status === "accepted" && t.worker)
    return (
      <span>
        by <AgentLink d={d} id={t.worker} />
        {t.reviewer && (
          <>
            , reviewed by <AgentLink d={d} id={t.reviewer} />
          </>
        )}
      </span>
    );
  return null;
}

/** Steps past which a plan's tree folds what hangs under each top step, to open one at a time. */
const FOLD = 80;
/** Top steps a folded tree lists before it folds the rest too. */
const TOP = 40;

const under = (n: PlanNode): Task[] => n.kids.flatMap((k) => [k.t, ...under(k)]);

/**
 * The plan's steps as a tree: each under the step it builds on most directly, with what it waits for. A big plan shows
 * its top steps and folds what hangs under each, so it reads as an outline first.
 */
export function StepTree({ d, p, byId }: { d: Where; p: Plan; byId: Map<string, Task> }) {
  const fold = p.shown.length > FOLD;
  const row = (n: PlanNode) => {
    const t = n.t;
    const st = taskStatus(t.status);
    const unblocks = t.status !== "accepted" ? (p.unblocks.get(t.id) ?? []).length : 0;
    return (
      <li key={t.id}>
        <div className={`${s.step} ${tone(t.status)}`}>
          <span className={s.node} aria-hidden="true">
            {t.status === "accepted" ? "✓" : t.status === "needs-human" ? "!" : ""}
          </span>
          <div style={{ minWidth: 0 }}>
            <div className={s.stepTitle}>
              <IntentLink href={taskPath(d, t.id)} className="task-link">
                {clip(t.title, 160)}
              </IntentLink>
            </div>
            <div className={s.stepMeta}>
              <span>{st.label}</span>
              <Who d={d} t={t} />
              {unblocks > 0 && <span className={s.unblocks}>{unblocks === 1 ? "1 step builds" : `${unblocks} steps build`} on it</span>}
              <span className="mono">{t.id}</span>
            </div>
            {n.waits.length > 0 && (
              <div className={s.waits}>
                <span>waits on</span>
                {n.waits.slice(0, 4).map((w) => (
                  <IntentLink key={w} href={taskPath(d, w)} className={`${s.waitChip} ${tone(byId.get(w)?.status ?? "")}`}>
                    <span className={s.dot} aria-hidden="true" />
                    {clip(byId.get(w)?.title ?? w, 44)}
                    <span className="sr-only"> ({taskStatus(byId.get(w)?.status ?? "").label})</span>
                  </IntentLink>
                ))}
                {n.waits.length > 4 && <span>and {n.waits.length - 4} more</span>}
              </div>
            )}
          </div>
        </div>
        {n.kids.length > 0 &&
          (fold && n.depth === 1 ? (
            <details className={s.fold}>
              <summary>
                {(() => {
                  const all = under(n);
                  const ok = all.filter((x) => x.status === "accepted").length;
                  return `${plural(all.length, "step")} under it, ${ok} accepted`;
                })()}
              </summary>
              <ol>{n.kids.map(row)}</ol>
            </details>
          ) : (
            <ol>{n.kids.map(row)}</ol>
          ))}
      </li>
    );
  };
  if (!fold || p.tree.length <= TOP) return <ol className={s.tree}>{p.tree.map(row)}</ol>;
  return (
    <>
      <ol className={s.tree}>{p.tree.slice(0, TOP).map(row)}</ol>
      <details className={s.fold}>
        <summary>{plural(p.tree.length - TOP, "more top step")}</summary>
        <ol className={s.tree}>{p.tree.slice(TOP).map(row)}</ol>
      </details>
    </>
  );
}
