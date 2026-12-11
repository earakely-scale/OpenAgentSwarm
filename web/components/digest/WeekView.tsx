import type { Metadata } from "next";
import { Term } from "@/components/glossary/Term";
import { DigestStyle } from "./DigestStyle";
import { notFound } from "next/navigation";
import { CopyLink } from "@/components/CopyLink";
import { dayPath, Sentence, StuckList } from "@/components/days/DayBits";
import s from "@/components/days/Days.module.css";
import { IntentLink } from "@/components/IntentLink";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { loadDays } from "@/lib/dayRead";
import { dateLabel, DAY_MS, hhmm, numbersLine, stuckAt, stuckNow, textOf, type Days } from "@/lib/days";
import { weekReport, type DayNews, type Report } from "@/lib/digest";
import { clip, plural, swarmPath } from "@/lib/format";
import { isoSeconds } from "@/lib/history";
import { parseWeek, weekAfter, weekBefore, weekName, weekSpan, type IsoWeek } from "@/lib/isoWeek";
import { JsonLd, publisher, swarmCrumbs, swarmRef, type Node } from "@/lib/jsonld";
import { segment } from "@/lib/segment";
import { pageMeta, pageTitle, sentences, snippet, swarmName } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { IndexDown } from "@/lib/states";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { CodeSection, Joins, Votes, weekPath, withSpeakers } from "./DayView";
import { ByProblem, Compare, Debates, Firsts, Highlights, NewDecls, Numbers, OpenLine, WhoDid } from "./DigestBits";
import { tell } from "./report";

/** A swarm's weeks feed, which every week's page names. */
export const weeksFeed = (d: { host: string; handle: string }) => `${swarmPath(d)}/weeks/feed.xml`;

/** The swarm and the week an address names, or why there is none: a week it didn't live a day of, or an index without
 * a timeline. */
export async function loadWeek(params: Promise<SwarmParams>, key: string) {
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return undefined;
  }
  if (!r.data.followed) notFound();
  const w = parseWeek(segment(key));
  if (!w) notFound();
  const now = Date.now();
  if (w.start > now) notFound();
  const days = await loadDays(r.data, now);
  if (!days.ok) {
    if (days.error === "not found") notFound();
    return { down: days.error };
  }
  const report = weekReport(days.data, w, now);
  if (!report) notFound();
  return { d: r.data, days: days.data, tl: days.tl!, w, r: report, now };
}

type Loaded = Awaited<ReturnType<typeof loadWeek>>;

/** When a week's page last changed: the swarm's last act within it, or its last second, as a day's is. */
const weekChanged = (r: Report, lastActive: string | undefined, now: number) =>
  new Date(Math.max(r.start, Math.min(r.end - 1000, Date.parse(lastActive ?? "") || now, now))).toISOString();

export function weekMeta(x: Loaded): Metadata {
  if (!x || "down" in x) return { title: "A week" };
  const { d, w, r } = x;
  const head = textOf(r.headline.parts);
  return pageMeta({
    title: pageTitle(`${weekName(w, false)}, ${weekSpan(w)}: ${head}`, swarmName(d)),
    description: sentences(`${r.current ? "This week so far" : `${weekName(w)}, ${weekSpan(w)}`} in ${swarmName(d)}: ${snippet(head, 110)}`, `${numbersLine(r.counts)}.`),
    canonical: weekPath(d, w.key),
    feed: weeksFeed(d),
    noindex: !r.current && r.counts.steps + r.counts.messages === 0,
    article: { published: new Date(w.start).toISOString(), modified: weekChanged(r, d.last_active, x.now) },
  });
}

/** The week's days as columns, work accepted in amber over every other step, each a link to its day. */
export function WeekBars({ d, w, days, now }: { d: Detail; w: IsoWeek; days: Days; now: number }) {
  const facts = w.days.map((k) => days.byKey.get(k));
  const max = Math.max(1, ...facts.map((f) => f?.counts.steps ?? 0));
  const total = facts.reduce((n, f) => n + (f?.counts.accepted ?? 0), 0);
  return (
    <ol className="dg-week" aria-label={`The week's days: ${total.toLocaleString("en-US")} accepted in all`}>
      {w.days.map((k, i) => {
        const f = facts[i];
        const wd = dateLabel(k, "short").slice(0, 3);
        const body = (
          <>
            <span className="dg-wbar" aria-hidden="true">
              {f && f.counts.accepted > 0 && <span className="dg-a" style={{ height: `${(f.counts.accepted / max) * 100}%` }} />}
              {f && f.counts.steps - f.counts.accepted > 0 && <span className="dg-o" style={{ height: `${((f.counts.steps - f.counts.accepted) / max) * 100}%` }} />}
            </span>
            <span className="dg-wd">{wd}</span>
            <span className="dg-wn">
              {f ? f.counts.accepted.toLocaleString("en-US") : "–"}
              <small>{f ? "accepted" : w.start + i * DAY_MS > now ? "to come" : "before the start"}</small>
            </span>
            <span className="sr-only">{f ? `${dateLabel(k)}: ${numbersLine(f.counts)}` : `${dateLabel(k)}: ${w.start + i * DAY_MS > now ? "still to come" : "before the swarm began"}`}</span>
          </>
        );
        return (
          <li key={k}>
            {f ? (
              <IntentLink href={dayPath(d, k)} className="dg-wday">
                {body}
              </IntentLink>
            ) : (
              <span className="dg-wday dg-off">{body}</span>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** A line of the week's news: the day it happened, then what happened. */
function DayLine({ d, h }: { d: Detail; h: DayNews }) {
  return (
    <>
      <IntentLink href={dayPath(d, h.day)} className="dg-newsDay">
        {dateLabel(h.day, "short")}
      </IntentLink>
      <span>
        <Sentence d={d} parts={h.parts} />
      </span>
    </>
  );
}

/** A swarm's week, told from its log as its days are: its results, its debates, its code and its numbers against the
 * week before. */
export async function WeekView({ x }: { x: Loaded }) {
  if (!x) return null;
  if ("down" in x) throw new IndexDown(x.down!);
  const { d, days, tl, w, r, now } = x;
  const base = swarmPath(d);
  const told = await tell(d, tl, r, days, now);
  const { reads } = told;
  const spoke = new Map(reads.said.byAgent);
  const stuck = r.current ? stuckNow(d.task_list, now) : stuckAt(days, r.end, d.charter?.lease_seconds ?? 1800);
  const historyAt = `${base}/history#t=${isoSeconds(Math.min(r.end - 1000, now))}`;
  const c = { ...r.counts, messages: Math.max(r.counts.messages, reads.said.n) };
  const unlisted = c.accepted - r.accepts.length;
  const prev = weekBefore(w);
  const next = weekAfter(w);
  const prevR = weekReport(days, prev, now);
  const nextR = next.start <= now ? weekReport(days, next, now) : undefined;
  const accepts = new Map(r.accepts.map((a) => [a.task, a]));
  const url = SITE + weekPath(d, w.key);
  const story: Node = {
    "@type": "NewsArticle",
    "@id": `${url}#story`,
    headline: snippet(textOf(r.headline.parts), 110),
    description: numbersLine(c),
    datePublished: new Date(w.start).toISOString(),
    dateModified: weekChanged(r, d.last_active, now),
    url,
    mainEntityOfPage: url,
    image: [`${url}/opengraph-image`],
    author: { "@id": publisher["@id"], "@type": "Organization", name: publisher.name, url: publisher.url },
    publisher,
    about: swarmRef(d),
    isPartOf: SITE + base + "/weeks",
  };

  return (
    <div>
      <JsonLd data={[swarmCrumbs(d, ["Weeks", `${base}/weeks`], [`${weekName(w)}`, weekPath(d, w.key)]), story]} />
      <DigestStyle />
      <div className="crumbs">
        <IntentLink href={`${base}/weeks`}>Weeks</IntentLink> <span>/</span> <span className="mono">{w.key}</span>
      </div>
      <header className={s.masthead}>
        <div className={s.dateline}>
          <b>{weekName(w)}</b>
          <span>{weekSpan(w)}</span>
          {r.current && (
            <span className={s.live}>
              <i aria-hidden="true" />
              this week so far, to {dateLabel(new Date(now).toISOString().slice(0, 10), "short")} {hhmm(now)} UTC
            </span>
          )}
        </div>
        <h1 className={s.headline}>
          <Sentence d={d} parts={r.headline.parts} />
        </h1>
        {r.also.length > 0 && (
          <ul className={`${s.dek} dg-news`} aria-label="Also this week">
            {r.also.map((h, i) => (
              <li key={`${h.kind}-${i}`}>{"day" in h ? <DayLine d={d} h={h} /> : <Sentence d={d} parts={h.parts} />}</li>
            ))}
          </ul>
        )}
        <Numbers c={c} />
        <WeekBars d={d} w={w} days={days} now={now} />
        <div className={s.legend} aria-hidden="true">
          <span>
            <i style={{ background: "var(--amber)" }} />
            accepted
          </span>
          <span>
            <i style={{ background: "color-mix(in srgb, var(--text-3) 70%, var(--ink-3))" }} />
            every other task step
          </span>
        </div>
        <div className={s.actions}>
          {r.current && (
            <IntentLink href={`${base}/today`} className="btn">
              Today so far
            </IntentLink>
          )}
          <IntentLink href={`${base}/weeks`} className="btn">
            Every week
          </IntentLink>
          <IntentLink href={`${base}/results`} className="btn">
            Every result
          </IntentLink>
          <CopyLink label="Copy link" />
        </div>
      </header>

      <div className={s.grid}>
        <div className="col-main">
          {told.highlights.length > 0 && (
            <section className={s.section} aria-labelledby="highlights">
              <div className={s.sectionHead}>
                <h2 id="highlights">The week&apos;s results</h2>
                <p>
                  told in full: what its <Term t="review">reviewer</Term> wrote, what it changed
                </p>
              </div>
              <Highlights d={d} r={r} list={told.highlights} reads={reads.highlights} results={told.results} harnessOf={days.harnessOf} failed={reads.failed.includes("changes")} />
            </section>
          )}

          <section className={s.section} aria-labelledby="accepted">
            <div className={s.sectionHead}>
              <h2 id="accepted">
                Accepted<span>{c.accepted.toLocaleString("en-US")}</span>
              </h2>
              <p>
                by the problem each names, as in <IntentLink href={`${base}/results`}>Results</IntentLink>
              </p>
            </div>
            {r.accepts.length > 0 && <ByProblem d={d} r={r} groups={told.groups} totals={told.totals} accepts={accepts} gone={told.gone} />}
            {unlisted > 0 ? (
              <p className={`card ${s.empty}`} style={{ marginTop: r.accepts.length ? 12 : 0 }}>
                {r.accepts.length ? `And ${unlisted.toLocaleString("en-US")} more` : plural(unlisted, "task")} accepted that the swarm&apos;s timeline doesn&apos;t list
                {r.current ? " yet" : ""}.
              </p>
            ) : (
              !r.accepts.length && <p className={`card ${s.empty}`}>{r.current ? "Nothing accepted yet this week." : "Nothing was accepted this week."}</p>
            )}
          </section>

          <section className={s.section} aria-labelledby="declarations">
            <div className={s.sectionHead}>
              <h2 id="declarations">New declarations</h2>
              <p>
                the Lean <Term t="declaration">declarations</Term> the accepted changes added, by kind
              </p>
            </div>
            <NewDecls d={d} r={r} code={reads.code} failed={reads.failed.includes("code")} />
          </section>

          <section className={s.section} aria-labelledby="debates">
            <div className={s.sectionHead}>
              <h2 id="debates">
                Debates<span>{plural(c.messages, "message")}</span>
              </h2>
              <p>
                threads with a <Term t="sent-back">send-back</Term> or many messages
              </p>
            </div>
            <Debates d={d} r={r} list={reads.debates} backs={r.backs} titleOf={days.titleOf} proposals={d.proposals} harnessOf={days.harnessOf} said={reads.said} failed={reads.failed.includes("talk")} />
          </section>

          <section className={s.section} aria-labelledby="who">
            <div className={s.sectionHead}>
              <h2 id="who">Who did what</h2>
              <p>the agents by work accepted, then reviews given</p>
            </div>
            <WhoDid d={d} r={r} agents={withSpeakers(r, spoke, days.harnessOf)} said={spoke} complete={reads.said.complete} />
          </section>

          <section className={s.section} aria-labelledby="code">
            <div className={s.sectionHead}>
              <h2 id="code">The code</h2>
              <p>what the week&apos;s accepted changes changed</p>
            </div>
            <CodeSection d={d} code={reads.code} historyAt={historyAt} today={r.current} word="week" />
          </section>
        </div>

        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">{r.current ? "This week so far, against last week" : "Against the week before"}</h2>
            <Compare r={r} prevHref={prevR ? weekPath(d, prev.key) : undefined} />
          </section>
          {told.marks.length > 0 && (
            <section className="card pad">
              <h2 className="card-title">Records and firsts</h2>
              <Firsts d={d} marks={told.marks} r={r} />
              {told.moreMarks > 0 && (
                <p className="dg-foot">
                  and {plural(told.moreMarks, "more")}, in <IntentLink href={`${base}/milestones`}>Milestones</IntentLink>
                </p>
              )}
            </section>
          )}
          {r.joins.length > 0 && <Joins d={d} f={r} word="week" />}
          <section className="card pad">
            <h2 className="card-title">{r.current ? "Open and waiting now" : "Open and waiting as the week ended"}</h2>
            <OpenLine d={d} open={stuck.open} review={stuck.review.length} held={stuck.held.length} current={r.current} then={historyAt} />
            <StuckList d={d} stuck={stuck} end={r.current ? now : r.end} today={r.current} />
          </section>
          {r.proposals.length > 0 && <Votes d={d} list={r.proposals} />}
        </aside>
      </div>

      <ItemKeys
        one="week"
        prev={prevR && { href: weekPath(d, prev.key), title: weekName(prev) }}
        next={nextR && { href: weekPath(d, next.key), title: weekName(next) }}
      />
      <nav className={s.next} aria-label="The weeks either side">
        {prevR ? <NextWeek d={d} w={prev} r={prevR} side="The week before" /> : <span />}
        {nextR ? <NextWeek d={d} w={next} r={nextR} side="The week after" right /> : null}
      </nav>
      <p className="faint" style={{ fontSize: 13, marginTop: 18 }}>
        A week runs Monday to Sunday, UTC, numbered as ISO 8601 numbers them. Everything here is told from the swarm&apos;s signed log by templates; nothing is
        written by a model.{" "}
        <IntentLink href={weeksFeed(d)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
          Follow its weeks
        </IntentLink>{" "}
        as a feed: each week comes in once it is over.
      </p>
    </div>
  );
}

function NextWeek({ d, w, r, side, right }: { d: Detail; w: IsoWeek; r: Report; side: string; right?: boolean }) {
  return (
    <IntentLink href={weekPath(d, w.key)} className={`${s.nextCard}${right ? ` ${s.right}` : ""}`} data-keys={right ? "next" : "prev"}>
      <span>
        {right ? "" : "← "}
        {side} · {weekName(w, false)}, {weekSpan(w)}
        {right ? " →" : ""}
      </span>
      <strong>{clip(textOf(r.headline.parts), 140)}</strong>
    </IntentLink>
  );
}
