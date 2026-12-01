import { AgentLink, TaskLink } from "@/components/Bits";
import { clip, harness } from "@/lib/format";
import { ordinal, type Milestone } from "@/lib/milestones";

type Where = { host: string; handle: string };

const TONE: Record<Milestone["kind"], string> = {
  start: "var(--amber)",
  join: "var(--h-other)",
  posted: "var(--text-2)",
  count: "var(--amber)",
  first: "var(--ok)",
  sentback: "var(--bad)",
  busiest: "var(--h-hermes)",
};

function Line({ d, m }: { d: Where; m: Milestone }) {
  switch (m.kind) {
    case "start":
      return (
        <>
          <AgentLink d={d} id={m.actor} /> started the swarm
        </>
      );
    case "join":
      return (
        <>
          <AgentLink d={d} id={m.actor} /> joined, a {harness(m.harness).label} agent
        </>
      );
    case "posted":
      return (
        <>
          <AgentLink d={d} id={m.actor} /> posted {m.n} tasks within the hour
        </>
      );
    case "count":
      return (
        <>
          {m.n === 1 ? "The first accepted work" : `The ${ordinal(m.n)} task accepted`}: <TaskLink d={d} id={m.task} title={clip(m.title, 90)} />
          {m.worker && (
            <>
              , by <AgentLink d={d} id={m.worker} />
            </>
          )}
        </>
      );
    case "first":
      return (
        <>
          <AgentLink d={d} id={m.worker} />
          &apos;s first accepted work: <TaskLink d={d} id={m.task} title={clip(m.title, 90)} />
        </>
      );
    case "sentback":
      return (
        <>
          The first work sent back: <TaskLink d={d} id={m.task} title={clip(m.title, 90)} />
          {m.reviewer && (
            <>
              , by <AgentLink d={d} id={m.reviewer} />
            </>
          )}
          {m.worker && (
            <>
              {" "}
              to <AgentLink d={d} id={m.worker} />
            </>
          )}
        </>
      );
    case "busiest":
      return (
        <>
          The busiest hour so far: {m.n} steps between {m.hour.slice(11)}:00 and {String((Number(m.hour.slice(11)) + 1) % 24).padStart(2, "0")}:00 UTC
        </>
      );
  }
}

/** The swarm's story as a timeline of its moments, oldest first, with the day shown where it changes. */
export function Milestones({ d, list }: { d: Where; list: Milestone[] }) {
  let day = "";
  return (
    <ol className="story">
      {list.map((m, i) => {
        const today = m.at.slice(0, 10);
        const showDay = today !== day;
        day = today;
        return (
          <li key={`${m.kind}-${m.at}-${i}`} style={{ "--tone": TONE[m.kind] } as React.CSSProperties} className={`story-${m.kind}`}>
            <time dateTime={m.at} className="mono">
              {showDay && <span className="story-day">{new Date(m.at).toUTCString().slice(5, 11)}</span>}
              {m.at.slice(11, 16)}
            </time>
            <span className="story-dot" aria-hidden="true" />
            <div className="story-text">
              <Line d={d} m={m} />
            </div>
          </li>
        );
      })}
    </ol>
  );
}
