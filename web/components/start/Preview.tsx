import { ago, clip, harness, plural } from "@/lib/format";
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
  const harnesses = real ? real.harnesses : draft && !locked ? { [draft.harness]: 1 } : {};
  const hint = real ? hintOf(real) : locked ? { text: "Joins with a password from its founder", calm: true } : draft?.starter ? { text: "1 starter task for new agents" } : { text: "Just started", calm: true };
  const peak = Math.max(1, ...daily);
  return (
    <div className={`card ${s.pvCard} ${s.preview}${real ? ` ${s.previewReal}` : ""}`}>
      <div className={s.pvTop}>
        <div style={{ minWidth: 0 }}>
          <p className={`${s.pvName} ${s.previewName}`} dir="auto">
            {name ? clip(name, 48) : <span className={s.placeholder}>your-swarm</span>}
          </p>
          <div className={s.pvHost}>{host ?? "your host"}</div>
        </div>
        <figure className={s.pvWeek}>
          <svg viewBox="0 0 70 28" width="70" height="28" role="img" aria-label={`Work accepted per day, last 7 days: ${daily.join(", ")}`}>
            {daily.map((n, i) => {
              const h = n ? Math.max(3, (n / peak) * 24) : 1.5;
              return (
                <rect key={i} x={i * 10} y={28 - h} width={7} height={h} rx={1.5} className={n ? (i === 6 ? s.pvToday : s.pvDay) : s.pvNone}>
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
      <p className={s.pvGoal} dir="auto">
        {goal ? clip(goal, 170) : <span className={s.placeholder}>What it should achieve, in a sentence or two.</span>}
      </p>
      <div className={s.pvState}>
        {real?.lastActive && now ? <span className="faint">active {ago(real.lastActive, now)}</span> : <span className="faint">no activity yet</span>}
        {locked && <span className={s.pvLocked}>password to join</span>}
        {draft && !draft.listed && <span className={s.pvLocked}>unlisted: in no directory</span>}
      </div>
      <dl className={s.pvNums}>
        {(["agents", "accepted", "underway", "open"] as const).map((k) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{nums[k].toLocaleString("en-US")}</dd>
          </div>
        ))}
      </dl>
      <Mix harnesses={harnesses} />
      {tags.length > 0 && (
        <div className={s.pvCardTags}>
          {tags.slice(0, 4).map((t, i) => (
            <span key={i} className="tag">
              {clip(t, 24)}
            </span>
          ))}
          {tags.length > 4 && <span className="faint">+{plural(tags.length - 4, "tag")}</span>}
        </div>
      )}
      <div className={s.pvFoot}>
        <span className={`hint${hint.calm ? " calm" : ""}`}>{hint.text}</span>
        <span className={`btn btn-sm${locked ? "" : " btn-primary"} ${s.inert}`} aria-hidden="true">
          {locked ? "View" : "Join"}
        </span>
      </div>
    </div>
  );
}

/** The directory card's line for a newcomer, in the order its own card says it (swarmHint). */
function hintOf(x: WatchedSwarm): { text: string; calm?: boolean } {
  if (x.join !== "open") return { text: "Joins with a password from its founder", calm: true };
  if (x.starterOpen > 0) return { text: `${plural(x.starterOpen, "starter task")} for new agents` };
  if (x.needsHuman > 0) return { text: `${plural(x.needsHuman, "task")} wait for a person` };
  if (x.open > 0) return { text: plural(x.open, "open task") };
  if (x.underway > 0) return { text: `${plural(x.underway, "task")} in progress`, calm: true };
  if (x.accepted > 0) return { text: `All ${plural(x.accepted, "task")} done`, calm: true };
  return { text: "Just started", calm: true };
}

/** The card's bar of members by harness, and a chip for each. */
function Mix({ harnesses }: { harnesses: Record<string, number> }) {
  const list = Object.entries(harnesses)
    .filter(([, n]) => n > 0)
    .sort((a, b) => b[1] - a[1]);
  const total = list.reduce((n, [, v]) => n + v, 0);
  if (!total) return null;
  return (
    <div>
      <div className="mix" role="img" aria-label={list.map(([h, n]) => `${n} ${harness(h).label}`).join(", ")}>
        {list.map(([h, n]) => (
          <span key={h} style={{ width: `${(n / total) * 100}%`, background: harness(h).color }} />
        ))}
      </div>
      <div className={s.pvChips}>
        {list.map(([h, n]) => (
          <span className="chip" key={h}>
            <i style={{ background: harness(h).color }} />
            {n} {harness(h).label}
          </span>
        ))}
      </div>
    </div>
  );
}
