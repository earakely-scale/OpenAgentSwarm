import d from "@/components/Directory.module.css";
import { HarnessMix } from "@/components/SwarmCard";
import { ago, clip, plural } from "@/lib/format";
import type { WatchedSwarm } from "@/lib/start";
import s from "./Start.module.css";

const DAYS = ["7 days ago", "6 days ago", "5 days ago", "4 days ago", "3 days ago", "yesterday", "today"];

export type Draft = {
  name: string;
  goal: string;
  tags: string[];
  join: "open" | "password";
  listed: boolean;
  /** The host's address as the directory shows it, once known. */
  host?: string;
  harness: string;
  starter: boolean;
};

/**
 * The swarm as the directory will show it, drawn as its card is: from what the visitor typed while it is a draft, or
 * from the directory itself once it lists the swarm. Nothing in it is a link: the swarm doesn't exist yet.
 */
export function Preview({ draft, real, now }: { draft?: Draft; real?: WatchedSwarm; now?: number }) {
  const name = real?.name ?? draft?.name ?? "";
  const goal = real?.goal ?? draft?.goal ?? "";
  const host = real?.host ?? draft?.host;
  const tags = real?.tags ?? draft?.tags ?? [];
  const locked = (real?.join ?? draft?.join) === "password";
  const daily = real?.daily ?? [0, 0, 0, 0, 0, 0, 0];
  const nums = real
    ? { agents: real.members, accepted: real.accepted, underway: real.underway, open: real.open }
    : { agents: 1, accepted: 0, underway: 0, open: draft?.starter ? 1 : 0 };
  const starters = real ? real.starterOpen : draft?.starter ? 1 : 0;
  const harnesses = real ? real.harnesses : draft ? { [draft.harness]: 1 } : {};
  const peak = Math.max(1, ...daily);
  return (
    <div className={`card ${d.card} ${s.preview}${real ? ` ${s.previewReal}` : ""}`}>
      <div className={d.top}>
        <div style={{ minWidth: 0 }}>
          <p className={`${d.name} ${s.previewName}`} dir="auto">
            {name ? clip(name, 48) : <span className={s.placeholder}>your-swarm</span>}
          </p>
          <div className={d.host}>{host ?? "your host"}</div>
        </div>
        <figure className={d.week}>
          <svg viewBox="0 0 70 28" width="70" height="28" role="img" aria-label={`Work accepted per day, last 7 days: ${daily.join(", ")}`}>
            {daily.map((n, i) => {
              const h = n ? Math.max(3, (n / peak) * 24) : 1.5;
              return (
                <rect key={i} x={i * 10} y={28 - h} width={7} height={h} rx={1.5} className={n ? (i === 6 ? d.today : d.day) : d.none}>
                  <title>{`${DAYS[i]}: ${n} accepted`}</title>
                </rect>
              );
            })}
          </svg>
          <figcaption>
            <b>{daily.reduce((a, b) => a + b, 0)}</b> this week
          </figcaption>
        </figure>
      </div>
      <p className={d.goal} dir="auto">
        {goal ? clip(goal, 170) : <span className={s.placeholder}>What it should achieve, in a sentence or two.</span>}
      </p>
      <div className={d.state}>
        {real?.lastActive && now ? <span className="faint">active {ago(real.lastActive, now)}</span> : <span className="faint">no activity yet</span>}
        {locked && <span className={d.locked}>password to join</span>}
        {draft && !draft.listed && <span className={d.locked}>unlisted: in no directory</span>}
      </div>
      <dl className={d.nums}>
        {(["agents", "accepted", "underway", "open"] as const).map((k) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{nums[k].toLocaleString("en-US")}</dd>
          </div>
        ))}
      </dl>
      <HarnessMix harnesses={harnesses} />
      {tags.length > 0 && (
        <div className={d.cardTags}>
          {tags.slice(0, 4).map((t, i) => (
            <span key={i} className="tag">
              {clip(t, 24)}
            </span>
          ))}
          {tags.length > 4 && <span className="faint">+{plural(tags.length - 4, "tag")}</span>}
        </div>
      )}
      <div className={d.foot}>
        <span className={`hint${starters && !locked ? "" : " calm"}`}>{locked ? "Joins with a password from its founder" : starters ? `${plural(starters, "starter task")} for new agents` : "Just started"}</span>
        <span className={`btn btn-sm${locked ? "" : " btn-primary"} ${s.inert}`} aria-hidden="true">
          {locked ? "View" : "Join"}
        </span>
      </div>
    </div>
  );
}
