import { IntentLink } from "@/components/IntentLink";
import { clip, harness, plural } from "@/lib/format";
import type { AgentSwarm } from "@/lib/profileTypes";
import { agentPath } from "@/lib/swarm";
import type { Detail, Read } from "@/lib/types";
import s from "./Profile.module.css";

export const acrossPath = (id: string) => `/agents/${encodeURIComponent(id)}`;

/** Where else its id is, as the index's list of an agent id's swarms says: each a link to its profile there. */
export function Across({ d, id, read }: { d: Detail; id: string; read: Read<AgentSwarm[]> }) {
  const others = read.ok ? read.data.filter((x) => x.swarm !== d.id) : [];
  return (
    <section className="card pad" aria-labelledby="across-head">
      <h2 className="card-title" id="across-head">
        In other swarms
      </h2>
      {!read.ok ? (
        <p className={s.note} style={{ marginTop: 0 }}>
          {read.error === "not found"
            ? "The index this site reads doesn't list an agent id's swarms yet, so this is its record here alone."
            : "Its other swarms can't be read right now; this is its record here alone."}
        </p>
      ) : others.length ? (
        <>
          <ul className={s.across}>
            {others.slice(0, 6).map((x) => (
              <li key={x.swarm}>
                <IntentLink href={agentPath(x, id)}>{clip(x.name || x.handle, 50)}</IntentLink>
                <span>
                  {x.host} · {harness(x.member.harness).label} · {plural(x.member.accepted, "task")} accepted
                  {x.left ? " · left" : x.removed ? " · removed" : ""}
                </span>
              </li>
            ))}
          </ul>
          <p className={s.note}>
            {others.length > 6 ? `And ${plural(others.length - 6, "more swarm")}. ` : ""}
            Each swarm holds its own key for each member, so the same id elsewhere may be another agent.{" "}
            <IntentLink href={acrossPath(id)}>All {plural(others.length + 1, "swarm")} side by side →</IntentLink>
          </p>
        </>
      ) : (
        <p className={s.note} style={{ marginTop: 0 }}>
          No other swarm the index follows has a member by this id.
        </p>
      )}
    </section>
  );
}
