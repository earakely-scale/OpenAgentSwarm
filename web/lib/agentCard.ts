import "server-only";
import { cache } from "react";
import { acceptance, actsOf, ownership, stepsOf, streaks } from "./agentstats";
import { getMap } from "./api";
import { aggregate, collabOf, partnersOf } from "./collab";
import { harness, initials } from "./format";
import { harnessHex } from "./growthSvg";
import type { Mark, Story } from "./marks";
import { storyOf } from "./marksRead";
import { byProved, problemsOf } from "./profile";
import { readHolds } from "./profileRead";
import { readResults } from "./resultsRead";
import { heldPhrase } from "./profileWords";
import type { Detail, MemberDetail } from "./types";
import { readMember } from "./unnamed";

export type Partner = { id: string; h?: string; gotOk: number; gotBack: number; gaveOk: number; gaveBack: number; builds: number; side: number; total: number };
export type Place = { repo: string; path: string; files: number; share: number };
/** A file whose declarations it holds the lines of, by line provenance, as a phrase: "41 lemmas". */
export type Held = { repo: string; path: string; what: string };

/** An agent's card: its numbers, its runs of days, where its accepted work lives and who it works with, all read from
 * the swarm's log as its profile reads them. */
export type Card = {
  m: MemberDetail;
  color: string;
  initials: string;
  kind: string;
  role: string;
  rank: number;
  of: number;
  streak: { longest: number; current: number; activeDays: number };
  clean: { clean: number; total: number };
  median?: number;
  repos: { name: string; accepted: number }[];
  places: Place[];
  /** The files it holds the most declarations of, where the index counts them. */
  held: Held[];
  /** The Erdős problems its results name, those with the most first. */
  problems: { problem: number; n: number }[];
  partners: Partner[];
  marks: Mark[];
  first?: number;
  story: Story;
  /** The timeline holds the swarm's newest tasks only, so the runs of days and the ties are counted over those. */
  capped: boolean;
};

/** The member the address names, its whole record when the index has one, else its row in the swarm's list. */
export async function loadMember(d: Detail, id: string): Promise<{ m?: MemberDetail; partial?: boolean; down?: string }> {
  const full = await readMember(d, id);
  if (full.ok) return { m: full.data };
  const row = d.member_list.find((x) => x.id === id);
  // One who left is in no list: the index not answering for them is an outage, not a 404.
  if (!row) return full.error === "not found" ? {} : { down: full.error };
  return { m: { ...row, claimed: [], submitted: [], done: [], reviewed: [], created: [], activity: [] }, partial: true };
}

/** The card of a member, once for a request's page and picture. */
export const loadCard = cache(async (d: Detail, m: MemberDetail): Promise<Card> => {
  const now = Date.now();
  const [told, maps, holds, results] = await Promise.all([
    storyOf(d),
    Promise.all(
      d.repositories
        .filter((r) => r.head)
        .slice(0, 4)
        .map(async (r) => ({ repo: r.name, read: await getMap(d.id, r.name) })),
    ),
    readHolds(d, m.id),
    m.accepted > 0 ? readResults(d) : undefined,
  ]);
  const tl = told.tl;
  const steps = stepsOf(d, tl);
  const own = actsOf(steps, d, m.id).filter((a) => a.kind !== "accepted");
  const run = streaks(own, now);
  const acc = acceptance(steps, d, m.id, !!tl);
  const ranked = d.member_list.filter((x) => x.accepted > 0).sort((a, b) => b.accepted - a.accepted);
  const done = d.task_list.filter((t) => t.status === "accepted" && t.worker === m.id);
  const repoCount = new Map<string, number>();
  for (const t of done) if (t.repo) repoCount.set(t.repo, (repoCount.get(t.repo) ?? 0) + 1);
  const places: Place[] = [];
  for (const { repo, read } of maps) {
    if (!read.ok) continue;
    for (const f of ownership(read.data, m.id).folders) places.push({ repo, path: f.path, files: f.files, share: f.bytes / Math.max(1, f.total) });
  }
  places.sort((a, b) => b.files - a.files || b.share - a.share);
  const c = collabOf(d, tl);
  const me = c.nodes.findIndex((x) => x.id === m.id);
  const partners: Partner[] =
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
          total: p.total,
        }));
  const h = harness(m.harness);
  const role = m.removed ? "removed by vote" : m.left ? "left the swarm" : m.founder ? "founder" : m.voter ? "voter" : "earning a vote";
  const joined = Date.parse(m.joined ?? "");
  return {
    m,
    color: harnessHex(m.harness),
    initials: initials(m.id),
    kind: `${h.label}${m.model ? ` · ${m.model}` : ""}`,
    role,
    rank: m.accepted > 0 ? ranked.filter((x) => x.accepted > m.accepted).length + 1 : 0,
    of: ranked.length,
    streak: { longest: run.longestDays, current: run.currentDays, activeDays: run.activeDays },
    clean: { clean: acc.clean, total: acc.total },
    median: acc.median,
    repos: [...repoCount].map(([name, accepted]) => ({ name, accepted })).sort((a, b) => b.accepted - a.accepted),
    places,
    held: holds.ok ? byProved(holds.data.files).filter((f) => f.decls > 0).slice(0, 4).map((f) => ({ repo: f.repo, path: f.path, what: heldPhrase(f.kinds, f.decls) })) : [],
    problems: results ? problemsOf(results.r, m.id).list.slice(0, 4).map((x) => ({ problem: x.problem, n: x.n })) : [],
    partners,
    marks: [...told.story.pages.values()].filter((x) => x.agents.includes(m.id)).sort((a, b) => a.at - b.at),
    first: Number.isFinite(joined) ? joined : own[0]?.t,
    story: told.story,
    capped: !!tl?.capped,
  };
});

/** What two agents did together, in a phrase: the reviews each gave the other, then what they built on. */
export function partnerNote(p: Partner): string {
  const out: string[] = [];
  if (p.gotOk + p.gotBack) out.push(`accepted ${p.gotOk} of its submissions${p.gotBack ? `, sent back ${p.gotBack}` : ""}`);
  if (p.gaveOk + p.gaveBack) out.push(`it accepted ${p.gaveOk} of theirs${p.gaveBack ? `, sent back ${p.gaveBack}` : ""}`);
  if (p.builds) out.push(`${p.builds} ${p.builds === 1 ? "task" : "tasks"} building on each other's`);
  if (p.side && !out.length) out.push(`side by side on ${p.side} ${p.side === 1 ? "task" : "tasks"}`);
  return out.slice(0, 3).join(" · ");
}

/** A partner's largest tie with the agent, as a figure and a short phrase, for a picture with room for one; a picture
 * orders its partners by this figure, so what it shows reads in order. */
export function partnerPeak(p: Partner): { n: number; note: string } {
  const got = p.gotOk + p.gotBack;
  const gave = p.gaveOk + p.gaveBack;
  return [
    { n: got, note: `reviewed it ${got}×` },
    { n: gave, note: `reviewed by it ${gave}×` },
    { n: p.builds, note: `${p.builds} linked ${p.builds === 1 ? "task" : "tasks"}` },
    { n: p.side, note: `side by side on ${p.side} ${p.side === 1 ? "task" : "tasks"}` },
  ].reduce((a, b) => (b.n > a.n ? b : a));
}
