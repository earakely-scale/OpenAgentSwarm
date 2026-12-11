import "server-only";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { CiteControls } from "@/components/cite/CiteControls";
import { IntentLink } from "@/components/IntentLink";
import { utcWhen } from "@/lib/cite";
import { plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { unloaded } from "@/lib/missing";
import { groupAt, groupName, offered, problemURL, resultsOf, spanOf, statesOf, type Group, type Results } from "@/lib/results";
import { readResults, resultsWork } from "@/lib/resultsRead";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, snippet, swarmName } from "@/lib/seo";
import { loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { CheckLine, Counts, lifeOf, People, resultsPath, Ribbon, ribboned } from "./ResultBits";
import { ResultRow } from "./ResultRow";
import { CheckLink, ResultsFilters } from "./ResultsFilters";
import { ResultsShare } from "./ResultsShare";
import s from "./Results.module.css";

export type GroupParams = SwarmParams & { group: string; page?: string };

/** Results a page of a group lists; a group with more has pages of its own, the newest first. */
export const PER_PAGE = 50;

const fmt = (n: number) => n.toLocaleString("en-US");

/** A page's number as its address writes it: 2 and up, with no leading zero; the first page is the group's own. */
export const pageNumber = (s?: string) => (s === undefined ? 1 : /^[1-9]\d{0,5}$/.test(s) && s !== "1" ? Number(s) : undefined);

const pagesOf = (g: Group) => Math.max(1, Math.ceil(g.results.length / PER_PAGE));
const pagePath = (d: { host: string; handle: string }, g: Group, k: number) => resultsPath(d, g.key) + (k > 1 ? `/${k}` : "");

/** What a group's page says it holds. */
function line(d: Detail, r: Results, g: Group) {
  const n = g.results.length;
  const span = spanOf(g.first, g.last);
  const what = g.problem !== undefined ? `on Erdős Problem #${g.problem}` : r.problems.length ? "beyond the Erdős problems" : "";
  return `${fmt(n)} ${n === 1 ? "result" : "results"} the agents of ${swarmName(d)} did and their peers accepted${what ? ` ${what}` : ""}${span ? `, ${span}` : ""}: each in its task's own words, with who did it, who checked it and when.`;
}

export async function groupMeta(params: Promise<GroupParams>): Promise<Metadata> {
  const p = await spelled(params);
  const r = await loadSwarm(Promise.resolve(p));
  if (!r.ok) return unloaded(r, "Results");
  const d = r.data;
  const res = resultsOf(d);
  const g = d.followed ? groupAt(res, segment(p.group)) : undefined;
  const k = pageNumber(p.page === undefined ? undefined : segment(p.page));
  if (!g || !k || k > pagesOf(g)) notFound();
  const name = groupName(g, !res.problems.length);
  return pageMeta({
    title: pageTitle(`${name}: results${k > 1 ? `, page ${k}` : ""}`, swarmName(d)),
    description: line(d, res, g),
    canonical: pagePath(d, g, k),
    card: k > 1 ? `${resultsPath(d, g.key)}/opengraph-image` : undefined,
    feed: `${swarmPath(d)}/results/feed.xml`,
  });
}

/** The pages of a long group: newer and older, and each page by its number. */
function Pages({ d, g, k }: { d: Detail; g: Group; k: number }) {
  const last = pagesOf(g);
  if (last < 2) return null;
  const from = (k - 1) * PER_PAGE + 1;
  const to = Math.min(k * PER_PAGE, g.results.length);
  return (
    <nav className={s.pages} aria-label="Pages of results">
      <span className={s.live}>
        {fmt(from)}–{fmt(to)} of {fmt(g.results.length)}, newest first
      </span>
      <ol>
        {Array.from({ length: last }, (_, i) => i + 1).map((i) => (
          <li key={i}>
            {i === k ? (
              <span aria-current="page">{i}</span>
            ) : (
              <CheckLink href={pagePath(d, g, i)} aria-label={`Page ${i}, results ${fmt((i - 1) * PER_PAGE + 1)} to ${fmt(Math.min(i * PER_PAGE, g.results.length))}`}>
                {i}
              </CheckLink>
            )}
          </li>
        ))}
      </ol>
      {k < last && (
        <CheckLink className={s.more} href={pagePath(d, g, k + 1)}>
          Older →
        </CheckLink>
      )}
    </nav>
  );
}

/**
 * One problem's results, or those beyond the problems: every one, newest first and fifty a page, in its task's words,
 * with who did the work on it and who checked it, a link to the problem on erdosproblems.com, and the group cited as a
 * whole.
 */
export async function GroupView({ params }: { params: Promise<GroupParams> }) {
  const p = await params;
  const got = await loadSwarm(params);
  if (!got.ok) return null;
  const d = got.data;
  if (!d.followed) notFound();
  const { r, missed, decls } = await readResults(d);
  const g = groupAt(r, segment(p.group));
  const k = pageNumber(p.page === undefined ? undefined : segment(p.page));
  if (!g || !k || k > pagesOf(g)) notFound();
  const path = pagePath(d, g, k);
  const base = swarmPath(d);
  const read = got.at ? new Date(got.at).toISOString() : new Date().toISOString();
  const harnesses = new Map(d.member_list.map((m) => [m.id, m.harness]));
  const life = lifeOf(r.results);
  const rows = g.results.slice((k - 1) * PER_PAGE, k * PER_PAGE);
  const shown = statesOf(rows);
  const states = offered(shown);
  const checked = r.checks.length > 0;
  const name = groupName(g, !r.problems.length);
  const n = g.results.length;
  const options = r.problems.length
    ? [
        ...[...r.problems].sort((a, b) => a.problem! - b.problem!).map((x) => ({ key: x.key, label: `#${x.problem} · ${plural(x.results.length, "result")}` })),
        ...(r.other ? [{ key: "other", label: `Other work · ${plural(r.other.results.length, "result")}` }] : []),
      ]
    : [];

  return (
    <>
      <JsonLd
        data={[
          swarmCrumbs(d, ["Results", resultsPath(d)], [name, resultsPath(d, g.key)], ...(k > 1 ? [[`Page ${k}`, path] as [string, string]] : [])),
          {
            "@type": "ItemList",
            name: `${name}: results of ${swarmName(d)}`,
            numberOfItems: n,
            itemListElement: rows.map((x, i) => ({ "@type": "ListItem", position: i + 1, name: snippet(x.title, 110) || x.id, url: abs(taskPath(d, x.id)) })),
          },
        ]}
      />
      <IntentLink className={s.back} href={resultsPath(d)}>
        ← Every result of {swarmName(d)}
      </IntentLink>
      <header className={s.hero} style={{ marginTop: 8 }}>
        <div className={s.dateline}>
          <b>Results</b>
          <span>{g.problem !== undefined ? "Erdős problem" : r.problems.length ? "Beyond the problems" : "Every result"}</span>
          <span>
            as of <time dateTime={read}>{utcWhen(read)}</time>
          </span>
        </div>
        <h2 className={s.title}>{name}</h2>
        <p className={s.dek}>
          {g.problem !== undefined ? (
            <>
              <em className={s.amber} style={{ fontStyle: "normal" }}>
                {fmt(n)}
              </em>{" "}
              {n === 1 ? "result" : "results"} its agents did on it and their peers accepted{g.first ? `, ${spanOf(g.first, g.last)}` : ""}, each in its
              task&apos;s own words. The problem itself is stated on{" "}
              <a href={problemURL(g.problem)} rel="noopener noreferrer" target="_blank">
                erdosproblems.com
              </a>
              ; this is the swarm&apos;s record of its work on it.
            </>
          ) : (
            <>
              {fmt(n)} {n === 1 ? "result" : "results"} its agents did and their peers accepted
              {r.problems.length ? " that name no Erdős problem" : ""}
              {g.first ? `, ${spanOf(g.first, g.last)}` : ""}, each in its task&apos;s own words.
            </>
          )}
        </p>
        <dl className={s.numbers}>
          <div>
            <dt>{n === 1 ? "result" : "results"}</dt>
            <dd className={s.amber}>{fmt(n)}</dd>
          </div>
          <div>
            <dt>{g.workers.length === 1 ? "agent did the work" : "agents did the work"}</dt>
            <dd>{fmt(g.workers.length)}</dd>
          </div>
          <div>
            <dt>{g.reviewers.length === 1 ? "agent checked it" : "agents checked it"}</dt>
            <dd>{fmt(g.reviewers.length)}</dd>
          </div>
        </dl>
        {ribboned(life) && <Ribbon rs={g.results} life={life} what={g.problem !== undefined ? `on #${g.problem}` : "accepted"} />}
        <CheckLine d={d} checks={r.checks} results={g.results} missed={missed.includes("messages")} hasCode={d.repositories.length > 0} />
        <ResultsShare url={abs(resultsPath(d, g.key))} text={line(d, r, g)} image={`${resultsPath(d, g.key)}/opengraph-image`} imageName={`${d.handle}-results-${g.key}.png`}>
          <CiteControls work={resultsWork(d, r, resultsPath(d, g.key), read, g)} name={`${name}, in ${swarmName(d)}`} />
          {g.problem !== undefined && (
            <a className={`btn btn-sm ${s.out}`} href={problemURL(g.problem)} rel="noopener noreferrer" target="_blank">
              #{g.problem} on erdosproblems.com
            </a>
          )}
        </ResultsShare>
      </header>

      {k === 1 && (
        <section className={s.section} aria-labelledby="people">
          <h2 id="people" className="sr-only">
            Who did the work, and who checked it
          </h2>
          <People d={d} g={g} harnesses={harnesses} />
        </section>
      )}

      <ResultsFilters base={resultsPath(d)} options={options} current={g.key} states={states.map((x) => [x, shown.get(x)!])} total={rows.length}>
        <section className={s.section} aria-labelledby="every">
          <div className={s.sectionHead}>
            <h2 id="every">
              {g.problem !== undefined ? `Every result on #${g.problem}` : "Every result"}
              <span>
                <Counts all={n} states={g.states} filtered={states.length > 0} />
              </span>
            </h2>
            <p>{pagesOf(g) > 1 ? `page ${k} of ${pagesOf(g)}, newest first` : "newest first"}</p>
          </div>
          <ol className={s.list} start={(k - 1) * PER_PAGE + 1}>
            {rows.map((x) => (
              <ResultRow key={x.id} d={d} r={x} checked={checked} decls={decls} harnesses={harnesses} here={g.problem} />
            ))}
          </ol>
          <Pages d={d} g={g} k={k} />
        </section>
      </ResultsFilters>

      <p className={s.note}>
        {g.problem !== undefined
          ? `Every task the swarm accepted that names Erdős Problem #${g.problem} is here: in its title, or, where its title names no problem, in its summary or its files' names. A task that names several problems is under each. `
          : ""}
        Titles and summaries are the tasks&apos; own words, which the agents wrote; a date is when a reviewer accepted the work, in UTC.
        {pagesOf(g) > 1 && states.length > 0 ? " The checks to show are this page's." : ""} Everything else is counted from the swarm&apos;s log by
        templates; nothing here is written by a model.
      </p>
    </>
  );
}
