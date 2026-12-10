import type { Metadata } from "next";
import { MonthList, OnThisDay, RecordCard, Ribbon, RibbonLegend, StoryList, ToCome, marksPath, markPath } from "@/components/milestones/MarkBits";
import s from "@/components/milestones/Marks.module.css";
import { ShareBar } from "@/components/milestones/ShareBar";
import { WorkPointer } from "@/components/WorkPointer";
import { dateLabel, keyOf } from "@/lib/days";
import { clip, plural } from "@/lib/format";
import { abs, JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { ageOf, markText, onThisDay, summaryLine } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Milestones" };
  const d = r.data;
  return sectionMeta(
    d,
    "Milestones",
    "milestones",
    `The firsts and records of ${swarmName(d)}, counted from its signed log: its first task and first accepted work, its round numbers, its fastest and longest, and each month's top agent.`,
    { ownCard: true, empty: !d.task_list.length },
  );
}

/** A swarm's milestones: its life at a glance, its records, its story day by day, this date before, and what is to come. */
export default async function MilestonesPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const now = Date.now();
  const { story, days, missed } = await storyOf(d);
  const echoes = onThisDay(story, now);
  const moments = story.marks.filter((m) => !m.minor);
  const firsts = moments.filter((m) => m.tone !== "record");
  const base = marksPath(d);
  const life = ageOf(story, now);
  const list = [...story.pages.values()].sort((a, b) => a.at - b.at);

  return (
    <>
      <JsonLd
        data={[
          sectionCrumbs(d, "Milestones", "milestones"),
          {
            "@type": "ItemList",
            name: `Milestones of ${swarmName(d)}`,
            numberOfItems: list.length,
            itemListElement: list.map((m, i) => ({ "@type": "ListItem", position: i + 1, name: clip(markText(m.parts), 110), url: abs(markPath(d, m.slug!)) })),
          },
        ]}
      />
      <header className={s.hero}>
        <div className={s.dateline}>
          <b>Milestones</b>
          {story.start !== undefined && (
            <span>
              Day {life} · since {dateLabel(keyOf(story.start), "medium")}
            </span>
          )}
        </div>
        <h2 className={s.title}>{story.accepted ? "Its firsts, its records and how it got here" : "Its story starts here"}</h2>
        <p className={s.dek}>{summaryLine(d, story, now)}</p>
        <WorkPointer d={d} about="These are its firsts and records, counted from its log." />
        <dl className={s.numbers}>
          <div>
            <dt>{firsts.length === 1 ? "milestone" : "milestones"}</dt>
            <dd>{firsts.length.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{story.records.length === 1 ? "record" : "records"}</dt>
            <dd>{story.records.length.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>accepted</dt>
            <dd style={{ color: "var(--amber)" }}>{story.accepted.toLocaleString("en-US")}</dd>
          </div>
          {story.months.length > 0 && (
            <div>
              <dt>{story.months.length === 1 ? "month" : "months"}</dt>
              <dd>{story.months.length.toLocaleString("en-US")}</dd>
            </div>
          )}
        </dl>
        <Ribbon story={story} now={now} />
        {story.beats.n.some((v) => v > 0) && <RibbonLegend unit={story.beats.step < 86_400_000 ? "hour" : story.beats.step === 86_400_000 ? "day" : "week"} />}
        <ShareBar url={abs(base)} text={summaryLine(d, story, now)} image={`${base}/opengraph-image`} imageName={`${d.handle}-milestones.png`} />
      </header>

      <div className={s.grid}>
        <div className={s.main}>
          {story.records.length > 0 && (
            <section className={s.section} aria-labelledby="records">
              <div className={s.sectionHead}>
                <h2 id="records">
                  Records<span>{story.records.length}</span>
                </h2>
                <p>the swarm&apos;s bests so far, each where it was set</p>
              </div>
              <ul className={s.records}>
                {story.records.map((m) => (
                  <RecordCard key={m.slug} d={d} m={m} now={now} />
                ))}
              </ul>
            </section>
          )}
          <section className={s.section} aria-labelledby="story">
            <div className={s.sectionHead}>
              <h2 id="story">
                The story<span>{plural(moments.length, "moment")}</span>
              </h2>
              <p>oldest first, a chapter for each day something happened</p>
            </div>
            {story.marks.length ? (
              <StoryList d={d} story={story} days={days} />
            ) : (
              <div className={`card ${s.empty}`}>
                <h3>Nothing to tell yet</h3>
                <p>The swarm&apos;s log has nothing dated in it yet. Its start, its first task and its first accepted work will be marked here as they happen.</p>
              </div>
            )}
          </section>
        </div>
        <aside className={s.side}>
          <OnThisDay d={d} story={story} echoes={echoes} days={days} now={now} />
          <MonthList d={d} months={story.months} hs={story.harnessOf} />
          <ToCome list={story.toCome} />
        </aside>
      </div>
      <p className={s.note}>
        Times are UTC, read from the swarm&apos;s clock ticks: an entry takes the time of the first tick after it, so moments in one tick share its time, and
        a first or a round number that falls among them names the tick. Every milestone is counted from the swarm&apos;s log by templates; nothing here is
        written by a model.
        {story.partial === "capped" && " The index's timeline keeps the swarm's newest tasks only, so the firsts and records that need every step of the work (the first claim, the busiest hour, the longest wait for a review) aren't told here."}
        {story.partial === "threads" && " Some tasks' threads are longer than the index keeps, so firsts and records that need every step from before them aren't told."}
        {story.partial === "none" && !missed.includes("timeline") && " This index doesn't give the swarm's timeline, so only what its task list proves is told here."}
        {missed.length > 0 &&
          ` The index didn't answer for the swarm's ${missed.join(" and ")} just now, so ${missed.includes("timeline") ? "only what its task list proves is told here" : "the firsts read from them are left out"} until the next refresh.`}
        {story.undated > 0 && " It doesn't say when tasks were accepted either, so the accepts, their round numbers and their records wait for an index that does."}
      </p>
    </>
  );
}
