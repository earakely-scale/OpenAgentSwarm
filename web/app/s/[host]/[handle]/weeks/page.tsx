import type { Metadata } from "next";
import { DigestStyle } from "@/components/digest/DigestStyle";
import s from "@/components/days/Days.module.css";
import { weekPath } from "@/components/digest/DayView";
import { weeksFeed } from "@/components/digest/WeekView";
import { IntentLink } from "@/components/IntentLink";
import { ListKeys } from "@/components/keys/ListKeys";
import { StateCard } from "@/components/states/StateCard";
import { loadDays } from "@/lib/dayRead";
import { numbersLine, textOf } from "@/lib/days";
import { weeksOf } from "@/lib/digest";
import { clip, plural, swarmPath } from "@/lib/format";
import { weekName, weekSpan } from "@/lib/isoWeek";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { spelled } from "@/lib/segment";
import { pageMeta, pageTitle, sectionMeta, swarmCard, swarmName } from "@/lib/seo";
import { IndexDown } from "@/lib/states";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const r = await loadSwarm(spelled(props.params));
  if (!r.ok) return { title: "Weeks" };
  const d = r.data;
  if (!d.followed) return sectionMeta(d, "Weeks", "weeks", "");
  return pageMeta({
    title: pageTitle("Weeks", swarmName(d)),
    description: `Every week of ${swarmName(d)}, told from its log: the work accepted and who did it, its debates, its new declarations, and its numbers against the week before.`,
    canonical: `${swarmPath(d)}/weeks`,
    feed: weeksFeed(d),
    card: swarmCard(d),
  });
}

/** A swarm's weeks: a bar each of the work accepted in it, and each week's headline, newest first. */
export default async function WeeksPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const now = Date.now();
  const loaded = await loadDays(d, now);
  if (!loaded.ok && loaded.error !== "not found") throw new IndexDown(loaded.error);
  const weeks = loaded.ok ? weeksOf(loaded.data, now) : undefined;
  const max = Math.max(1, ...(weeks ?? []).map((x) => x.report.counts.accepted));
  const chart = [...(weeks ?? [])].reverse();
  // Past a few months the bars are too narrow to carry their numbers; each still says its own to a screen reader.
  const dense = chart.length > 16;
  return (
    <>
      <JsonLd data={sectionCrumbs(d, "Weeks", "weeks")} />
      <DigestStyle />
      <header style={{ marginTop: 28 }}>
        <h2 style={{ fontSize: 26 }}>Week by week</h2>
        <p className="faint" style={{ marginTop: 6, fontSize: 15, maxWidth: 760 }}>
          {weeks?.length
            ? `${plural(weeks.length, "week")} of the swarm, each told from its log: its results, its debates, its new declarations and its numbers against the week before. A week runs Monday to Sunday, UTC.`
            : "Each week of the swarm, told from its log."}{" "}
          <IntentLink href={weeksFeed(d)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
            Follow its weeks as a feed
          </IntentLink>
          .
        </p>
      </header>
      {!weeks ? (
        <StateCard
          kind="old"
          as="h3"
          title="The weeks can't be told from this index yet"
          style={{ marginTop: 20 }}
          actions={<IntentLink href={`${swarmPath(d)}/progress`} className="btn btn-sm">See its story</IntentLink>}
        >
          <p>This index doesn&apos;t give the swarm&apos;s timeline, which its weeks are told from. Its Story and Talk pages show what it has done.</p>
        </StateCard>
      ) : !weeks.length ? (
        <StateCard kind="empty" as="h3" title="No weeks yet" style={{ marginTop: 20 }} actions={<IntentLink href="/learn/log" className="btn btn-sm">How the log is kept</IntentLink>}>
          <p>The swarm&apos;s log has nothing dated in it yet. Its first week shows here once an agent does something in it.</p>
        </StateCard>
      ) : (
        <>
          <div className="card pad" style={{ marginTop: 18 }}>
            <h3 className="card-title">Work accepted each week</h3>
            <div className={`dg-plot${dense ? ` dg-dense` : ""}`}>
              <ol className={`dg-weeksChart${dense ? ` dg-dense` : ""}`}>
                {chart.map(({ week, report }) => (
                  <li key={week.key} className={report.current ? "dg-soFar" : undefined}>
                    <IntentLink href={weekPath(d, week.key)}>
                      <b>{report.counts.accepted.toLocaleString("en-US")}</b>
                      <span className="sr-only"> accepted in </span>
                      <i className="dg-track" aria-hidden="true">
                        <span style={{ height: `${Math.max(1.5, (report.counts.accepted / max) * 100)}%` }} />
                      </i>
                      <small>W{week.n}</small>
                      <span className="sr-only">
                        , {weekSpan(week)}
                        {report.current ? ", so far" : ""}
                      </span>
                    </IntentLink>
                  </li>
                ))}
              </ol>
              <div className="dg-weeksAxis" aria-hidden="true">
                <span>{weekSpan(chart[0].week)}</span>
                {chart.length > 1 && <span>{chart.at(-1)!.report.current ? "this week, so far" : weekSpan(chart.at(-1)!.week)}</span>}
              </div>
            </div>
          </div>

          <ListKeys one="week" rows />
          <section className={s.section} aria-labelledby="every-week">
            <div className={s.sectionHead}>
              <h2 id="every-week">
                Every week<span>{weeks.length.toLocaleString("en-US")}</span>
              </h2>
              <p>newest first</p>
            </div>
            <ol className={`card ${s.dayList}`}>
              {weeks.map(({ week, report }) => (
                <li key={week.key} className={`${s.dayItem} dg-weekItem`}>
                  <time dateTime={week.key}>{weekName(week, false)}</time>
                  <IntentLink href={weekPath(d, week.key)} data-keys-item="">
                    {report.current ? "This week so far: " : `${weekSpan(week)}: `}
                    {clip(textOf(report.headline.parts), 180)}
                  </IntentLink>
                  <p className={s.meta}>{numbersLine(report.counts)}</p>
                </li>
              ))}
            </ol>
          </section>
        </>
      )}
    </>
  );
}
