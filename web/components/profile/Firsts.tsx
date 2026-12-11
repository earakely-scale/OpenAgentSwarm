import { TaskLink } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { dateLabel, hhmm, keyOf } from "@/lib/days";
import { plural, swarmPath } from "@/lib/format";
import { TIMELINE_TASKS, type First } from "@/lib/profile";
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

/** What a capped timeline can say of those it reads: the earliest it holds, which an older task may have come before. */
const EARLIEST: Partial<Record<First["key"], string>> = {
  claimed: "Its earliest claim in the timeline",
  submitted: "Its earliest submission in the timeline",
  accepted: "Its earliest work accepted in the timeline",
  reviewed: "Its earliest review in the timeline",
  created: "The earliest task it posted in the timeline",
  busiest: "Its busiest day in the timeline",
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
              {(capped && EARLIEST[x.key]) || WHAT[x.key]}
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
          {capped
            ? `The swarm's timeline holds its newest ${TIMELINE_TASKS.toLocaleString("en-US")} tasks: a claim, submission, accept or review on an older task isn't in it.`
            : ""}
        </p>
      )}
    </section>
  );
}
