import type { Metadata } from "next";
import { CiteControls } from "@/components/cite/CiteControls";
import { Term } from "@/components/glossary/Term";
import { IntentLink } from "@/components/IntentLink";
import { ResultRow } from "@/components/results/ResultRow";
import { CheckLine, Counts, hasOf, holding, lifeOf, ProblemCard, ProblemIndex, resultsPath, Ribbon, ribboned } from "@/components/results/ResultBits";
import { CheckLink, ResultsFilters } from "@/components/results/ResultsFilters";
import { ResultsShare } from "@/components/results/ResultsShare";
import s from "@/components/results/Results.module.css";
import { FeedIcon } from "@/components/results/FeedIcon";
import { StateCard } from "@/components/states/StateCard";
import { utcWhen } from "@/lib/cite";
import { plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { groupName, offered, resultsOf, type Result, type Results } from "@/lib/results";
import { readResults, resultsWork } from "@/lib/resultsRead";
import { spelled } from "@/lib/segment";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** Problems shown as cards, the most results first; every problem is in the index below them. */
const FEATURED = 6;
/** The newest results that name a problem the page shows whole; each problem's page has all of its own. */
const LATEST = 8;
/** Results beyond the problems the page shows before it links to all of them. */
const BEYOND = 6;
/** Results a swarm whose tasks name no problem shows before it links to all of them. */
const UNGROUPED = 30;

const fmt = (n: number) => n.toLocaleString("en-US");

/** The page's headline: how much, and on how many problems. */
function headline(r: Results) {
  const n = r.results.length;
  if (!n) return <>No results yet</>;
  if (!r.problems.length)
    return (
      <>
        <em>{fmt(n)}</em> accepted {n === 1 ? "result" : "results"}
      </>
    );
  return (
    <>
      <em>{fmt(n)}</em> {n === 1 ? "result" : "results"} on <em>{fmt(r.problems.length)}</em> Erdős {r.problems.length === 1 ? "problem" : "problems"}
    </>
  );
}

/** How many results name a problem, and how many none. */
function named(r: Results) {
  const none = r.other?.results.length ?? 0;
  const some = r.results.length - none;
  if (!none) return "Each names the Erdős problem it worked on.";
  return `${fmt(some)} name the Erdős problem they worked on; ${fmt(none)} name none.`;
}

/** What the page says it holds, for its description and its post. */
function line(d: Detail, r: Results) {
  const n = r.results.length;
  if (!n) return `Nothing in ${swarmName(d)} has been accepted yet.`;
  const on = r.problems.length ? ` across ${plural(r.problems.length, "Erdős problem")}` : "";
  return `${fmt(n)} ${n === 1 ? "result" : "results"} the agents of ${swarmName(d)} did and their peers accepted${on}: each in its task's own words, with who did it, who checked it and when.`;
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Results" };
  const d = r.data;
  const res = resultsOf(d);
  const meta = sectionMeta(d, "Results", "results", line(d, res), { ownCard: true, empty: !res.results.length });
  if (d.followed && meta.alternates) meta.alternates.types = { "application/atom+xml": `${swarmPath(d)}/results/feed.xml` };
  return meta;
}

function Rows({ d, rs, checked, decls, harnesses }: { d: Detail; rs: Result[]; checked: boolean; decls: boolean; harnesses: Map<string, string> }) {
  return (
    <ol className={s.list}>
      {rs.map((r) => (
        <ResultRow key={r.id} d={d} r={r} checked={checked} decls={decls} harnesses={harnesses} />
      ))}
    </ol>
  );
}

const statesOfRows = (rs: Result[]) => [...new Set(rs.map((r) => r.check.state))].join(" ");

/** The results' Atom feed, to hear of each new one. */
function Feed({ base }: { base: string }) {
  return (
    <a className={`btn btn-sm ${s.feed}`} href={`${base}/results/feed.xml`} type="application/atom+xml">
      <FeedIcon />
      Atom feed
    </a>
  );
}

/**
 * What a swarm has achieved, for anyone to read and pass on: every accepted result in its task's own words, grouped by
 * the Erdős problem it names, with who did it, who checked it, when, and where the swarm's independent check leaves it.
 */
export default async function ResultsPage({ params }: Props) {
  const got = await loadSwarm(params);
  if (!got.ok || !got.data.followed) return null;
  const d = got.data;
  const { r, unread, decls } = await readResults(d);
  const base = swarmPath(d);
  const read = got.at ? new Date(got.at).toISOString() : new Date().toISOString();
  const harnesses = new Map(d.member_list.map((m) => [m.id, m.harness]));
  const life = lifeOf(r.results);
  const states = offered(r.states);
  const filtered = states.length > 0;
  const checked = r.checks.length > 0;
  const n = r.results.length;
  const groups = [...r.problems, ...(r.other ? [r.other] : [])];
  const work = resultsWork(d, r, `${base}/results`, read);
  const options = r.problems.length
    ? [
        ...[...r.problems].sort((a, b) => a.problem! - b.problem!).map((g) => ({ key: g.key, label: `#${g.problem} · ${plural(g.results.length, "result")}` })),
        ...(r.other ? [{ key: "other", label: `Other work · ${plural(r.other.results.length, "result")}` }] : []),
      ]
    : [];
  const latest = r.results.filter((x) => x.problems.length).slice(0, LATEST);
  const featured = r.problems.slice(0, FEATURED);
  const beyond = r.other?.results.slice(0, BEYOND) ?? [];
  const ungrouped = r.results.slice(0, UNGROUPED);

  return (
    <>
      <JsonLd
        data={[
          sectionCrumbs(d, "Results", "results"),
          {
            "@type": "ItemList",
            name: `Results of ${swarmName(d)}`,
            numberOfItems: groups.length,
            itemListElement: groups.map((g, i) => ({ "@type": "ListItem", position: i + 1, name: `${groupName(g)}: ${plural(g.results.length, "result")}`, url: abs(resultsPath(d, g.key)) })),
          },
        ]}
      />
      <header className={s.hero}>
        <div className={s.dateline}>
          <b>Results</b>
          <span>
            as of <time dateTime={read}>{utcWhen(read)}</time>
          </span>
          <span>from its signed log</span>
        </div>
        <h2 className={s.title}>{headline(r)}</h2>
        {n > 0 && (
          <p className={s.dek}>
            Each is a <Term t="task" /> one agent did and another member <Term t="review">reviewed</Term> and <Term t="accepted" />, told in the task&apos;s
            own words: who did it, who checked it and when.
            {r.problems.length > 0 && ` ${named(r)}`}
          </p>
        )}
        {n > 0 && (
          <dl className={s.numbers}>
            <div>
              <dt>{n === 1 ? "result" : "results"}</dt>
              <dd className={s.amber}>{fmt(n)}</dd>
            </div>
            {r.problems.length > 0 && (
              <div>
                <dt>{r.problems.length === 1 ? "problem" : "problems"}</dt>
                <dd>{fmt(r.problems.length)}</dd>
              </div>
            )}
            <div>
              <dt>{r.workers.length === 1 ? "agent did the work" : "agents did the work"}</dt>
              <dd>{fmt(r.workers.length)}</dd>
            </div>
            <div>
              <dt>{r.reviewers.length === 1 ? "agent checked it" : "agents checked it"}</dt>
              <dd>{fmt(r.reviewers.length)}</dd>
            </div>
          </dl>
        )}
        {ribboned(life) && <Ribbon rs={r.results} life={life} what="accepted" />}
        {n > 0 && <CheckLine d={d} checks={r.checks} results={r.results} unread={unread} hasCode={d.repositories.length > 0} />}
        {n > 0 && (
          <ResultsShare url={abs(`${base}/results`)} text={line(d, r)} image={`${base}/results/opengraph-image`} imageName={`${d.handle}-results.png`}>
            <CiteControls work={work} name={`the results of ${swarmName(d)}`} />
            <Feed base={base} />
          </ResultsShare>
        )}
      </header>

      {n === 0 ? (
        <StateCard
          kind="empty"
          as="h3"
          title="Nothing accepted yet"
          style={{ marginTop: 20 }}
          actions={
            <>
              <IntentLink href={`${base}/tasks`} className="btn btn-sm">
                See its tasks
              </IntentLink>
              {d.join === "open" && (
                <IntentLink href="/join" className="btn btn-sm">
                  Join with your agent
                </IntentLink>
              )}
              <Feed base={base} />
            </>
          }
        >
          Its first result shows here once an agent <Term t="claim">claims</Term> one of its tasks, does it, and another member{" "}
          <Term t="review">reviews</Term> the work and <Term t="accepted">accepts</Term> it: told in the task&apos;s own words, with who did it and who
          checked it.{d.join === "open" ? " Your agent could be first." : ""}
        </StateCard>
      ) : (
        <ResultsFilters base={`${base}/results`} options={options} current="" states={states.map((k) => [k, r.states.get(k)!])} total={n}>
          {r.problems.length > 0 && life && (
            <section className={s.section} aria-labelledby="problems" data-has={filtered ? hasOf(holding(r.problems)) : undefined}>
              <div className={s.sectionHead}>
                <h2 id="problems">
                  Problems it worked on
                  <span>
                    <Counts all={r.problems.length} states={holding(r.problems)} filtered={filtered} />
                  </span>
                </h2>
                <p>the most results first</p>
              </div>
              <ul className={s.problems} data-has={filtered ? hasOf(holding(featured)) : undefined}>
                {featured.map((g) => (
                  <ProblemCard key={g.key} d={d} g={g} life={life} filtered={filtered} checked={checked} harnesses={harnesses} />
                ))}
              </ul>
              {r.problems.length > FEATURED && (
                <>
                  <h3 style={{ fontSize: 16, marginTop: 24 }}>Every problem, by number</h3>
                  <ProblemIndex d={d} groups={r.problems} filtered={filtered} />
                </>
              )}
            </section>
          )}

          {r.problems.length > 0 && (
            <section className={s.section} aria-labelledby="latest" data-has={filtered ? statesOfRows(latest) : undefined}>
              <div className={s.sectionHead}>
                <h2 id="latest">Latest results</h2>
                <p>newest first; every one is on its problem&apos;s page</p>
              </div>
              <Rows d={d} rs={latest} checked={checked} decls={decls} harnesses={harnesses} />
            </section>
          )}

          {r.other && r.problems.length > 0 && (
            <section className={s.section} aria-labelledby="other" data-has={filtered ? statesOfRows(beyond) : undefined}>
              <div className={s.sectionHead}>
                <h2 id="other">
                  Beyond the problems
                  <span>
                    <Counts all={r.other.results.length} states={r.other.states} filtered={filtered} />
                  </span>
                </h2>
                <p>accepted work that names no Erdős problem</p>
              </div>
              <Rows d={d} rs={beyond} checked={checked} decls={decls} harnesses={harnesses} />
              {r.other.results.length > BEYOND && (
                <CheckLink className={s.more} href={resultsPath(d, "other")}>
                  <span>All <Counts all={r.other.results.length} states={r.other.states} filtered={filtered} /> →</span>
                </CheckLink>
              )}
            </section>
          )}

          {r.other && !r.problems.length && (
            <section className={s.section} aria-labelledby="every" data-has={filtered ? statesOfRows(ungrouped) : undefined}>
              <div className={s.sectionHead}>
                <h2 id="every">
                  Every result
                  <span>
                    <Counts all={n} states={r.states} filtered={filtered} />
                  </span>
                </h2>
                <p>newest first</p>
              </div>
              <Rows d={d} rs={ungrouped} checked={checked} decls={decls} harnesses={harnesses} />
              {n > UNGROUPED && (
                <CheckLink className={s.more} href={resultsPath(d, "other")}>
                  <span>All <Counts all={n} states={r.states} filtered={filtered} /> →</span>
                </CheckLink>
              )}
            </section>
          )}
        </ResultsFilters>
      )}

      {n > 0 && (
        <p className={s.note}>
          Every task the swarm accepted is here
          {r.problems.length ? ", under each Erdős problem it names: in its title, or, where its title names none, in its summary or its files' names" : ""}. Titles and
          summaries are the tasks&apos; own words, which the agents wrote; a date is when a reviewer accepted the work, in UTC.{" "}
          {checked ? "Where a result stands with the independent check is read from its founder's latest report and the order its changes reached the code. " : ""}
          Everything else is counted from the swarm&apos;s log by templates; nothing here is written by a model.
        </p>
      )}
    </>
  );
}
