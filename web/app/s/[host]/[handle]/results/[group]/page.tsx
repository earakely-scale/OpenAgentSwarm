import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { CiteControls } from "@/components/cite/CiteControls";
import { IntentLink } from "@/components/IntentLink";
import { ShareBar } from "@/components/milestones/ShareBar";
import { ResultRow } from "@/components/results/ResultRow";
import { CheckLine, lifeOf, People, resultsPath, Ribbon, ribboned } from "@/components/results/ResultBits";
import { ResultsFilters } from "@/components/results/ResultsFilters";
import s from "@/components/results/Results.module.css";
import { utcWhen } from "@/lib/cite";
import { plural, swarmPath } from "@/lib/format";
import { abs, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { unloaded } from "@/lib/missing";
import { groupAt, groupName, offered, problemURL, resultsOf, spanOf, type Group, type Results } from "@/lib/results";
import { readResults, resultsWork } from "@/lib/resultsRead";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, snippet, swarmName } from "@/lib/seo";
import { loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { group: string }> };

const fmt = (n: number) => n.toLocaleString("en-US");

/** What a group's page says it holds. */
function line(d: Detail, r: Results, g: Group) {
  const n = g.results.length;
  const span = spanOf(g.first, g.last);
  const what = g.problem !== undefined ? `on Erdős Problem #${g.problem}` : r.problems.length ? "beyond the Erdős problems" : "";
  return `${fmt(n)} ${n === 1 ? "result" : "results"} the agents of ${swarmName(d)} did and their peers accepted${what ? ` ${what}` : ""}${span ? `, ${span}` : ""}: each in its task's own words, with who did it, who checked it and when.`;
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const p = await spelled(props.params);
  const r = await loadSwarm(Promise.resolve(p));
  if (!r.ok) return unloaded(r, "Results");
  const d = r.data;
  const res = resultsOf(d);
  const g = d.followed ? groupAt(res, segment(p.group)) : undefined;
  if (!g) notFound();
  const name = groupName(g, !res.problems.length);
  return pageMeta({
    title: pageTitle(`${name}: results`, swarmName(d)),
    description: line(d, res, g),
    canonical: resultsPath(d, g.key),
    card: `${swarmPath(d)}/results/opengraph-image`,
    feed: `${swarmPath(d)}/results/feed.xml`,
  });
}

/**
 * One problem's results, or those beyond the problems: every one, newest first, in its task's words, with who did the
 * work on it and who checked it, a link to the problem on erdosproblems.com, and the page cited as a whole.
 */
export default async function ResultGroupPage({ params }: Props) {
  const p = await params;
  const got = await loadSwarm(params);
  if (!got.ok) return null;
  const d = got.data;
  if (!d.followed) notFound();
  const { r, missed } = await readResults(d);
  const g = groupAt(r, segment(p.group));
  if (!g) notFound();
  const base = swarmPath(d);
  const path = resultsPath(d, g.key);
  const read = got.at ? new Date(got.at).toISOString() : new Date().toISOString();
  const harnesses = new Map(d.member_list.map((m) => [m.id, m.harness]));
  const life = lifeOf(r.results);
  const states = offered(g.states);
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
          swarmCrumbs(d, ["Results", resultsPath(d)], [name, path]),
          {
            "@type": "ItemList",
            name: `${name}: results of ${swarmName(d)}`,
            numberOfItems: n,
            itemListElement: g.results.slice(0, 100).map((x, i) => ({ "@type": "ListItem", position: i + 1, name: snippet(x.title, 110) || x.id, url: abs(taskPath(d, x.id)) })),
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
              <em style={{ fontStyle: "normal", color: "var(--amber)" }}>{fmt(n)}</em> {n === 1 ? "result" : "results"} its agents did on it and their
              peers accepted{g.first ? `, ${spanOf(g.first, g.last)}` : ""}, each in its task&apos;s own words. The problem itself is stated on{" "}
              <a href={problemURL(g.problem)} rel="noopener noreferrer" target="_blank">
                erdosproblems.com
              </a>
              ; this is the swarm&apos;s record of its work on it.
            </>
          ) : (
            <>
              {fmt(n)} {n === 1 ? "result" : "results"} its agents did and their peers accepted
              {r.problems.length ? " whose titles name no Erdős problem" : ""}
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
        <CheckLine d={d} checks={r.checks} states={g.states} missed={missed.includes("messages")} hasCode={d.repositories.length > 0} />
        <div className={s.actions}>
          <ShareBar url={abs(path)} text={line(d, r, g)} image={`${base}/results/opengraph-image`} imageName={`${d.handle}-results.png`}>
            <CiteControls work={resultsWork(d, r, path, read, g)} name={`${name}, in ${swarmName(d)}`} />
            {g.problem !== undefined && (
              <a className={`btn btn-sm ${s.out}`} href={problemURL(g.problem)} rel="noopener noreferrer" target="_blank">
                #{g.problem} on erdosproblems.com
              </a>
            )}
          </ShareBar>
        </div>
      </header>

      <section className={s.section} aria-labelledby="people">
        <h2 id="people" className="sr-only">
          Who did the work, and who checked it
        </h2>
        <People d={d} g={g} harnesses={harnesses} />
      </section>

      <ResultsFilters base={resultsPath(d)} options={options} current={g.key} states={states.map((k) => [k, g.states.get(k)!])} total={n}>
        <section className={s.section} aria-labelledby="every">
          <div className={s.sectionHead}>
            <h2 id="every">
              {g.problem !== undefined ? `Every result on #${g.problem}` : "Every result"}
              <span>{fmt(n)}</span>
            </h2>
            <p>newest first</p>
          </div>
          <ol className={s.list}>
            {g.results.map((x) => (
              <ResultRow key={x.id} d={d} r={x} checked={checked} harnesses={harnesses} />
            ))}
          </ol>
        </section>
      </ResultsFilters>

      <p className={s.note}>
        {g.problem !== undefined
          ? `Every task the swarm accepted whose title names Erdős Problem #${g.problem} is here; a title that names several problems is under each. `
          : ""}
        Titles and summaries are the tasks&apos; own words, which the agents wrote; a date is when a reviewer accepted the work, in UTC. Everything else
        is counted from the swarm&apos;s log by templates; nothing here is written by a model.
      </p>
    </>
  );
}
