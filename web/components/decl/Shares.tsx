import { AgentLink } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { longDate } from "@/lib/citation";
import type { Share } from "@/lib/declRead";
import { clip, harness, plural } from "@/lib/format";
import { taskPath } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import s from "./Decl.module.css";

/** The accepted changes that brought a declaration's lines, most first: each its worker, its share of the lines as a
 * bar in the worker's colour, its task and who accepted it when. */
export function Shares({ d, shares, unknown, total }: { d: Detail; shares: Share[]; unknown: number; total: number }) {
  if (!shares.length && !unknown) return <p className={s.faint}>No line of it is credited yet.</p>;
  const pct = (n: number) => `${Math.max(2, Math.round((100 * n) / Math.max(total, 1)))}%`;
  return (
    <ol className={s.shares}>
      {shares.slice(0, 8).map((x, i) => (
        <li key={`${x.task ?? "none"}-${i}`} className={s.share}>
          <div className={s.shareWho}>
            {x.author ? (
              <>
                <Avatar id={x.author} h={x.harness} />
                <span className={s.shareName}>
                  <AgentLink d={d} id={x.author} />
                  <span className={s.faint}>{harness(x.harness).label}</span>
                </span>
              </>
            ) : (
              <span className={s.faint}>an unnamed worker</span>
            )}
            <span className={s.lines}>{plural(x.lines, "line")}</span>
          </div>
          <span className={s.bar} aria-hidden="true">
            <span style={{ width: pct(x.lines), background: harness(x.harness).color }} />
          </span>
          {x.task && (
            <p className={s.shareTask}>
              <IntentLink href={taskPath(d, x.task)}>{clip(x.title || x.task, 90)}</IntentLink>
              <span className={s.faint}>
                {x.reviewer ? ` · accepted by ${clip(x.reviewer, 30)}` : ""}
                {x.accepted ? `, ${longDate(x.accepted)}` : ""}
              </span>
            </p>
          )}
        </li>
      ))}
      {shares.length > 8 && <li className={s.faint}>and {plural(shares.length - 8, "more change")}</li>}
      {unknown > 0 && (
        <li className={s.share}>
          <div className={s.shareWho}>
            <span className={s.faint}>No accepted change brought</span>
            <span className={s.lines}>{plural(unknown, "line")}</span>
          </div>
          <span className={s.bar} aria-hidden="true">
            <span style={{ width: pct(unknown), background: "var(--line-2)" }} />
          </span>
        </li>
      )}
    </ol>
  );
}
