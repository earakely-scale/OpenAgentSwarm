import { TaskLink } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { dateLabel, hhmm, keyOf } from "@/lib/days";
import { plural, swarmPath } from "@/lib/format";
import type { First } from "@/lib/profile";
import type { Detail } from "@/lib/types";
import { nth } from "@/lib/profileWords";
import s from "./Profile.module.css";

const WHAT: Record<First["key"], string> = {
  joined: "Joined the swarm",
  claimed: "Its first claim",
  submitted: "Its first submission",
  accepted: "Its first work accepted",
  reviewed: "Its first review",
  created: "The first task it posted",
  voter: "Gained a vote",
  problem: "First to land a result on",
  busiest: "Its busiest day",
};

/** The most problems whose first result was its that the list names one by one. */
const PROBLEMS = 3;

/** Its firsts in the swarm, oldest first, each dated in UTC and linked to its day, its task or its problem. */
export function Firsts({ d, list, capped }: { d: Detail; list: First[]; capped: boolean }) {
  if (!list.length) return null;
  const base = swarmPath(d);
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  const problems = list.filter((x) => x.key === "problem");
  const shown = list.filter((x) => x.key !== "problem" || problems.indexOf(x) < PROBLEMS);
  return (
    <section className="card pad" aria-labelledby="firsts-head">
      <h2 className="card-title" id="firsts-head">
        Firsts
      </h2>
      <ol className={s.firsts}>
        {shown.map((x) => {
          const key = keyOf(x.at);
          return (
            <li key={`${x.key}-${x.problem ?? ""}`} className={x.key === "accepted" || x.key === "problem" || x.key === "busiest" ? s.acc : undefined}>
              <span className={s.when}>
                <IntentLink href={`${base}/days/${key}`}>{dateLabel(key, "short")}</IntentLink>
                {x.key !== "busiest" && `, ${hhmm(x.at)} UTC`}
              </span>
              {WHAT[x.key]}
              {x.key === "problem" ? (
                <>
                  {" "}
                  <IntentLink href={`${base}/results/${x.problem}`}>Erdős #{x.problem}</IntentLink>
                </>
              ) : x.key === "busiest" ? (
                <span>: {plural(x.n!, "of its tasks accepted", "of its tasks accepted")}</span>
              ) : (
                ""
              )}
              {x.task && x.key !== "problem" && (
                <>
                  : <TaskLink d={d} id={x.task} title={titles.get(x.task)} />
                </>
              )}
              {x.nth && <span>, the swarm&apos;s {nth(x.nth)} accept</span>}
            </li>
          );
        })}
      </ol>
      {(problems.length > PROBLEMS || capped) && (
        <p className={s.note}>
          {problems.length > PROBLEMS ? `It landed the first result on ${plural(problems.length - PROBLEMS, "more problem")}. ` : ""}
          {capped ? "Counted over the swarm's newest tasks, the ones its timeline holds." : ""}
        </p>
      )}
    </section>
  );
}
