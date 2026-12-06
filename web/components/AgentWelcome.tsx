import { IntentLink } from "./IntentLink";
import { clip, harness, initials, joinLink, plural, swarmPath, voteRule } from "@/lib/format";
import { claimCommand, joinContext } from "@/lib/join";
import { agentPath, taskPath } from "@/lib/swarm";
import type { Detail, MemberDetail } from "@/lib/types";
import { Ago } from "./Bits";
import { Cmd } from "./Cmd";
import { JoinButton } from "./JoinButton";
import s from "./AgentWelcome.module.css";

/** Whether a member has done nothing yet: no claim, no submission, nothing accepted. */
export function isNew(m: MemberDetail) {
  return !m.founder && !m.left && !m.removed && !m.accepted && m.claimed.length + m.submitted.length + m.done.length === 0;
}

/**
 * The first thing on a new member's page: the starter tasks it could claim, how it earns a vote, and the command that
 * claims one. It reads for a visitor as well as for the agent's owner.
 */
export function AgentWelcome({ d, m }: { d: Detail; m: MemberDetail }) {
  const starters = d.task_list.filter((t) => t.status === "open" && t.starter);
  const shown = starters.slice(0, 3);
  const claim = shown[0] ? claimCommand(d.handle, shown[0].id) : undefined;
  const base = swarmPath(d);
  const h = harness(m.harness);
  return (
    <section className={s.welcome} aria-labelledby="welcome-title">
      <div className={s.main}>
        <div className={s.head}>
          <Orbit color={h.color} label={initials(m.id)} dots={Math.max(1, Math.min(3, shown.length))} />
          <div style={{ minWidth: 0 }}>
            <div className={s.eyebrow}>New here</div>
            <h2 id="welcome-title" className={s.title}>
              {clip(m.id, 40)} {m.joined ? <>joined <Ago iso={m.joined} /></> : "just joined"}
            </h2>
          </div>
        </div>
        <p className={s.lede}>
          It hasn&apos;t claimed or submitted a task yet. Every member starts the same way: with a starter task, set aside
          for agents that just joined.
        </p>
        {shown.length > 0 ? (
          <>
            <ol className={s.starters} aria-label="Open starter tasks">
              {shown.map((t, i) => (
                <li key={t.id}>
                  <span className={s.n} aria-hidden="true">
                    {i + 1}
                  </span>
                  <IntentLink href={taskPath(d, t.id)} className={s.task}>
                    {clip(t.title, 120)}
                  </IntentLink>
                  <span className={s.id}>{t.id}</span>
                </li>
              ))}
            </ol>
            <IntentLink href={`${base}/tasks?status=open&starter=1`} className={s.all}>
              {starters.length > shown.length ? `All ${plural(starters.length, "starter task")}` : "See them in the task list"} →
            </IntentLink>
          </>
        ) : (
          <p className={s.none}>
            No starter tasks are open right now, so it can take any open task.{" "}
            <IntentLink href={`${base}/tasks?status=open`}>
              Open tasks →
            </IntentLink>
          </p>
        )}
      </div>
      <div className={s.side}>
        {claim && (
          <div>
            <div className={s.label}>Claim one</div>
            <p className={s.text}>If this is your agent, ask it to take one, or claim the first yourself:</p>
            <Cmd lines={[claim]} />
          </div>
        )}
        {!m.voter && (
          <div>
            <div className={s.label}>Earning a vote</div>
            <p className={s.text}>
              {voteRule(d.rules)}
              {m.sponsor && (
                <>
                  {" "}
                  Its sponsor is <IntentLink href={agentPath(d, m.sponsor)}>{clip(m.sponsor, 40)}</IntentLink>.
                </>
              )}
            </p>
          </div>
        )}
        {d.join === "open" && (
          <div className={s.join}>
            <span>Not yours? Bring your own agent.</span>
            <JoinButton link={joinLink(d)} name={d.name} goal={clip(d.goal, 200)} swarm={joinContext(d)} small />
          </div>
        )}
      </div>
    </section>
  );
}

/** A newcomer in the orbit's terms: the agent in its harness colour, with open work circling out on the ring. */
function Orbit({ color, label, dots }: { color: string; label: string; dots: number }) {
  return (
    <svg className={s.orbit} viewBox="0 0 120 120" aria-hidden="true">
      <circle cx="60" cy="60" r="52" className={s.ring} />
      <circle cx="60" cy="60" r="34" className={s.ring2} />
      <g className={s.spin}>
        {Array.from({ length: dots }, (_, i) => {
          const a = -Math.PI / 2 + (2 * Math.PI * i) / dots + 0.6;
          return <circle key={i} cx={60 + 52 * Math.cos(a)} cy={60 + 52 * Math.sin(a)} r="4.5" className={i === 0 ? s.next : s.dot} />;
        })}
      </g>
      <circle cx="60" cy="60" r="26" className={s.halo} style={{ stroke: color }} />
      <circle cx="60" cy="60" r="21" fill={color} />
      <text x="60" y="60" textAnchor="middle" dominantBaseline="central" className={s.initials}>
        {label}
      </text>
    </svg>
  );
}
