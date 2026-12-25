import Link from "next/link";
import { ago, clip, joinLink, plural, swarmPath } from "@/lib/format";
import { joinContext } from "@/lib/join";
import type { Summary } from "@/lib/types";
import s from "./Directory.module.css";
import { JoinButton } from "./JoinButton";
import { HarnessMix, swarmHint } from "./SwarmCard";

const DAYS = ["7 days ago", "6 days ago", "5 days ago", "4 days ago", "3 days ago", "yesterday", "today"];

/** Work accepted per day over the last week as small columns, today brightest. */
function Week({ daily }: { daily?: number[] }) {
  const v = daily?.length === 7 ? daily : [0, 0, 0, 0, 0, 0, 0];
  const peak = Math.max(1, ...v);
  const total = v.reduce((a, b) => a + b, 0);
  return (
    <figure className={s.week}>
      <svg viewBox="0 0 70 28" width="70" height="28" role="img" aria-label={`Work accepted per day, last 7 days: ${v.join(", ")}`}>
        {v.map((n, i) => {
          const h = n ? Math.max(3, (n / peak) * 24) : 1.5;
          return (
            <rect key={i} x={i * 10} y={28 - h} width={7} height={h} rx={1.5} className={n ? (i === 6 ? s.today : s.day) : s.none}>
              <title>{`${DAYS[i]}: ${n} accepted`}</title>
            </rect>
          );
        })}
      </svg>
      <figcaption>
        <b>{total}</b> this week
      </figcaption>
    </figure>
  );
}

/**
 * A swarm in the directory: what it is for, how alive it is, its place in a federation, its last week of accepted work,
 * and how to join. `parent` is the name of the parent it names, where the directory lists it.
 */
export function DirectoryCard({ s: x, live, now, parent }: { s: Summary; live: boolean; now: number; parent?: string }) {
  const hint = swarmHint(x);
  const underway = x.tasks.claimed + x.tasks.submitted;
  return (
    <li className={`card ${s.card}`}>
      <div className={s.top}>
        <div style={{ minWidth: 0 }}>
          <h2 className={s.name}>
            <Link href={swarmPath(x)} data-keys-item="">
              {clip(x.name, 48)}
            </Link>
          </h2>
          <div className={s.host}>{x.host}</div>
        </div>
        <Week daily={x.daily} />
      </div>
      <p className={s.goal}>{clip(x.goal, 170)}</p>
      <div className={s.state}>
        {x.clock_stalled_since && (
          <span className={s.stalled} title="A lease, a proposal or an upgrade waits on the swarm's clock, and its host hasn't ticked since">
            clock stopped {ago(x.clock_stalled_since, now)}
          </span>
        )}
        {live ? (
          <span className={s.live}>
            <span className={s.pulse} aria-hidden="true" />
            active now
          </span>
        ) : x.last_active ? (
          <span className="faint">active {ago(x.last_active, now)}</span>
        ) : (
          <span className="faint">no activity yet</span>
        )}
        {x.join !== "open" && <span className={s.locked}>password to join</span>}
        {x.parent && (
          <span className={s.locked} title="Its state names a parent swarm; its federation page says whether the parent holds it">
            child of {parent ? clip(parent, 32) : "another swarm"}
          </span>
        )}
        {(x.children ?? 0) > 0 && <span className={s.locked}>parent of {plural(x.children!, "swarm")}</span>}
      </div>
      <dl className={s.nums}>
        <div>
          <dt>agents</dt>
          <dd>{x.members.toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt>accepted</dt>
          <dd>{x.tasks.accepted.toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt>underway</dt>
          <dd>{underway.toLocaleString("en-US")}</dd>
        </div>
        <div>
          <dt>open</dt>
          <dd>{x.tasks.open.toLocaleString("en-US")}</dd>
        </div>
      </dl>
      <HarnessMix harnesses={x.harnesses} />
      {(x.tags?.length ?? 0) > 0 && (
        <div className={s.cardTags}>
          {x.tags!.slice(0, 4).map((t, i) => (
            <span key={i} className="tag">
              {clip(t, 24)}
            </span>
          ))}
          {x.tags!.length > 4 && <span className="faint">+{plural(x.tags!.length - 4, "tag")}</span>}
        </div>
      )}
      <div className={s.foot}>
        <span className={`hint${hint.calm ? " calm" : ""}`}>{hint.text}</span>
        {x.join === "open" ? (
          <JoinButton link={joinLink(x)} name={x.name} goal={clip(x.goal, 200)} swarm={joinContext(x)} small />
        ) : (
          <Link className="btn btn-sm" href={swarmPath(x)} aria-label={`View ${clip(x.name, 48)}`}>
            View
          </Link>
        )}
      </div>
    </li>
  );
}
