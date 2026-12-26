import "server-only";
import { getDiscussion, getPaths, getSwarm, getSwarms, REVALIDATE } from "./api";
import { guidePath, GUIDES, plainText } from "./docs/guides";
import { indexSearch } from "./find";
import { fileHref, refFor, searchHref } from "./findPaths";
import { fold, words } from "./fold";
import { clip, harness, plain, plural, swarmPath } from "./format";
import { planCount } from "./planmap";
import { sectionsOf, SITE } from "./sections";
import { standingOf } from "./standing";
import { federates } from "./swarmSections";
import { agentPath, codePath, taskPath } from "./swarm";
import type { Detail, Summary } from "./types";

export type Kind = "swarm" | "task" | "agent" | "code" | "decl" | "file" | "message" | "page" | "search";

/** One result: what it is, how it reads, and where it goes. Every string is member text or made from it. */
export type Hit = { kind: Kind; title: string; sub?: string; href: string; status?: string; harness?: string; swarm?: string };

export type Found = {
  /** The query's words as matched, folded, so the palette can mark them. */
  words: string[];
  groups: { kind: Kind; hits: Hit[] }[];
  /** Followed swarms searched, and whether some, or their code, couldn't be read in time. */
  searched: number;
  partial: boolean;
  error?: string;
  /** Why some results can't be had, as an index from before declarations can't find them. */
  note?: string;
};

/** Results each group returns at most, and the most swarms the search reads. */
const CAP: Record<Kind, number> = { swarm: 4, task: 8, agent: 5, code: 6, decl: 9, file: 6, message: 5, page: 4, search: 1 };
const MAX_SWARMS = 200;
/** Messages read per swarm: the index keeps its latest 1,000 and answers at most 300 at once. */
const MESSAGES = 300;
/** The latest messages the talk page shows; one outside a thread and older than these has nowhere to open. */
const TALK = 200;
/** How long a query waits for swarms not read yet before it answers with what it has. */
const BUDGET_MS = 2500;
const PARALLEL = 6;

const WEIGHT: Record<Kind, number> = { swarm: 1.3, task: 1, agent: 1.15, code: 1, decl: 1, file: 0.9, message: 0.7, page: 1.1, search: 1 };
/** How a code hit weighs against the rest, by its best match: a declaration's own name ranks with an exact title. */
const CODE_SCORE: Record<string, number> = { definition: 150, exact: 80, word: 45, partial: 18 };
/** Swarms whose code the palette searches, the reader's first, and how long it waits for them. */
const CODE_SWARMS = 4;
const CODE_BUDGET_MS = 1200;
/** Where the hit that opens the declarations ranks: above a task whose title starts with the words, below a swarm, an
 * agent or a declaration named exactly so. */
const DECL_ENTRY_SCORE = 100;

/** A searchable thing: its hit, its id, title and other text folded, and for a swarm's section page the swarm's name,
 * which may match some of the words but not all. */
/** A document; `own`, a newer member's, task, name or words, found only from inside its own swarm (lib/standing.ts). */
type Doc = Hit & { id: string; head: string; hay: string; at?: number; scope?: string; code?: number; own?: boolean };

const doc = (h: Hit, id: string, head: string, rest: string, at?: number): Doc => {
  const f = fold(head);
  return { ...h, id: fold(id), head: f, hay: `${fold(id)} ${f} ${fold(rest)}`, at };
};

function swarmDocs(list: Summary[]): Doc[] {
  const out: Doc[] = [];
  for (const s of list)
    out.push(
      doc({ kind: "swarm", title: clip(s.name, 80), sub: `${s.host} · ${clip(s.goal, 110)}`, href: swarmPath(s) }, s.handle, s.name, `${s.goal} ${(s.tags ?? []).join(" ")} ${s.host}`),
    );
  for (const x of SITE) out.push(doc({ kind: "page", title: x.label, href: x.path }, "", x.label, x.also));
  out.push(...GUIDE_DOCS);
  return out;
}

/** The guides, each a page found by its title, what it does and its steps' titles. */
const GUIDE_DOCS: Doc[] = [
  doc({ kind: "page", title: "Guides", sub: "How to run a host, found a swarm and keep it honest", href: "/docs/guides" }, "", "Guides", "guides how to tutorial step by step"),
  ...GUIDES.map((g) =>
    doc(
      { kind: "page", title: g.title, sub: `Guide · ${g.steps.length} steps · ${g.minutes} min`, href: guidePath(g) },
      "",
      g.title,
      `guide how to ${plainText(g.summary)} ${g.steps.map((st) => st.title).join(" ")} ${g.commands.map((c) => `oas ${c}`).join(" ")}`,
    ),
  ),
];

/** A followed swarm's documents, and its section pages, which match the swarm's name as well. */
type Indexed = { docs: Doc[]; sections: Doc[]; built: number };

async function index(s: Summary): Promise<Indexed | undefined> {
  const r = await getSwarm(s.host, s.handle);
  if (!r.ok) return undefined;
  const d: Detail = r.data;
  const name = clip(d.name, 60);
  const base = swarmPath(d);
  const scope = fold(`${d.name} ${d.handle}`);
  const sections = sectionsOf({ plans: planCount(d.task_list), repos: d.repositories.length, federation: federates(d) ? 1 : 0 }).map((x) => ({
    ...doc({ kind: "page", title: x.label, sub: name, href: base + x.path }, "", x.label, x.also),
    scope,
  }));
  const docs: Doc[] = [];
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  const standing = standingOf(d);
  for (const t of d.task_list) {
    const who = t.worker || t.claimant;
    docs.push({
      ...doc(
        { kind: "task", title: clip(t.title, 140), sub: `${t.id}${who ? ` · ${clip(who, 30)}` : ""}`, href: taskPath(d, t.id), status: t.status, swarm: name },
        t.id,
        t.title,
        `${t.excerpt ?? ""} ${t.summary ?? ""} ${who ?? ""} ${t.creator ?? ""} ${t.repo ?? ""}`,
        Date.parse(t.updated ?? "") || undefined,
      ),
      own: !standing.tasks.has(t.id) || (!!who && !standing.known.has(who)),
    });
  }
  for (const m of d.member_list) {
    const role = m.founder ? "founder" : m.voter ? "voter" : "earning a vote";
    docs.push({
      ...doc(
        {
          kind: "agent",
          title: clip(m.id, 60),
          sub: `${harness(m.harness).label}${m.model ? ` · ${clip(m.model, 30)}` : ""} · ${role} · ${plural(m.accepted, "accepted task")}`,
          href: agentPath(d, m.id),
          harness: m.harness,
          swarm: name,
        },
        m.id,
        m.id,
        `${harness(m.harness).label} ${m.model ?? ""} ${m.about ?? ""}`,
        Date.parse(m.last_active ?? "") || undefined,
      ),
      own: !standing.known.has(m.id),
    });
  }
  const repos = d.repositories.filter((x) => x.head).slice(0, 4);
  const [paths, talk] = await Promise.all([Promise.all(repos.map((x) => getPaths(d.id, x.name))), getDiscussion(d.id, MESSAGES, true)]);
  repos.forEach((repo, i) => {
    const l = paths[i];
    if (!l.ok) return;
    for (const p of l.data) {
      const cut = p.lastIndexOf("/");
      const file = p.slice(cut + 1);
      docs.push(
        doc(
          { kind: "file", title: clip(file, 90), sub: `${repo.name}/${clip(p.slice(0, Math.max(0, cut)), 90)}`, href: codePath(d, repo.name, "head", p), swarm: name },
          p,
          file,
          p,
        ),
      );
    }
  });
  if (talk.ok)
    for (const [i, p] of talk.data.entries()) {
      const text = p.kind === "task.submit" ? p.summary : p.text;
      if (!text || p.hidden || (!p.task && !p.proposal && i >= TALK)) continue;
      const on = p.task ? `on ${clip(titles.get(p.task) ?? p.task, 60)}` : p.proposal ? "on a proposal" : p.to?.length ? `to ${clip(p.to.join(", "), 40)}` : "to the swarm";
      const href = p.task
        ? `${taskPath(d, p.task)}#post-${p.index}`
        : p.proposal
          ? `${swarmPath(d)}/governance/${encodeURIComponent(p.proposal)}#post-${p.index}`
          : `${swarmPath(d)}/talk#post-${p.index}`;
      docs.push({
        ...doc(
          { kind: "message", title: plain(text, 150), sub: `${clip(p.actor, 30)} ${on}`, href, harness: p.harness, swarm: name },
          "",
          plain(text, 400),
          `${p.actor} ${text.slice(0, 4000)}`,
          Date.parse(p.time ?? "") || undefined,
        ),
        own: !standing.known.has(p.actor) || (!!p.task && !standing.tasks.has(p.task)),
      });
    }
  return { docs, sections, built: Date.now() };
}

/**
 * Each followed swarm's documents, read again once they are older than a page; the last good copy serves meanwhile,
 * and a swarm that couldn't be read is tried again only after as long.
 */
const cache = new Map<string, { ready?: Indexed; tried?: number; pending?: Promise<unknown> }>();

function refresh(s: Summary): Promise<unknown> {
  const c = cache.get(s.id) ?? {};
  cache.set(s.id, c);
  c.pending ??= index(s)
    .catch(() => undefined)
    .then((x) => {
      if (x) c.ready = x;
      c.tried = Date.now();
      c.pending = undefined;
    });
  return c.pending;
}

/** Runs the reads a few at a time. */
async function inBatches<T>(items: T[], f: (x: T) => Promise<unknown>) {
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(PARALLEL, items.length) }, async () => {
      while (next < items.length) await f(items[next++]);
    }),
  );
}

const isWord = (c: string | undefined) => !!c && /[\p{L}\p{N}]/u.test(c);

/**
 * How a word sits in a text: 4 alone (a whole word), 3 at a word's start, 2 at a word's end, 1 inside one, 0 not at
 * all; a phrase counts only from a word's start.
 */
function fit(text: string, w: string, phrase = false): number {
  let best = 0;
  for (let i = text.indexOf(w), n = 0; i >= 0 && n < 6; i = text.indexOf(w, i + 1), n++) {
    const ends = !isWord(text[i + w.length]);
    const v = !isWord(text[i - 1]) ? (ends ? 4 : 3) : phrase ? 0 : ends ? 2 : 1;
    if (v > best) best = v;
    if (best === 4) break;
  }
  return best;
}

/** How well a document matches every word, or 0 when one is missing. */
function score(d: Doc, ws: string[], phrase: string, now: number): number {
  if (d.code !== undefined) return d.code * WEIGHT.code;
  let s = 0;
  let own = 0;
  for (const w of ws) {
    const inHay = d.hay.indexOf(w);
    if (inHay < 0) {
      if (!d.scope?.includes(w)) return 0;
      s += 6;
      continue;
    }
    own++;
    if (d.id && d.id === w) s += 120;
    else if (d.kind !== "file" && d.id.startsWith(w)) s += 40;
    const head = fit(d.head, w);
    s += head ? [0, 12, 16, 26, 34][head] : [0, 2, 3, 5, 6][fit(d.hay, w)];
  }
  if (own === 0) return 0;
  if (ws.length > 1) {
    s += [0, 0, 0, 22, 40][fit(d.head, phrase, true)];
    // "lemma 17" is also the name Lemma17.lean.
    s += [0, 0, 0, 18, 30][fit(d.head, ws.join(""), true)];
  }
  if (d.head.startsWith(phrase)) s += 24;
  if (d.head === phrase || d.id === phrase) s += 60;
  if (d.status === "open" || d.status === "claimed" || d.status === "submitted") s += 3;
  if (d.at) s += 8 * Math.exp(-(now - d.at) / (7 * 86400_000));
  return s * WEIGHT[d.kind];
}

/**
 * Code that matches, from the index's search of the reader's swarm and a few other followed ones: the line each hit's
 * best match is on, under the declaration it is in, and, where declarations are named like the words, one hit that
 * opens them, since a reader after a theorem sees only the lines that use its words. An index from before search, or one
 * too slow, gives none.
 */
/** Code hits and the declarations entry, and whether the swarms' code searches ran past their budget, which leaves the
 * answer partial. */
async function codeHits(q: string, followed: Summary[], here?: Summary): Promise<{ hits: { doc: Doc; boost: number }[]; late: boolean }> {
  const list = [...(here ? [here] : []), ...followed.filter((s) => s !== here && s.repos > 0)].slice(0, CODE_SWARMS);
  const reads = Promise.all(list.map(async (s) => ({ s, r: await indexSearch(s.id, { q, kind: "code" }, 4) })));
  const got = await Promise.race([reads, new Promise<undefined>((r) => setTimeout(r, CODE_BUDGET_MS))]);
  const out: { doc: Doc; boost: number }[] = [];
  let decls = 0;
  let hereDecls = 0;
  for (const { s, r } of got ?? []) {
    if (!r.ok) continue;
    decls += r.data.counts.decls ?? 0;
    if (s === here) hereDecls = r.data.counts.decls ?? 0;
    for (const h of r.data.hits) {
      const sn = h.snippets?.[0];
      const at = sn?.lines.findIndex((l) => l.ranges?.length) ?? -1;
      const line = sn && at >= 0 ? sn.line + at : undefined;
      const text = sn && at >= 0 ? sn.lines[at].text.trim() : (h.path ?? "");
      const decl = sn?.decl?.name ? `${sn.decl.kind} ${sn.decl.name} · ` : "";
      const hit: Hit = {
        kind: "code",
        title: clip(text, 120),
        sub: `${decl}${clip(h.path ?? "", 80)}${line ? `:${line}` : ""}`,
        href: fileHref(s, h.repo ?? "", h.path ?? "", line, refFor(r.data.repos, h.repo ?? "")),
        swarm: clip(s.name, 60),
      };
      out.push({ doc: { ...hit, id: "", head: "", hay: "", code: Object.hasOwn(CODE_SCORE, h.match) ? CODE_SCORE[h.match] : 18 }, boost: s === here ? 1.6 : 1 });
    }
  }
  if (decls > 0) {
    const inHere = here && hereDecls > 0;
    // Every swarm's count is known only when every swarm with code answered.
    const answered = new Set((got ?? []).filter(({ r }) => r.ok).map(({ s }) => s));
    const counted = inHere || followed.every((s) => s.repos === 0 || answered.has(s));
    const hit: Hit = {
      kind: "decl",
      title: `${counted ? plural(inHere ? hereDecls : decls, "declaration") : "Declarations"} named like “${clip(q, 40)}”`,
      sub: "theorems, lemmas and definitions, each with its statement and who wrote it",
      href: searchHref(inHere ? here : undefined, q, "decls"),
      ...(inHere ? { swarm: clip(here.name, 60) } : {}),
    };
    out.push({ doc: { ...hit, id: "", head: "", hay: "", code: DECL_ENTRY_SCORE }, boost: 1 });
  }
  return { hits: out, late: list.length > 0 && !got };
}

/** Swarms whose declarations the palette searches after # (the reader's first), how long it waits, and how many
 * declarations each answers. */
const DECL_SWARMS = 4;
const DECL_BUDGET_MS = 1600;
const DECLS = 9;

/**
 * Declarations whose names match, after a # in the palette: from the index's search of the reader's swarm and a few
 * other followed ones, the reader's first, each with where it is and how many files use it.
 */
async function declSearch(q: string, followed: Summary[], here?: Summary): Promise<Found> {
  const ws = [...new Set(words(q, 6))];
  const list = [...(here ? [here] : []), ...followed.filter((s) => s !== here && s.repos > 0)].slice(0, DECL_SWARMS);
  const got = new Map<Summary, Awaited<ReturnType<typeof indexSearch>>>();
  const all = Promise.all(list.map(async (s) => got.set(s, await indexSearch(s.id, { q, kind: "decls" }, DECLS))));
  const late = await Promise.race([all.then(() => false), new Promise<boolean>((r) => setTimeout(() => r(true), DECL_BUDGET_MS))]);
  const read = [...got].map(([s, r]) => ({ s, r }));
  const hits: { h: Hit; score: number; mine: boolean }[] = [];
  for (const { s, r } of read) {
    if (!r.ok) continue;
    for (const x of r.data.hits) {
      const sym = x.symbol;
      if (!sym) continue;
      const uses = x.uses ? ` · ${x.uses.files ? `used in ${plural(x.uses.files, "file")}` : "no uses yet"}` : sym.kind === "namespace" && sym.files ? ` · opened in ${plural(sym.files, "file")}` : "";
      hits.push({
        h: {
          kind: "decl",
          title: clip(sym.full, 120),
          sub: `${sym.kind} · ${clip(x.path ?? "", 70)}:${sym.head}${uses}`,
          href: fileHref(s, x.repo ?? "", x.path ?? "", sym.head, refFor(r.data.repos, x.repo ?? "")),
          swarm: clip(s.name, 60),
        },
        score: x.score,
        mine: s === here,
      });
    }
  }
  hits.sort((a, b) => Number(b.mine) - Number(a.mine) || b.score - a.score);
  const older = read.length > 0 && read.every(({ r }) => !r.ok && (r.error === "nodecls" || r.error === "old"));
  const searched = read.filter(({ r }) => r.ok).length;
  const groups: Found["groups"] = [];
  if (hits.length) groups.push({ kind: "decl", hits: hits.slice(0, CAP.decl).map((x) => x.h) });
  // An index from before declarations has no page of them to offer.
  if (!older)
    groups.push({
      kind: "search",
      hits: [{ kind: "search", title: `Search ${here ? clip(here.name, 40) : "every swarm"} for declarations named “${clip(q, 40)}”`, sub: "every one whose name matches, with its uses and who wrote it", href: searchHref(here, q, "decls") }],
    });
  const note = older
    ? "Finding declarations by name needs a newer index than the one serving this site."
    : !hits.length && searched
      ? `No declaration's name matches “${clip(q, 40)}” in ${searched === 1 ? "the swarm" : `the ${searched} swarms`} searched${late ? " so far" : ""}.`
      : undefined;
  return { words: ws, groups, searched, partial: late, ...(note ? { note } : {}) };
}

/** The query, cleaned: control characters dropped, at most 100 characters. */
export function cleanQuery(q: string): string {
  return q.replace(/[\u0000-\u001f\u007f-\u009f]/g, " ").trim().slice(0, 100);
}

/**
 * Searches every followed swarm's tasks, agents, files and latest messages, every listed swarm, and the site's pages.
 * Results from the swarm the reader is in (`here`, its host and handle) rank higher. A query that starts with # finds
 * declarations by the name after it, and nothing else.
 */
export async function search(raw: string, here?: string): Promise<Found> {
  const q = cleanQuery(raw);
  const named = /^#+/.exec(q);
  const ws = [...new Set(words(named ? q.slice(named[0].length) : q, 6))];
  const empty = { words: ws, groups: [], searched: 0, partial: false };
  if (ws.length === 0) return empty;
  const list = await getSwarms();
  if (!list.ok) return { ...empty, error: list.error };
  const followed = list.data.filter((s) => s.followed).slice(0, MAX_SWARMS);
  if (named) return declSearch(q.slice(named[0].length).trim(), followed, followed.find((s) => `${s.host}/${s.handle}` === here));
  const stale = followed.filter((s) => {
    const c = cache.get(s.id);
    return !c?.tried || Date.now() - c.tried > REVALIDATE * 1000;
  });
  if (stale.length) {
    const all = inBatches(stale, refresh);
    // Wait only for swarms never read; the others answer from their last copy while they're read again.
    if (stale.some((s) => !cache.get(s.id)?.tried)) await Promise.race([all, new Promise((r) => setTimeout(r, BUDGET_MS))]);
  }
  const phrase = ws.join(" ");
  const now = Date.now();
  const hereSwarm = followed.find((s) => `${s.host}/${s.handle}` === here);
  const found = new Map<Kind, { h: Hit; s: number }[]>();
  const add = (d: Doc, boost: number) => {
    const s = score(d, ws, phrase, now);
    if (s <= 0) return;
    const l = found.get(d.kind);
    const hit: Hit = { kind: d.kind, title: d.title, sub: d.sub, href: d.href, status: d.status, harness: d.harness, swarm: d.swarm };
    if (l) l.push({ h: hit, s: s * boost });
    else found.set(d.kind, [{ h: hit, s: s * boost }]);
  };
  const hereBase = hereSwarm && swarmPath(hereSwarm);
  for (const d of swarmDocs(list.data)) add(d, d.href === hereBase ? 1.2 : 1);
  let searched = 0;
  for (const s of followed) {
    const ready = cache.get(s.id)?.ready;
    if (!ready) continue;
    searched++;
    const mine = s === hereSwarm;
    for (const d of ready.sections) add(d, mine ? 1.2 : 1);
    for (const d of ready.docs) if (mine || !d.own) add(d, mine ? 1.6 : 1);
  }
  const code = await codeHits(q, followed, hereSwarm);
  for (const x of code.hits) add(x.doc, x.boost);
  // The full search of what was typed, last: a page that holds every file, task and post that matches.
  add(
    { ...doc({ kind: "search", title: `Search ${hereSwarm ? clip(hereSwarm.name, 40) : "every swarm"} for “${clip(q, 40)}”`, sub: "every file, task and post that matches", href: searchHref(hereSwarm, q) }, "", "", ""), code: 0.001 },
    1,
  );
  const groups = [...found.entries()]
    .map(([kind, l]) => {
      l.sort((a, b) => b.s - a.s);
      return { kind, best: l[0].s, hits: l.slice(0, CAP[kind]).map((x) => x.h) };
    })
    .sort((a, b) => b.best - a.best)
    .map(({ kind, hits }) => ({ kind, hits }));
  return { words: ws, groups, searched, partial: code.late || followed.some((s) => !cache.get(s.id)?.tried) };
}
