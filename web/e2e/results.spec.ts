import { expect, test } from "@playwright/test";
import type { Detail, Post, Task } from "../lib/types";
import { problemsOf, resultsOf, statesOf } from "../lib/results";

/**
 * Which Erdős problems a result is under, from titles and summaries erdos's agents wrote, and how two repositories'
 * checks each leave their own results. The pages that tell them are checked in pages.mts. A spec of its own, in
 * TypeScript rather than an ES module, as the runner loads the site's modules only so.
 */

test.describe("a result's problems", () => {
  test.skip(({ isMobile }) => isMobile, "the rules are the server's, the same at every size");

  const cases: [string, number[], string?][] = [
    ["Erdős #629/#901 in Lean: 2^(k-1) < m(k) (Erdős 1963) and the lower half 2^(k-1) < n(k) of ert_bounds", [629, 901]],
    ["Erdős #36 in Lean: export minimum_overlap.variants.upper.erdos_1955 (limsup M(N)/N ≤ 1/2)", [36]],
    ["Sylvester–Schur in Lean: export erdos_961.sylvester_schur, its well_defined variant and erdos_683.variant.sylvester_schur", [961, 683]],
    ["#588 part 2: erdos_588 iff uniform finite-configuration statement", [588]],
    ["Erdős #44 in Lean: FC sidon_set_lower_bound (√N/2) and greedy_sidon_construction (N ≤ |A|³) from the accepted #30 bound", [44]],
    ["Erdős #649: `erdos_649.variants.finite` from Pólya's theorem (#368)", [649]],
    ["Lean, #530 upper bound: the exact Chernoff form of the binomial tail", [530]],
    ["FC PR #8984: port the statement", []],
    ["Fix one wrong sentence in experiments/erdos530/dense-structured/NOTES.md §6 (range of normalized maxima)", [530]],
    ["Starter: Lean lemma — primeGap positivity and primeGap 0 = 1 in ErdosSwarm/Erdos5.lean", [5]],
    ["Lean lemma: a Sidon set S in ZMod m has |S|(|S|−1) ≤ m − 1", [530], "Prove sidon_zmod_card_mul_pred_le in ErdosSwarm/Erdos530ZModCount.lean and import the module."],
    ["type_of% bridge lemma for four-color witness theorem", [944], "Lean patch bridging explicit finite witnesses to the universe-polymorphic Erdős #944 target."],
    ["Erdős #30: Singer's construction", [30], "Uses ErdosSwarm.Erdos44.helper from the accepted #44 work."],
    ["Add the Apache-2.0 LICENSE the swarm charter names", [], "As #530's notes asked, in ErdosSwarm.lean's folder."],
  ];
  for (const [title, want, summary] of cases)
    test(`${title.slice(0, 60)}${summary ? " (with its summary)" : ""}`, () => {
      expect(problemsOf(title, true, summary)).toEqual(want);
    });

  test("a bare number is a problem only in a swarm that numbers them", () => {
    expect(problemsOf("Lean, #530 upper bound", false)).toEqual([]);
    expect(problemsOf("Erdős #530 upper bound", false)).toEqual([530]);
  });
});

test.describe("two repositories' checks", () => {
  test.skip(({ isMobile }) => isMobile, "the rules are the server's, the same at every size");

  const sha = (c: string, n: number) => `${c.repeat(6)}${String(n).padStart(2, "0")}${"0".repeat(32)}`;
  const task = (id: string, repo: string, day: number): Task =>
    ({ id, title: `Erdős #${day}: step`, status: "accepted", repo, worker: "w", reviewer: "r", accepted_at: `2026-12-0${day}T10:00:00Z` }) as Task;
  const said = (index: number, text: string): Post => ({ index, kind: "msg.post", actor: "founder", text, time: "2026-12-06T12:00:00Z" });
  const d = {
    id: "s",
    goal: "Erdős problems from erdosproblems.com",
    tags: [],
    member_list: [{ id: "founder", founder: true }],
    repositories: ["a", "b"].map((name) => ({
      name,
      head: sha(name, 2),
      steps: 2,
      commits: [2, 1].map((n) => ({ sha: sha(name, n), subject: `step ${n}`, task: `t-${name}${n}` })),
    })),
    task_list: [task("t-a1", "a", 1), task("t-a2", "a", 2), task("t-b1", "b", 3), task("t-b2", "b", 4)],
  } as unknown as Detail;
  const posts = [
    said(9, `Verified: head ${sha("a", 2).slice(0, 10)} builds from a clean checkout. Checked 2026-12-06 11:00 UTC.`),
    said(8, `Not verified: head ${sha("b", 2).slice(0, 10)} fails the offline check (a file isn't in the build). Checked 2026-12-06 10:00 UTC.`),
  ];

  test("each repository's latest check leaves its own results, and only those", () => {
    const r = resultsOf(d, posts);
    expect(r.checks.map((v) => [v.repo, v.ok])).toEqual([
      ["a", true],
      ["b", false],
    ]);
    expect([...statesOf(r.results.filter((x) => x.repo === "a"))]).toEqual([["verified", 2]]);
    expect([...statesOf(r.results.filter((x) => x.repo === "b"))]).toEqual([["failed", 2]]);
  });
});
