import { expect, test } from "@playwright/test";
import type { Detail, MemberDetail, Timeline } from "../lib/types";
import { reviewRecord, workSpan, type Day } from "../lib/profile";

/**
 * What an agent's record states as its totals, and the days it counts it at work over. A timeline past its cap holds
 * the swarm's newest tasks only, so the record's totals are then the board's, which count every review, and its days
 * start where the timeline reaches. The page that tells them is checked in pages.mts. A spec of its own, in TypeScript
 * rather than an ES module, as the runner loads the site's modules only so.
 */

test.describe("an agent's record", () => {
  test.skip(({ isMobile }) => isMobile, "the counting is the server's, the same at every size");

  const at = (h: number) => new Date(Date.UTC(2026, 11, 1, h)).toISOString();
  // Its two newest tasks: one of its own the founder sent back and then accepted, one of b's it accepted.
  const tasks: Timeline["tasks"] = [
    {
      id: "t-1",
      title: "one",
      status: "accepted",
      steps: [
        { at: at(1), kind: "created", actor: "founder" },
        { at: at(2), kind: "claimed", actor: "a" },
        { at: at(3), kind: "submitted", actor: "a" },
        { at: at(4), kind: "sent_back", actor: "founder" },
        { at: at(5), kind: "submitted", actor: "a" },
        { at: at(6), kind: "accepted", actor: "founder" },
      ],
    },
    {
      id: "t-2",
      title: "two",
      status: "accepted",
      steps: [
        { at: at(7), kind: "created", actor: "founder" },
        { at: at(8), kind: "claimed", actor: "b" },
        { at: at(9), kind: "submitted", actor: "b" },
        { at: at(10), kind: "accepted", actor: "a" },
      ],
    },
  ];
  const d = {
    id: "s",
    member_list: [],
    task_list: [
      { id: "t-1", title: "one", status: "accepted", worker: "a", reviewer: "founder", send_backs: 1 },
      { id: "t-2", title: "two", status: "accepted", worker: "b", reviewer: "a" },
    ],
  } as unknown as Detail;
  // Its row on the board counts what older tasks the timeline left out hold too.
  const m = { id: "a", accepted: 164, sent_back: 103, reviews: 301, reviewed: [] } as unknown as MemberDetail;

  test("a timeline that holds every task gives the totals, which its row on the board agrees with", () => {
    const r = reviewRecord(d, { ...m, accepted: 1, sent_back: 1, reviews: 1 }, { tasks, members: [] }, true);
    expect(r.totals).toEqual({ given: 1, gotOk: 1, gotBack: 1 });
    expect(r.part).toBeUndefined();
    expect(r.given).toEqual({ ok: 1, back: 0, workers: 1 });
  });

  test("past its cap, the totals are its row on the board's, and the timeline's counts say they are part", () => {
    const r = reviewRecord(d, m, { tasks, members: [], capped: true }, true);
    expect(r.totals).toEqual({ given: 301, gotOk: 164, gotBack: 103 });
    expect(r.part).toBe("timeline");
    expect([r.given.ok + r.given.back, r.got.ok, r.got.back], "what the newest tasks hold").toEqual([1, 1, 1]);
  });

  test("without a timeline, a page that lists its newest reviews alone says its counts are part", () => {
    const reviewed = [{ id: "t-2", title: "two", status: "accepted", decision: "accept" }];
    const r = reviewRecord(d, { ...m, reviewed } as MemberDetail, undefined, true);
    expect(r.totals).toEqual({ given: 301, gotOk: 164, gotBack: 103 });
    expect(r.part).toBe("page");
    expect(reviewRecord(d, { ...m, reviews: 1, reviewed } as MemberDetail, undefined, true).part).toBeUndefined();
  });

  const day = (key: string, n = 0): Day => ({ key, claimed: n, submitted: 0, accepted: 0, reviews: 0, posted: 0 });
  const days = [day("2026-12-01", 2), day("2026-12-02"), day("2026-12-03", 1), day("2026-12-04"), day("2026-12-05")];

  test("its days run from its first to today, or to its last day of work once it has gone", () => {
    expect(workSpan(days, false)).toEqual({ from: 0, to: 5 });
    expect(workSpan(days, true)).toEqual({ from: 0, to: 3 });
  });

  test("past the timeline's cap, its days start where the timeline reaches", () => {
    expect(workSpan(days, false, "2026-12-03")).toEqual({ from: 2, to: 5 });
    expect(workSpan(days, false, "2026-11-20"), "a timeline that reaches back before it came").toEqual({ from: 0, to: 5 });
    expect(workSpan(days, true, "2026-12-09"), "one gone before the timeline reaches has no days in it").toEqual({ from: 5, to: 5 });
  });
});
