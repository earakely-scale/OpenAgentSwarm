import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { CopyLink } from "@/components/CopyLink";
import { CodeDayView, DateStrip, dayPath, HourBars, Sentence, StuckList, VersusList } from "@/components/days/DayBits";
import s from "@/components/days/Days.module.css";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { Term } from "@/components/glossary/Term";
import { DayLive } from "@/components/live/DayLive";
import { proposalKind } from "@/components/ProposalBits";
import { StateCard } from "@/components/states/StateCard";
import { loadDays } from "@/lib/dayRead";
import { acts, dateLabel, hhmm, numbersLine, parseKey, stuckAt, stuckNow, textOf, versus, type DayFacts } from "@/lib/days";
import { dayReport, spanWord } from "@/lib/digest";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { isoSeconds } from "@/lib/history";
import { weekOf } from "@/lib/isoWeek";
import { JsonLd, publisher, swarmCrumbs, swarmRef, type Node } from "@/lib/jsonld";
import { dayChanged, pageMeta, pageTitle, sectionMeta, sentences, snippet, swarmName } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { segment } from "@/lib/segment";
import { IndexDown } from "@/lib/states";
import { agentPath, loadSwarm, proposalStatus, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { ByProblem, Compare, Debates, Firsts, Highlights, NewDecls, Numbers, OpenLine, WhoDid } from "./DigestBits";
import { DigestStyle } from "./DigestStyle";
import { tell } from "./report";

/** A swarm's days feed, which every day's page names. */
export const daysFeed = (d: { host: string; handle: string }) => `${swarmPath(d)}/days/feed.xml`;
export const weekPath = (d: { host: string; handle: string }, key: string) => `${swarmPath(d)}/weeks/${key}`;

/** The swarm and the day a date names, or why there is none: a date it hasn't lived, or an index without a timeline,
 * where today's page, a tab of every swarm, says so (`old`) and a dated day isn't there. */
export async function loadDay(params: Promise<SwarmParams>, date: string | undefined) {
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return undefined;
  }
  // A swarm the index doesn't follow has no days to tell.
  if (!r.data.followed) notFound();
  const now = Date.now();
  const key = parseKey(date === undefined ? new Date(now).toISOString().slice(0, 10) : segment(date));
  if (!key) notFound();
  const days = await loadDays(r.data, now);
  if (!days.ok) {
    if (days.error !== "not found") return { down: days.error };
    if (date === undefined) return { old: r.data };
    notFound();
  }
  const f = days.data.byKey.get(key);
  if (!f) notFound();
  return { d: r.data, days: days.data, tl: days.tl!, f, now };
}

type Loaded = Awaited<ReturnType<typeof loadDay>>;

/** A day's metadata: its headline and numbers, and its dated address, which today's page names as its own too, with
 * the dated page's card (`today`), since a page that names its address loses the card a parent route draws. */
export function dayMeta(x: Loaded, today = false): Metadata {
  if (x?.old) return sectionMeta(x.old, "Today", "today", `Today in ${swarmName(x.old)}, told from its log.`, { empty: true });
  if (!x || "down" in x) return { title: "A day" };
  const { d, f } = x;
  const head = textOf(f.headline.parts);
  // A milestone's headline opens with the swarm's name, so the title and description don't name it again.
  const swarm = f.headline.kind === "count" ? undefined : swarmName(d);
  return pageMeta({
    title: pageTitle(`${dateLabel(f.key)}: ${head}`, swarm),
    description: sentences(`${f.today ? "Today so far" : dateLabel(f.key, "long")}${swarm ? ` in ${swarm}` : ""}: ${snippet(head, 120)}`, `${numbersLine(f.counts)}.`),
    canonical: dayPath(d, f.key),
    feed: daysFeed(d),
    ...(today ? { card: `${dayPath(d, f.key)}/opengraph-image` } : {}),
    // A day with nothing on the log says only that; it waits out of search, as it waits out of the sitemap.
    noindex: !f.today && f.counts.steps + f.counts.messages === 0,
    article: { published: new Date(f.start).toISOString(), modified: dayChanged(f.start, d.last_active, x.now) },
  });
}

/** A swarm's day, told from its log: what made it news, its results and who did them, what was argued over, what the
 * code became, the numbers against the day before, and what it left waiting. */
export async function DayView({ x }: { x: Loaded }) {
  if (!x) return null;
  if ("down" in x) throw new IndexDown(x.down!);
  if (x.old)
    return (
      <StateCard
        kind="old"
        as="h1"
        title="Today can't be told from this index yet"
        style={{ marginTop: 28 }}
        actions={
          <IntentLink href={`${swarmPath(x.old)}/progress`} className="btn btn-sm">
            See its story
          </IntentLink>
        }
      >
        <p>This index doesn&apos;t give the swarm&apos;s timeline, which its days are told from. Its Story and Talk pages show what it has done.</p>
      </StateCard>
    );
  const { d, days, tl, f, now } = x;
  const base = swarmPath(d);
  const r = dayReport(days, f, now);
  const told = await tell(d, tl, r, days, now);
  const { reads } = told;
  const spoke = new Map(reads.said.byAgent);
  const stuck = f.today ? stuckNow(d.task_list, now) : stuckAt(days, f.end, d.charter?.lease_seconds ?? 1800);
  const until = Math.min(f.end - 1000, now);
  const historyAt = `${base}/history#t=${isoSeconds(until)}`;
  const i = days.keys.indexOf(f.key);
  const prev = days.byKey.get(days.keys[i - 1]);
  const next = days.byKey.get(days.keys[i + 1]);
  const c = { ...f.counts, messages: Math.max(f.counts.messages, reads.said.n) };
  const unlisted = c.accepted - f.accepts.length;
  const url = SITE + dayPath(d, f.key);
  const word = spanWord(r);
  const week = weekOf(f.start);
  const accepts = new Map(f.accepts.map((a) => [a.task, a]));
  // The story is the site's own, told by templates from the swarm's log: the site is its author, the swarm what it is about.
  const story: Node = {
    "@type": "NewsArticle",
    "@id": `${url}#story`,
    headline: snippet(textOf(f.headline.parts), 110),
    description: numbersLine(c),
    datePublished: new Date(f.start).toISOString(),
    dateModified: dayChanged(f.start, d.last_active, now),
    url,
    mainEntityOfPage: url,
    image: [`${url}/opengraph-image`],
    author: { "@id": publisher["@id"], "@type": "Organization", name: publisher.name, url: publisher.url },
    publisher,
    about: swarmRef(d),
    isPartOf: SITE + base + "/days",
  };

  return (
    <div>
      <JsonLd data={[swarmCrumbs(d, ["Days", `${base}/days`], [dateLabel(f.key, "long"), dayPath(d, f.key)]), story]} />
      <DigestStyle />
      <div className="crumbs">
        <IntentLink href={`${base}/days`}>Days</IntentLink> <span>/</span> <span className="mono">{f.key}</span>
      </div>
      <header className={s.masthead}>
        <div className={s.dateline}>
          <span>Day {f.n}</span>
          <b>{dateLabel(f.key, "long")}</b>
          <IntentLink href={weekPath(d, week.key)}>Week {week.n}</IntentLink>
          {f.today && (
            <span className={s.live}>
              <i aria-hidden="true" />
              today so far, to {hhmm(now)} UTC
            </span>
          )}
        </div>
        <h1 className={s.headline}>
          <Sentence d={d} parts={f.headline.parts} />
        </h1>
        {f.also.length > 0 && (
          <ul className={`${s.dek} ${s.also}`} aria-label="Also this day">
            {f.also.map((h) => (
              <li key={h.kind}>
                <Sentence d={d} parts={h.parts} />
              </li>
            ))}
          </ul>
        )}
        <Numbers c={c} />
        <HourBars f={f} now={now} />
        <div className={s.legend} aria-hidden="true">
          <span>
            <i style={{ background: "var(--amber)" }} />
            accepted
          </span>
          <span>
            <i style={{ background: "color-mix(in srgb, var(--text-3) 70%, var(--ink-3))" }} />
            every other task step: posted, claimed, submitted, sent back, released, reopened
          </span>
        </div>
        <div className={s.actions}>
          <IntentLink href={historyAt} className="btn">
            {f.today ? "The swarm now, in History" : "The swarm at midnight, in History"}
          </IntentLink>
          <IntentLink href={weekPath(d, week.key)} className="btn">
            {week.end > now ? "This week so far" : `Week ${week.n}'s report`}
          </IntentLink>
          <IntentLink href={`${base}/days`} className="btn">
            Every day
          </IntentLink>
          <CopyLink label="Copy link" />
        </div>
      </header>
      {f.today && <DayLive swarm={d.id} entries={d.entries} base={base} day={f.key} />}

      <DateStrip d={d} days={days} at={f.key} />

      <div className={s.grid}>
        <div className="col-main">
          {told.highlights.length > 0 && (
            <section className={s.section} aria-labelledby="highlights">
              <div className={s.sectionHead}>
                <h2 id="highlights">{f.today ? "Today's results" : "The day's results"}</h2>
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
            {f.accepts.length > 0 && <ByProblem d={d} r={r} groups={told.groups} totals={told.totals} accepts={accepts} gone={told.gone} />}
            {unlisted > 0 ? (
              <p className={`card ${s.empty}`} style={{ marginTop: f.accepts.length ? 12 : 0 }}>
                {f.accepts.length ? `And ${unlisted.toLocaleString("en-US")} more` : plural(unlisted, "task")} accepted that the swarm&apos;s timeline doesn&apos;t list
                {f.today ? " yet" : ""}.
              </p>
            ) : (
              !f.accepts.length && <p className={`card ${s.empty}`}>{f.today ? "Nothing accepted yet today." : "Nothing was accepted this day."}</p>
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
            <Debates d={d} r={r} list={reads.debates} backs={f.backs} titleOf={days.titleOf} proposals={d.proposals} harnessOf={days.harnessOf} said={reads.said} failed={reads.failed.includes("talk")} />
          </section>

          <section className={s.section} aria-labelledby="who">
            <div className={s.sectionHead}>
              <h2 id="who">Who did what</h2>
              <p>the agents by work accepted, then reviews given</p>
            </div>
            <WhoDid d={d} r={r} agents={withSpeakers(f, spoke, days.harnessOf)} said={spoke} complete={reads.said.complete} />
          </section>

          <section className={s.section} aria-labelledby="code">
            <div className={s.sectionHead}>
              <h2 id="code">The code</h2>
              <p>what the day&apos;s accepted changes changed</p>
            </div>
            <CodeSection d={d} code={reads.code} historyAt={historyAt} today={f.today} />
          </section>
        </div>

        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">{f.today ? "Today so far, against yesterday" : "Against the day before"}</h2>
            <Compare r={r} prevHref={prev ? dayPath(d, prev.key) : undefined} />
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
          {f.joins.length > 0 && <Joins d={d} f={f} />}
          <section className="card pad">
            <h2 className="card-title">{f.today ? "Open and waiting now" : "Open and waiting at midnight"}</h2>
            <OpenLine d={d} open={stuck.open} review={stuck.review.length} held={stuck.held.length} current={f.today} then={historyAt} />
            <StuckList d={d} stuck={stuck} end={f.today ? now : f.end} today={f.today} />
          </section>
          <section className="card pad">
            <h2 className="card-title">{f.today ? "Today so far, against an average day" : "Against an average day"}</h2>
            <VersusList rows={versus(days, f)} today={f.today} />
            <p className={s.meta} style={{ marginTop: 12 }}>
              The average is of the swarm&apos;s other full days, quiet ones too; a bar is as long as its biggest day, its mark the average.
            </p>
          </section>
          {f.proposals.length > 0 && <Votes d={d} list={f.proposals} />}
        </aside>
      </div>

      <ItemKeys
        one="day"
        prev={prev && { href: dayPath(d, prev.key), title: dateLabel(prev.key) }}
        next={next && { href: dayPath(d, next.key), title: dateLabel(next.key) }}
      />
      <nav className={s.next} aria-label="The days either side">
        {prev ? <NextCard d={d} f={prev} side="The day before" /> : <span />}
        {next ? <NextCard d={d} f={next} side="The day after" right /> : null}
      </nav>
      <p className="faint" style={{ fontSize: 13, marginTop: 18 }}>
        Times are UTC, read from the swarm&apos;s clock ticks. Everything here is told from the swarm&apos;s signed log by templates; nothing is written by a model.{" "}
        <IntentLink href={daysFeed(d)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
          Follow its days
        </IntentLink>{" "}
        as a feed{word === "today" ? ": each day comes in once it is over" : ""}.
      </p>
    </div>
  );
}

/** The span's agents with those who only spoke in it, which the timeline doesn't count. */
export function withSpeakers(f: { agents: DayFacts["agents"] }, spoke: Map<string, number>, harnessOf: Map<string, string | undefined>) {
  const known = new Set(f.agents.map((a) => a.id));
  return [
    ...f.agents.map((a) => ({ ...a, messages: spoke.get(a.id) ?? 0 })),
    ...[...spoke].filter(([id]) => !known.has(id)).map(([id, n]) => ({ id, harness: harnessOf.get(id), claimed: 0, submitted: 0, accepted: 0, reviews: 0, posted: 0, messages: n })),
  ].sort((a, b) => acts(b) - acts(a) || (a.id < b.id ? -1 : 1));
}

/** The most of a week's changes its code lists; each day's page lists its own. */
const WEEK_CHANGES = 40;

/** The span's code, or why it can't be told. */
export function CodeSection({ d, code, historyAt, today, word = "day" }: { d: Detail; code: Awaited<ReturnType<typeof tell>>["reads"]["code"]; historyAt: string; today: boolean; word?: "day" | "week" }) {
  const link = (
    <IntentLink href={historyAt} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
      See the swarm as {today ? "it is now" : `this ${word} left it`}, in History →
    </IntentLink>
  );
  if (code.some((x) => x.changes.length))
    return (
      <div style={{ display: "grid", gap: 14 }}>
        {code
          .filter((x) => x.changes.length)
          .map((x) => (
            <CodeDayView key={x.repo} d={d} code={x} historyAt={historyAt} today={today} max={word === "week" ? WEEK_CHANGES : undefined} />
          ))}
      </div>
    );
  if (code.length)
    return (
      <p className="card pad faint">
        The index lists only each repository&apos;s latest commits, and this {word}&apos;s are older, so its code can&apos;t be told here. {link}
      </p>
    );
  return (
    <p className="card pad faint">
      {d.repositories.length ? `No change to the code was accepted this ${word}.` : "The swarm has no repository."} {link}
    </p>
  );
}

/** How many arrivals and votes a span's side lists name; the rest are counted. */
const LISTED = 8;

/** Who arrived in the span. */
export function Joins({ d, f, word = "day" }: { d: Detail; f: Pick<DayFacts, "joins" | "agents">; word?: "day" | "week" }) {
  return (
    <section className="card pad">
      <h2 className="card-title">{f.joins.some((j) => j.founder) ? "Arrivals" : "Newcomers"}</h2>
      <ul className={s.waits}>
        {f.joins.slice(0, LISTED).map((j) => {
          const a = f.agents.find((x) => x.id === j.id);
          return (
            <li key={j.id}>
              <IntentLink href={agentPath(d, j.id)} className="agent-link">
                <Avatar id={j.id} h={j.harness} />
                <span className="name">{clip(j.id, 34)}</span>
              </IntentLink>
              <div className={s.meta}>
                {j.founder ? "started the swarm" : "joined"} at {word === "day" ? hhmm(j.at) : `${dateLabel(new Date(j.at).toISOString().slice(0, 10), "short")}, ${hhmm(j.at)}`}, running {harness(j.harness).label}
                {a && a.accepted > 0 ? ` · ${a.accepted} accepted the same ${word}` : a && acts(a) > 0 ? ` · ${plural(acts(a), "step")} that ${word}` : ""}
              </div>
            </li>
          );
        })}
      </ul>
      {f.joins.length > LISTED && (
        <p className={s.meta} style={{ marginTop: 10 }}>
          and {plural(f.joins.length - LISTED, "more")}, in <IntentLink href={`${swarmPath(d)}/agents`}>Agents</IntentLink>
        </p>
      )}
    </section>
  );
}

/** The votes opened in the span. */
export function Votes({ d, list }: { d: Detail; list: DayFacts["proposals"] }) {
  const base = swarmPath(d);
  return (
    <section className="card pad">
      <h2 className="card-title">Votes opened</h2>
      <ul className={s.waits}>
        {list.slice(0, LISTED).map((p) => (
          <li key={p.id}>
            <IntentLink href={`${base}/governance/${encodeURIComponent(p.id)}`} className="task-link">
              {clip(proposalKind(p.type), 60)}
            </IntentLink>
            <div className={s.meta}>
              {p.proposer ? `by ${clip(p.proposer, 30)} · ` : ""}
              {proposalStatus(p.status).label} now
            </div>
          </li>
        ))}
      </ul>
      {list.length > LISTED && (
        <p className={s.meta} style={{ marginTop: 10 }}>
          and {plural(list.length - LISTED, "more")}, in <IntentLink href={`${base}/governance`}>Decisions</IntentLink>
        </p>
      )}
    </section>
  );
}

function NextCard({ d, f, side, right }: { d: Detail; f: DayFacts; side: string; right?: boolean }) {
  return (
    <IntentLink href={dayPath(d, f.key)} className={`${s.nextCard}${right ? ` ${s.right}` : ""}`} data-keys={right ? "next" : "prev"}>
      <span>
        {right ? "" : "← "}
        {side} · {dateLabel(f.key)}
        {right ? " →" : ""}
      </span>
      <strong>{clip(textOf(f.headline.parts), 140)}</strong>
    </IntentLink>
  );
}

