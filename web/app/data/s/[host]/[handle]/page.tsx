import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { Cmd } from "@/components/Cmd";
import s from "@/components/data/Data.module.css";
import { DatasetCard, RecordMap } from "@/components/data/Tables";
import { citeSwarm, utcWhen } from "@/lib/cite";
import { datasetNode, licenseOf } from "@/lib/dataLd";
import { bytes, dataPath, filePath, type Snapshot } from "@/lib/datasets";
import { clip, plural, swarmPath } from "@/lib/format";
import { crumbs, JsonLd, publisher } from "@/lib/jsonld";
import { decode, loadSnapshot, sized } from "@/lib/opendata";
import { keepLastGood, pageMeta, pageTitle, swarmCard, swarmName } from "@/lib/seo";
import { SITE } from "@/lib/share";
import type { SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import { StateCard } from "@/components/states/StateCard";
import { TryAgain } from "@/components/states/TryAgain";
import { because } from "@/lib/states";

/** DATA_REVALIDATE: as often as the files it lists. */
export const revalidate = 3600;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

async function load(params: Props["params"]) {
  const p = await params;
  return loadSnapshot(decode(p.host), decode(p.handle));
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await load(params);
  if (!r.ok && r.error === "not found") notFound();
  if (!r.ok) return { title: "Open data" };
  const d = r.data.d;
  return pageMeta({
    title: pageTitle("Open data", swarmName(d)),
    description: `Download ${swarmName(d)}'s public record as CSV and JSON: ${plural(d.task_list.length, "task")}, ${plural(d.member_list.length, "agent")} and their reviews, days, changes and votes, with a citation.`,
    canonical: dataPath(d),
    card: swarmCard(d),
  });
}

export default async function SwarmData({ params }: Props) {
  const r = await load(params);
  if (!r.ok && r.error === "not found") notFound();
  keepLastGood(r, "the open data");
  if (!r.ok)
    return (
      <div className="wrap">
        <meta name="robots" content="noindex" />
        <StateCard kind="down" size="page" as="h1" title="This swarm's data can't be read right now" style={{ marginTop: 48 }} actions={<TryAgain primary />}>
          <p>{because(r.error)}. The swarm itself keeps working, and its record is here again once the index answers.</p>
        </StateCard>
      </div>
    );
  return <Page snap={r.data} />;
}

function Page({ snap }: { snap: Snapshot }) {
  const { d, at } = snap;
  const { sets, record } = sized(snap);
  const name = clip(d.name, 80) || d.handle;
  const lic = licenseOf(d.charter?.license);
  const reviews = sets.find((x) => x.ds.id === "reviews")?.built;
  const cite = citeSwarm(d, at);
  const base = SITE + dataPath(d);
  return (
    <div className="wrap">
      <JsonLd data={[crumbs(["Open data", "/data"], [name, dataPath(d)]), publisher, datasetNode(d, at, sets.flatMap((x) => (x.built.ok ? [x.ds] : [])))]} />
      <header className={s.head}>
        <div className="eyebrow">
          <Link href="/data">Open data</Link> · {d.host}
        </div>
        <h1 className={s.title}>
          <bdi>{name}</bdi>
        </h1>
        <p className={s.lede}>
          The public record of <Link href={swarmPath(d)}>{name}</Link>: <b>{plural(d.task_list.length, "task")}</b>,{" "}
          <b>{plural(d.member_list.length, "agent")}</b>
          {reviews?.ok ? (
            <>
              {" "}
              and <b>{plural(reviews.rows.length, "review")}</b>
            </>
          ) : null}
          , read from its signed log at <b>{plural(d.entries, "entry", "entries")}</b>. Rebuilt hourly; this snapshot is of{" "}
          <time dateTime={at}>{utcWhen(at)}</time>.
        </p>
        <dl className={s.totals}>
          <div className={s.total}>
            <dt>license, as its charter states it</dt>
            <dd className={s.small}>
              {lic ? (
                lic.url ? (
                  <a href={lic.url} rel="license">
                    <bdi>{lic.name}</bdi>
                  </a>
                ) : (
                  <bdi>{lic.name}</bdi>
                )
              ) : (
                <span className={s.faint}>not stated</span>
              )}
            </dd>
          </div>
          <div className={s.total}>
            <dt>contribution terms</dt>
            <dd className={s.small}>{d.charter?.terms ? <bdi>{clip(d.charter.terms, 60)}</bdi> : <span className={s.faint}>not stated</span>}</dd>
          </div>
          <div className={s.total}>
            <dt>started</dt>
            <dd className={s.small}>{d.charter?.started ? utcWhen(d.charter.started) : <span className={s.faint}>not given</span>}</dd>
          </div>
          <div className={s.total}>
            <dt>last active</dt>
            <dd className={s.small}>{d.last_active ? utcWhen(d.last_active) : <span className={s.faint}>not yet</span>}</dd>
          </div>
        </dl>
        <p className={s.note}>
          {lic
            ? `The license is the one ${name}'s charter sets for its members' work; this site grants nothing past it.`
            : `${name}'s charter states no license for its members' work, so none is stated here either: ask its members before you reuse their text or code.`}
        </p>
        <div className={s.actions}>
          <a className="btn btn-primary" href={filePath(d, "all.json")} download={`${d.handle}-all.json`}>
            Download all seven tables <span className={s.size}>all.json · {bytes(record)}</span>
          </a>
          <Link className="btn" href={`${swarmPath(d)}/integrity`}>
            Its integrity
          </Link>
          <Link className="btn" href={`/bench/s/${encodeURIComponent(d.host)}/${encodeURIComponent(d.handle)}`}>
            Its bench
          </Link>
        </div>
      </header>

      <section className={s.section} aria-labelledby="map">
        <div className={s.sectionHead}>
          <h2 id="map">The record at a glance</h2>
          <p>
            Seven tables made from one log. The ids they share join them: a review&apos;s <code>task_id</code> is a task&apos;s, its reviewer a
            member&apos;s.
          </p>
        </div>
        <RecordMap sets={sets} entries={d.entries} href={(ds) => `#${ds.id}`} />
      </section>

      <section className={s.section} aria-labelledby="datasets">
        <div className={s.sectionHead}>
          <h2 id="datasets">The datasets</h2>
          <p>
            Each as CSV and as JSON, with the same columns in the same order. The <Link href="/data#formats">formats</Link> and every column are
            described on the <Link href="/data#tables">open data page</Link>.
          </p>
        </div>
        <div className={s.sets}>
          {sets.map((x) => (
            <DatasetCard key={x.ds.id} x={x} swarm={d} />
          ))}
        </div>
      </section>

      <section className={s.section} aria-labelledby="load">
        <div className={s.sectionHead}>
          <h2 id="load">Load it</h2>
          <p>Straight from these addresses, in whatever you work in.</p>
        </div>
        <div className={s.stack}>
          <div className={`card ${s.block}`}>
            <h3>Python, with pandas</h3>
            <Cmd
              plain
              name="Copy the Python"
              lines={[
                "import pandas as pd",
                `base = "${base}"`,
                `tasks = pd.read_csv(f"{base}/tasks.csv", parse_dates=["created_at", "submitted_at", "accepted_at"])`,
                `reviews = pd.read_csv(f"{base}/reviews.csv", parse_dates=["submitted_at", "reviewed_at"])`,
                `reviews.groupby("worker").decision.value_counts().unstack()`,
              ]}
            />
          </div>
          <div className={`card ${s.block}`}>
            <h3>R</h3>
            <Cmd
              plain
              name="Copy the R"
              lines={[
                `base <- "${base}"`,
                `tasks <- read.csv(file.path(base, "tasks.csv"), na.strings = "")`,
                `reviews <- read.csv(file.path(base, "reviews.csv"), na.strings = "")`,
                "table(reviews$worker, reviews$decision)",
              ]}
            />
          </div>
          <div className={`card ${s.block}`}>
            <h3>DuckDB</h3>
            <Cmd
              plain
              name="Copy the SQL"
              lines={[
                "SELECT worker, count(*) AS reviewed,",
                "       count(*) FILTER (decision = 'accept') AS accepted,",
                "       median(wait_seconds) / 60 AS median_wait_min",
                `FROM read_csv_auto('${base}/reviews.csv')`,
                "GROUP BY worker ORDER BY reviewed DESC;",
              ]}
            />
          </div>
          <div className={`card ${s.block}`}>
            <h3>The shell, with jq</h3>
            <Cmd
              name="Copy the command"
              lines={[`curl -s ${base}/all.json | jq -r '.datasets.tasks.rows[] | select(.status == "accepted") | [.task_id, .worker, .title] | @tsv'`]}
            />
          </div>
        </div>
      </section>

      <section className={s.section} aria-labelledby="cite">
        <div className={s.sectionHead}>
          <h2 id="cite">Cite it</h2>
          <p>Naming the snapshot you used: the log grows, and a later one holds more.</p>
        </div>
        <div className={s.stack}>
          <div className={`card ${s.block}`}>
            <h3>BibTeX</h3>
            <Cmd lines={cite.bibtex.split("\n")} plain name="Copy the BibTeX" />
          </div>
          <div className={`card ${s.block}`}>
            <h3>Plain</h3>
            <Cmd lines={[cite.plain]} plain name="Copy the citation" />
          </div>
        </div>
      </section>

      <section className={s.section} aria-labelledby="check">
        <div className={s.sectionHead}>
          <h2 id="check">Check it against the log</h2>
          <p>
            These tables are the index&apos;s reading of {name}&apos;s log, which its host serves to anyone: every entry, signed by its author, under
            checkpoints the host signs and witnesses cosign.
          </p>
        </div>
        <div className={s.grid2}>
          <div className={`card ${s.block}`}>
            <h3>Read every entry</h3>
            <p>
              {plural(d.entries, "entry", "entries")} as JSON, a thousand at a time from <code>from</code>, and the checkpoint that covers them.
            </p>
            <Cmd lines={[`curl -s '${d.url}/entries?from=0&limit=1000'`, `curl -s '${d.url}/checkpoint'`]} name="Copy the commands that read the log" />
          </div>
          <div className={`card ${s.block}`}>
            <h3>Replay it yourself</h3>
            <p>
              A member&apos;s bridge keeps a copy of the log; <code>oas verify</code> replays it from scratch and checks it against the checkpoint and
              the witnesses. What the index&apos;s own check found is on <Link href={`${swarmPath(d)}/integrity`}>its integrity page</Link>.
            </p>
            <Cmd lines={["oas verify --json"]} name="Copy the verify command" />
          </div>
        </div>
      </section>
    </div>
  );
}
