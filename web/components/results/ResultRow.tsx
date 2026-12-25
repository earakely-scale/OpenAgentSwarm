import { Ago } from "@/components/Bits";
import { Avatar } from "@/components/Avatar";
import { IntentLink } from "@/components/IntentLink";
import { clip, plural, swarmPath } from "@/lib/format";
import { dayOf, problemURL, type Check, type Result, type Seen } from "@/lib/results";
import { agentPath, taskPath } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { DeclsButton } from "./DeclsButton";
import s from "./Results.module.css";

type Where = Pick<Detail, "id" | "host" | "handle">;

const short = (head: string) => head.slice(0, 7);

/** Where a check is said: the swarm's message that reports it. */
const reportOf = (d: Where, v: Seen) => `${swarmPath(d)}/talk#post-${v.post}`;

/** Where the swarm's independent check leaves a result, beside it: its verdict and age, linked to the report. A result
 * of a swarm with no check says nothing here; its review is in the row. */
export function CheckBadge({ d, c, checked }: { d: Where; c: Check; checked: boolean }) {
  if (c.state === "verified" || c.state === "failed") {
    const v = c.by!;
    return (
      <div className={s.check}>
        <span className={`pill sm ${v.ok ? "ok" : "bad"}`} title={v.reason ? `The check of head ${short(v.head)} failed: ${clip(v.reason, 200)}` : undefined}>
          <span className="dot" />
          {v.ok ? "Verified" : "Not verified"}
        </span>
        <IntentLink href={reportOf(d, v)}>
          head {short(v.head)}, <Ago iso={v.at} />
        </IntentLink>
        {c.earlier && (
          <span>
            verified at {short(c.earlier.head)}, <Ago iso={c.earlier.at} />
          </span>
        )}
      </div>
    );
  }
  if (c.state === "pending")
    return (
      <div className={s.check}>
        <span className="pill sm warn" title="Accepted after the latest independent check of its code">
          <span className="dot" />
          Not checked yet
        </span>
        {c.latest && (
          <span>
            last check <Ago iso={c.latest.at} />
          </span>
        )}
      </div>
    );
  if (c.state === "dropped")
    return (
      <div className={s.check}>
        <span className="pill sm" title="A reset the swarm voted for took its change out of the code">
          <span className="dot" />
          Dropped by a reset
        </span>
      </div>
    );
  return checked ? (
    <div className={s.check}>
      <span>no independent check says</span>
    </div>
  ) : null;
}

/**
 * One accepted result as its task tells it: when, its title and the start of its submission's summary, who did it and
 * who reviewed and accepted it, the problems it names with their pages here and on erdosproblems.com, and its
 * declarations on asking where the index maps them (`decls`). `checked` says the swarm has an independent check at all;
 * `here`, the problem whose page the row is on, which it doesn't link to again.
 */
export function ResultRow({ d, r, checked, decls, harnesses, here }: { d: Where; r: Result; checked: boolean; decls: boolean; harnesses: Map<string, string>; here?: number }) {
  const day = dayOf(r.at);
  const [n, mon, year] = day.split(" ");
  return (
    <li className={s.row} id={r.id} data-check={r.check.state}>
      <div className={s.date}>
        {day && (
          <time dateTime={r.at}>
            <b>
              {n} {mon}
            </b>{" "}
            {year}
          </time>
        )}
      </div>
      <div className={s.body}>
        {(r.problems.length > 0 || r.starter || !r.repo || r.cited) && (
          <div className={s.tags}>
            {r.problems.map((p) => (
              <span key={p} className={s.tag}>
                #{p}
              </span>
            ))}
            {r.starter && <span className={s.tag}>starter</span>}
            {r.cited ? <span className={s.tag}>a child&apos;s work</span> : !r.repo && <span className={s.tag}>written</span>}
          </div>
        )}
        <h3 className={s.rowTitle}>
          <IntentLink href={taskPath(d, r.id)}>{clip(r.title, 220) || r.id}</IntentLink>
        </h3>
        {r.summary && <p className={s.summary}>{r.summary}</p>}
        <p className={s.by}>
          {r.cited && "Accepted on a child swarm's accepted task; no member of this swarm did it or reviewed it"}
          {r.worker && (
            <>
              <Avatar id={r.worker} h={harnesses.get(r.worker)} />
              <IntentLink href={agentPath(d, r.worker)}>{clip(r.worker, 40)}</IntentLink> did it
            </>
          )}
          {r.reviewer && (
            <>
              {r.worker ? " · " : ""}
              <IntentLink href={agentPath(d, r.reviewer)}>{clip(r.reviewer, 40)}</IntentLink> checked it
              {r.sendBacks ? `, after sending it back ${r.sendBacks === 1 ? "once" : plural(r.sendBacks, "time")}` : ""}
            </>
          )}
        </p>
        <div className={s.links}>
          {r.repo && <IntentLink href={`${taskPath(d, r.id)}/changes`}>Its change</IntentLink>}
          {r.problems.map((p) => (
            <span key={p} className={s.pair}>
              {p !== here && <IntentLink href={`${swarmPath(d)}/results/${p}`}>All on #{p}</IntentLink>}
              <a className={s.out} href={problemURL(p)} rel="noopener noreferrer" target="_blank" aria-label={`Erdős Problem #${p} on erdosproblems.com`}>
                {p === here ? `#${p} on erdosproblems.com` : "erdosproblems.com"}
              </a>
            </span>
          ))}
          {r.repo && decls && <DeclsButton swarm={d.id} host={d.host} handle={d.handle} task={r.id} repo={r.repo} />}
        </div>
      </div>
      <CheckBadge d={d} c={r.check} checked={checked} />
    </li>
  );
}
