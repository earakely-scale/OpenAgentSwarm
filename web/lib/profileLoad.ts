import "server-only";
import { cache } from "react";
import { streaks, actsOf, stepsOf } from "./agentstats";
import { aggregate, collabOf, partnersOf } from "./collab";
import { buildDays, keyOf, type Days } from "./days";
import type { HistoryTimeline } from "./history";
import { daysOf, firstsOf, problemsOf, reviewRecord, turnLimitOf, type Day, type First, type Problem, type ReviewRecord, type TurnLimit } from "./profile";
import { readHolds } from "./profileRead";
import type { Holds } from "./profileTypes";
import { readResults } from "./resultsRead";
import type { Results } from "./results";
import type { Detail, MemberDetail, Read } from "./types";

export type Partner = { id: string; h?: string; gotOk: number; gotBack: number; gaveOk: number; gaveBack: number; builds: number; side: number };

export type Profile = {
  holds: Read<Holds>;
  results?: Results;
  problems: { list: Problem[]; other: number };
  rec: ReviewRecord;
  days: Day[];
  /** The swarm's days, which the record's firsts and days are counted from; undefined without a timeline. */
  swarmDays?: Days;
  /** The first day a capped timeline reaches, its oldest task's first step; undefined when it holds every task. */
  reach?: string;
  firsts: First[];
  turn: TurnLimit;
  partners: Partner[];
  run: ReturnType<typeof streaks>;
  /** Its place among the members by work accepted, and how many have any. */
  rank: number;
  ranked: number;
};

/** An agent's record for its profile, read once for a request's page and pictures; `own` says its own page was read. */
export const loadProfile = cache(async (d: Detail, m: MemberDetail, tl: HistoryTimeline | undefined, now: number, own = true): Promise<Profile> => {
  const [holds, read] = await Promise.all([readHolds(d, m.id), d.task_list.some((t) => t.status === "accepted") ? readResults(d) : undefined]);
  const swarmDays = tl
    ? buildDays({ name: d.name, tl, tasks: d.task_list, members: d.member_list, proposals: d.proposals, history: d.history, started: d.charter?.started, now })
    : undefined;
  const days = swarmDays ? daysOf(swarmDays, m.id, m.joined) : [];
  const results = read?.r;
  const steps = stepsOf(d, tl);
  const c = collabOf(d, tl);
  const me = c.nodes.findIndex((x) => x.id === m.id);
  const partners =
    me < 0
      ? []
      : partnersOf(aggregate(c), me).map((p) => ({
          id: c.nodes[p.i].id,
          h: c.nodes[p.i].h,
          gotOk: p.got[0],
          gotBack: p.got[1],
          gaveOk: p.given[0],
          gaveBack: p.given[1],
          builds: p.buildsOn + p.builtOnBy,
          side: p.side,
        }));
  const ranked = d.member_list.filter((x) => x.accepted > 0);
  return {
    holds,
    results,
    problems: results ? problemsOf(results, m.id) : { list: [], other: 0 },
    rec: reviewRecord(d, m, tl, own),
    days,
    swarmDays,
    ...(tl?.capped && swarmDays?.steps.length ? { reach: keyOf(swarmDays.steps[0].at) } : {}),
    firsts: firstsOf(d, m, tl, swarmDays, results, days),
    turn: turnLimitOf(m),
    partners,
    run: streaks(
      actsOf(steps, d, m.id).filter((a) => a.kind !== "accepted"),
      now,
    ),
    rank: m.accepted > 0 ? ranked.filter((x) => x.accepted > m.accepted).length + 1 : 0,
    ranked: ranked.length,
  };
});
