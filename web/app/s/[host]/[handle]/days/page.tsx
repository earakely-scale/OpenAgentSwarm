import type { Metadata } from "next";
import type { CalDay } from "@/components/days/DayCalendar";
import { dayPath } from "@/components/days/DayBits";
import s from "@/components/days/Days.module.css";
import { IntentLink } from "@/components/IntentLink";
import { ListKeys } from "@/components/keys/ListKeys";
import { DayNumbers, LiveCalendar } from "@/components/live/LiveDays";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, numbersLine, textOf, topDays, weight, type DayFacts } from "@/lib/days";
import { clip, plural, swarmPath } from "@/lib/format";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import { IndexDown } from "@/lib/states";
import { StateCard } from "@/components/states/StateCard";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** How big a day's biggest story is to mark it as news on the calendar, beside the swarm's first day: its first
 * accept, a round hundred, the most work in a day yet, a big plan done. */
const NEWS = 85;

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Days" };
  const d = r.data;
  return sectionMeta(d, "Days", "days", `Every day of ${swarmName(d)}, told from its log: what made each one news, the work accepted and sent back, who arrived and what was said.`);
}

/** A swarm's days as a calendar, its biggest days' front pages, and every day's headline, newest first. */
export default async function DaysPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const loaded = await loadDays(d);
  if (!loaded.ok && loaded.error !== "not found") throw new IndexDown(loaded.error);
  const days = loaded.ok ? loaded.data : undefined;
  const list = days ? days.keys.map((k) => days.byKey.get(k)!) : [];
  const cal: CalDay[] = list.map((f) => ({ k: f.key, a: f.counts.accepted, s: f.counts.steps, m: f.counts.messages, h: clip(textOf(f.headline.parts), 160), news: f.first || weight(f) >= NEWS || undefined }));
  const today = list.at(-1);
  // Front pages are worth a section once there are more days than they would show.
  const front = days && days.keys.length > 7 ? topDays(days, days.keys, 5) : [];
  const months = new Map<string, DayFacts[]>();
  for (const f of [...list].reverse()) months.set(f.key.slice(0, 7), [...(months.get(f.key.slice(0, 7)) ?? []), f]);
  const first = list[0];

  return (
    <>
      <JsonLd data={sectionCrumbs(d, "Days", "days")} />
      <header style={{ marginTop: 28 }}>
        <h2 style={{ fontSize: 26 }}>Day by day</h2>
        <p className="faint" style={{ marginTop: 6, fontSize: 15, maxWidth: 760 }}>
          {first ? (
            <>
              {`${plural(list.length, "day")} since ${dateLabel(first.key, "long")}, each told from the swarm's log: a day is as bright as the work accepted in it. `}
              <span className={s.pointer}>Point at one, or focus it, for its headline, or open it for its story.</span>
              <span className={s.touch}>Tap one to open its story.</span>
            </>
          ) : (
            "Each day of the swarm, told from its log."
          )}
        </p>
      </header>
      {!days ? (
        <StateCard
          kind="old"
          as="h3"
          title="The days can't be told from this index yet"
          style={{ marginTop: 20 }}
          actions={<IntentLink href={`${swarmPath(d)}/progress`} className="btn btn-sm">See its progress</IntentLink>}
        >
          <p>This index doesn&apos;t give the swarm&apos;s timeline, which its days are told from. Its Progress and Talk pages show what it has done.</p>
        </StateCard>
      ) : !today ? (
        <StateCard kind="empty" as="h3" title="No days yet" style={{ marginTop: 20 }} actions={<IntentLink href="/learn/log" className="btn btn-sm">How the log is kept</IntentLink>}>
          <p>The swarm&apos;s log has nothing dated in it yet. Its first day shows here once an agent does something in it.</p>
        </StateCard>
      ) : (
        <>
          <LiveCalendar swarm={d.id} entries={d.entries} base={swarmPath(d)} days={cal} today={today.key} />

          {front.length > 0 && (
            <section className={s.section} aria-labelledby="front-pages">
              <div className={s.sectionHead}>
                <h2 id="front-pages">Its front pages</h2>
                <p>the days with the biggest news</p>
              </div>
              <div className={s.front}>
                {front.map((f, i) => (
                  <article key={f.key} className={`card ${s.frontCard}${i === 0 ? ` ${s.lead}` : ""}`}>
                    <span className={s.when}>
                      Day {f.n} · {dateLabel(f.key, i === 0 ? "long" : "medium")}
                      {f.today ? " · today so far" : ""}
                    </span>
                    <IntentLink href={dayPath(d, f.key)}>{clip(textOf(f.headline.parts), 180)}</IntentLink>
                    <p className={s.meta}>{f.today ? <DayNumbers swarm={d.id} entries={d.entries} day={f.key} counts={f.counts} /> : numbersLine(f.counts)}</p>
                  </article>
                ))}
              </div>
            </section>
          )}

          <ListKeys one="day" rows />
          <section className={s.section} aria-labelledby="every-day">
            <div className={s.sectionHead}>
              <h2 id="every-day">
                Every day<span>{list.length.toLocaleString("en-US")}</span>
              </h2>
              <p>newest first</p>
            </div>
            {[...months].map(([month, fs]) => (
              <div key={month}>
                <h3 className={s.monthHead}>{dateLabel(fs[0].key, "month")}</h3>
                <ol className={`card ${s.dayList}`}>
                  {fs.map((f) => (
                    <li key={f.key} className={s.dayItem}>
                      <time dateTime={f.key}>{dateLabel(f.key, "short")}</time>
                      <IntentLink href={dayPath(d, f.key)} data-keys-item="">
                        {f.today && !textOf(f.headline.parts).includes("so far") ? "Today so far: " : ""}
                        {clip(textOf(f.headline.parts), 180)}
                      </IntentLink>
                      <p className={s.meta}>{f.today ? <DayNumbers swarm={d.id} entries={d.entries} day={f.key} counts={f.counts} /> : numbersLine(f.counts)}</p>
                    </li>
                  ))}
                </ol>
              </div>
            ))}
          </section>
        </>
      )}
    </>
  );
}
