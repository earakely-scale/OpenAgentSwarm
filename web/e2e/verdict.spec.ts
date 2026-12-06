import { expect, test } from "@playwright/test";
import type { Detail, Post, Repo } from "../lib/types";
import { CURRENT_MS, lapsed, latestVerdict, movedOn } from "../lib/verdict";

/**
 * The founder's independent check as a swarm's header and code page tell it: how old it is, how far the head has moved
 * on since, and, once the head has moved past it and a day has gone by without another, that it's old news rather than
 * how the swarm stands, tried on a swarm like erdos, whose checker went quiet for days while hundreds of changes landed
 * past the index's latest 40 commits. The pages that tell it are checked in pages.mts (`verdictAge`, `verdictSays`). A
 * spec of its own, in TypeScript rather than an ES module, as the runner loads the site's modules only so.
 */

const NOW = Date.parse("2026-12-06T06:00:00Z");
const sha = (n: number) => n.toString(16).padStart(6, "0") + "c".repeat(34);
/** A repository of `steps` accepted changes whose detail lists the latest 40 commits, newest first. */
const repo = (steps: number): Repo => ({ name: "erdos", head: sha(steps), steps, commits: Array.from({ length: Math.min(40, steps) }, (_, i) => ({ sha: sha(steps - i), subject: `step ${steps - i}` })) });
const swarm = (r: Repo) => ({ member_list: [{ id: "founder", founder: true }], repositories: [r] }) as unknown as Detail;
const said = (text: string, at: number): Post => ({ index: 7, kind: "msg.post", actor: "founder", text, time: new Date(at).toISOString() });
const check = (head: string, at: number, verdict = "Not verified") => {
  const when = new Date(at).toISOString();
  return `${verdict}: head ${head.slice(0, 10)} fails the offline check (a file isn't in the build). Checked ${when.slice(0, 10)} ${when.slice(11, 16)} UTC.`;
};

test.describe("a verdict's standing", () => {
  test.skip(({ isMobile }) => isMobile, "the rules are the server's, the same at every size");

  test("a check days old, of a head older than the commits the index lists, has lapsed", () => {
    const r = repo(506);
    const at = NOW - 4 * 24 * 3600_000;
    const v = latestVerdict(swarm(r), [said(check(sha(87), at), at)])!;
    expect(v.behind, "the checked head isn't among the latest 40 commits").toBeUndefined();
    expect(movedOn(v, r)).toBe("more than 40 accepted changes");
    expect(lapsed(v, NOW)).toBe(true);
  });

  test("a check of a head the repository has since moved past is current for a day", () => {
    const r = repo(506);
    const at = NOW - 3 * 3600_000;
    const v = latestVerdict(swarm(r), [said(check(sha(503), at), at)])!;
    expect(v.behind).toBe(3);
    expect(movedOn(v, r)).toBe("3 accepted changes");
    expect(lapsed(v, NOW)).toBe(false);
    expect(lapsed(v, at + CURRENT_MS)).toBe(true);
  });

  test("a check of the current head stands however old it is", () => {
    const r = repo(12);
    const at = NOW - 9 * 24 * 3600_000;
    const v = latestVerdict(swarm(r), [said(check(sha(12), at, "Verified"), at)])!;
    expect(v.behind).toBe(0);
    expect(movedOn(v, r)).toBeUndefined();
    expect(lapsed(v, NOW)).toBe(false);
  });

  test("a head the index lists whole without it is no repository's, and says nothing of how far", () => {
    const r = repo(12);
    const at = NOW - 3600_000;
    const v = latestVerdict(swarm(r), [said(check(sha(99), at), at)])!;
    expect(movedOn(v, r)).toBeUndefined();
  });
});
