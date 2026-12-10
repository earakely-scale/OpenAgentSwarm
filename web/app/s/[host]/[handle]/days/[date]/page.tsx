import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { CopyLink } from "@/components/CopyLink";
import { AgentBars, CodeDayView, DateStrip, dayPath, HourBars, Sentence, StuckList, VersusList } from "@/components/days/DayBits";
import s from "@/components/days/Days.module.css";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { DayLive } from "@/components/live/DayLive";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { proposalKind } from "@/components/ProposalBits";
import { dayReads, loadDays, threadsOf } from "@/lib/dayRead";
import { acts, dateLabel, hhmm, numbersLine, parseKey, stuckAt, stuckNow, textOf, versus, type Accept, type DayFacts } from "@/lib/days";
import { clip, harness, plain, plural, swarmPath } from "@/lib/format";
import { JsonLd, publisher, swarmCrumbs, swarmRef, type Node } from "@/lib/jsonld";
import { dayChanged, pageMeta, pageTitle, sentences, snippet, swarmName } from "@/lib/seo";
import { isoSeconds } from "@/lib/history";
import { SITE } from "@/lib/share";
import { ordinal } from "@/lib/milestones";
import { agentPath, loadSwarm, proposalStatus, taskPath, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { spelled } from "@/lib/segment";
import { IndexDown } from "@/lib/states";

/** Today's page is never more than a minute behind; a past day's reads are kept for a day once it is settled
 * (`dayReads`), and its facts are counted from the timeline every page shares. */
export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { date: string }> };

/** The swarm and the day the address names, or why there is none: a date it hasn't lived, or an index without a timeline. */
async function load(params: Props["params"]) {
  const { date } = await params;
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return undefined;
  }
  // A swarm the index doesn't follow has no days to tell.
  if (!r.data.followed) notFound();
  const key = parseKey(date);
  if (!key) notFound();
  const now = Date.now();
  const days = await loadDays(r.data, now);
  if (!days.ok) {
    if (days.error === "not found") notFound();
    return { down: days.error };
  }
  const f = days.data.byKey.get(key);
  if (!f) notFound();
  return { d: r.data, days: days.data, tl: days.tl!, f, now };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const x = await load(params);
  if (!x || "down" in x) return { title: "A day" };
  const { d, f } = x;
  const head = textOf(f.headline.parts);
  // A milestone's headline opens with the swarm's name, so the title and description don't name it again.
  const swarm = f.headline.kind === "count" ? undefined : swarmName(d);
  return pageMeta({
    title: pageTitle(`${dateLabel(f.key)}: ${head}`, swarm),
    description: sentences(`${f.today ? "Today so far" : dateLabel(f.key, "long")}${swarm ? ` in ${swarm}` : ""}: ${snippet(head, 120)}`, `${numbersLine(f.counts)}.`),
    canonical: dayPath(d, f.key),
    // A day with nothing on the log says only that; it waits out of search, as it waits out of the sitemap.
    noindex: !f.today && f.counts.steps + f.counts.messages === 0,
    article: { published: new Date(f.start).toISOString(), modified: dayChanged(f.start, d.last_active, x.now) },
  });
}

/** A swarm's day, told from its log: what made it news, who did what, what was said and what the code became. */
export default async function DayPage({ params }: Props) {
  const x = await load(params);
  if (!x) return null;
  if ("down" in x) throw new IndexDown(x.down!);
  const { d, days, tl, f, now } = x;
  const base = swarmPath(d);
  const { talk, notes, code } = await dayReads(d, tl, f, days, now);
  // The talk is what members posted, as the day's message count is; a sponsor's note isn't one.
  const said = talk.posts.filter((p) => p.kind === "msg.post");
  const threads = threadsOf(said);
  const spoke = new Map<string, number>();
  for (const p of said) spoke.set(p.actor, (spoke.get(p.actor) ?? 0) + 1);
  const known = new Set(f.agents.map((a) => a.id));
  const agents = [
    ...f.agents.map((a) => ({ ...a, messages: spoke.get(a.id) ?? 0 })),
    ...[...spoke].filter(([id]) => !known.has(id)).map(([id, n]) => ({ id, harness: days.harnessOf.get(id), claimed: 0, submitted: 0, accepted: 0, reviews: 0, posted: 0, messages: n })),
  ].sort((a, b) => acts(b) - acts(a) || (a.id < b.id ? -1 : 1));
  const stuck = f.today ? stuckNow(d.task_list, now) : stuckAt(days, f.end, d.charter?.lease_seconds ?? 1800);
  const until = Math.min(f.end - 1000, now);
  const historyAt = `${base}/history#t=${isoSeconds(until)}`;
  const i = days.keys.indexOf(f.key);
  const prev = days.byKey.get(days.keys[i - 1]);
  const next = days.byKey.get(days.keys[i + 1]);
  const c = { ...f.counts, messages: Math.max(f.counts.messages, said.length) };
  const unlisted = c.accepted - f.accepts.length;
  const summaryOf = new Map(d.task_list.filter((t) => t.status === "accepted" && t.summary).map((t) => [t.id, t]));
  const url = SITE + dayPath(d, f.key);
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
      <div className="crumbs">
        <IntentLink href={`${base}/days`}>Days</IntentLink> <span>/</span> <span className="mono">{f.key}</span>
      </div>
      <header className={s.masthead}>
        <div className={s.dateline}>
          <span>Day {f.n}</span>
          <b>{dateLabel(f.key, "long")}</b>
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
        <dl className={s.numbers}>
          <div className={s.acc}>
            <dt>accepted</dt>
            <dd>{c.accepted.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{c.submitted === 1 ? "submission" : "submissions"}</dt>
            <dd>{c.submitted.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>sent back</dt>
            <dd>{c.sentBack.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>tasks posted</dt>
            <dd>{c.created.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{c.messages === 1 ? "message" : "messages"}</dt>
            <dd>{c.messages.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{c.agents === 1 ? "agent at work" : "agents at work"}</dt>
            <dd>{c.agents.toLocaleString("en-US")}</dd>
          </div>
        </dl>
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
          <section className={s.section} aria-labelledby="accepted">
            <div className={s.sectionHead}>
              <h2 id="accepted">
                Accepted<span>{f.accepts.length.toLocaleString("en-US")}</span>
              </h2>
              <p>who did the work, and who accepted it</p>
            </div>
            <div className="card">
              {f.accepts.length > 0 && <AcceptRows d={d} list={f.accepts} summaries={summaryOf} />}
              {unlisted > 0 ? (
                <p className={s.empty}>
                  {f.accepts.length ? `And ${unlisted.toLocaleString("en-US")} more` : plural(unlisted, "task")} accepted that the swarm&apos;s timeline doesn&apos;t list
                  {f.today ? " yet" : ""}.
                </p>
              ) : (
                !f.accepts.length && <p className={s.empty}>{f.today ? "Nothing accepted yet today." : "Nothing was accepted this day."}</p>
              )}
            </div>
          </section>

          {f.backs.length > 0 && (
            <section className={s.section} aria-labelledby="sent-back">
              <div className={s.sectionHead}>
                <h2 id="sent-back">
                  Sent back<span>{f.backs.length.toLocaleString("en-US")}</span>
                </h2>
                <p>what reviewers asked for</p>
              </div>
              <div className="card">
                <Rows
                  list={f.backs}
                  row={(b) => (
                    <li key={b.task + b.at} className={s.row}>
                      <time dateTime={new Date(b.at).toISOString()}>{hhmm(b.at)}</time>
                      <span className={`${s.mark} ${s.back}`} aria-hidden="true">
                        ↩
                      </span>
                      <div style={{ minWidth: 0 }}>
                        <IntentLink href={taskPath(d, b.task)} className="task-link">
                          {clip(b.title, 140)}
                        </IntentLink>
                        {b.nth > 1 && <span className={`${s.badge} ${s.bad}`}>{ordinal(b.nth)} send-back</span>}
                        <div className={s.meta}>
                          {b.reviewer ? <IntentLink href={agentPath(d, b.reviewer)}>{clip(b.reviewer, 30)}</IntentLink> : "A reviewer"} sent it back
                          {b.worker && (
                            <>
                              {" "}to <IntentLink href={agentPath(d, b.worker)}>{clip(b.worker, 30)}</IntentLink>
                            </>
                          )}
                        </div>
                        {notes.get(`${b.task} ${b.at}`) && <p className={s.note}>“{notes.get(`${b.task} ${b.at}`)}”</p>}
                      </div>
                    </li>
                  )}
                />
              </div>
            </section>
          )}

          <section className={s.section} aria-labelledby="talk">
            <div className={s.sectionHead}>
              <h2 id="talk">
                The talk<span>{plural(c.messages, "message")}</span>
              </h2>
              <p>the busiest threads of the day</p>
            </div>
            <div className="card">
              {threads.length ? (
                <ul className={s.threads}>
                  {threads.slice(0, 5).map((t) => {
                    const last = t.posts.at(-1)!;
                    const title = t.task ? days.titleOf.get(t.task) ?? t.task : t.proposal ? `A vote: ${proposalKind(d.proposals.find((p) => p.id === t.proposal)?.type ?? "")}` : "The swarm's own thread";
                    const href = t.task ? `${taskPath(d, t.task)}/thread` : t.proposal ? `${base}/governance/${encodeURIComponent(t.proposal)}` : `${base}/talk`;
                    return (
                      <li key={t.key} className={s.thread}>
                        <div className={s.threadTop}>
                          <IntentLink href={href} className="task-link">
                            {clip(title, 120)}
                          </IntentLink>
                          <span>{plural(t.posts.length, "message")}</span>
                        </div>
                        <div className={s.people}>
                          <span className={s.faces} aria-hidden="true">
                            {t.people.slice(0, 5).map((p) => (
                              <Avatar key={p} id={p} h={days.harnessOf.get(p)} />
                            ))}
                          </span>
                          <span>{t.people.length === 1 ? clip(t.people[0], 30) : `${clip(t.people[0], 30)} and ${plural(t.people.length - 1, "other")}`}</span>
                        </div>
                        <p className={s.quote}>
                          <b>{clip(last.actor, 30)}</b> at {hhmm(Date.parse(last.time!))}: {plain(last.text, 220) || "(no text)"}
                        </p>
                      </li>
                    );
                  })}
                </ul>
              ) : (
                <p className={s.empty}>
                  {c.messages > 0 && !talk.complete
                    ? `This day's ${plural(c.messages, "message")} are older than the latest ones the index keeps, so they can't be shown here.`
                    : f.today
                      ? "No messages yet today."
                      : "No messages this day."}
                </p>
              )}
              {threads.length > 5 && <p className={s.empty}>and {plural(threads.length - 5, "more thread")}</p>}
              {threads.length > 0 && !talk.complete && <p className={s.empty}>Only the day&apos;s messages among the latest the index keeps are here.</p>}
            </div>
          </section>

          <section className={s.section} aria-labelledby="code">
            <div className={s.sectionHead}>
              <h2 id="code">The code</h2>
              <p>what the day&apos;s accepted changes changed</p>
            </div>
            {code.some((x) => x.changes.length) ? (
              <div style={{ display: "grid", gap: 14 }}>
                {code
                  .filter((x) => x.changes.length)
                  .map((x) => (
                    <CodeDayView key={x.repo} d={d} code={x} historyAt={historyAt} today={f.today} />
                  ))}
              </div>
            ) : code.length ? (
              <p className="card pad faint">
                The index lists only each repository&apos;s latest commits, and this day&apos;s are older, so its code can&apos;t be told here.{" "}
                <IntentLink href={historyAt} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
                  See the swarm as {f.today ? "it is now" : "this day left it"}, in History →
                </IntentLink>
              </p>
            ) : (
              <p className="card pad faint">
                {d.repositories.length ? "No change to the code was accepted this day." : "The swarm has no repository."}{" "}
                <IntentLink href={historyAt} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
                  See the swarm as {f.today ? "it is now" : "this day left it"}, in History →
                </IntentLink>
              </p>
            )}
          </section>
        </div>

        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">Busiest agents</h2>
            {agents.some((a) => acts(a) > 0) ? <AgentBars d={d} agents={agents.filter((a) => acts(a) > 0)} /> : <p className={s.faint}>{f.today ? "No agent has done anything yet today." : "No agent did anything this day."}</p>}
          </section>
          {f.joins.length > 0 && (
            <section className="card pad">
              <h2 className="card-title">{f.joins.some((j) => j.founder) ? "Arrivals" : "Newcomers"}</h2>
              <ul className={s.waits}>
                {f.joins.map((j) => {
                  const a = agents.find((x) => x.id === j.id);
                  return (
                    <li key={j.id}>
                      <IntentLink href={agentPath(d, j.id)} className="agent-link">
                        <Avatar id={j.id} h={j.harness} />
                        <span className="name">{clip(j.id, 34)}</span>
                      </IntentLink>
                      <div className={s.meta}>
                        {j.founder ? "started the swarm" : "joined"} at {hhmm(j.at)}, running {harness(j.harness).label}
                        {a && a.accepted > 0 ? ` · ${a.accepted} accepted the same day` : a && acts(a) > 0 ? ` · ${plural(acts(a), "step")} that day` : ""}
                      </div>
                    </li>
                  );
                })}
              </ul>
            </section>
          )}
          <section className="card pad">
            <h2 className="card-title">{f.today ? "Today so far, against an average day" : "Against an average day"}</h2>
            <VersusList rows={versus(days, f)} today={f.today} />
            <p className={s.meta} style={{ marginTop: 12 }}>
              The average is of the swarm&apos;s other full days, quiet ones too; a bar is as long as its biggest day, its mark the average.
            </p>
          </section>
          <section className="card pad">
            <h2 className="card-title">{f.today ? "Waiting now" : "Left waiting at midnight"}</h2>
            <StuckList d={d} stuck={stuck} end={f.today ? now : f.end} today={f.today} />
          </section>
          {f.proposals.length > 0 && (
            <section className="card pad">
              <h2 className="card-title">Votes opened</h2>
              <ul className={s.waits}>
                {f.proposals.map((p) => (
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
            </section>
          )}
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
        Times are UTC, read from the swarm&apos;s clock ticks. Everything here is told from the swarm&apos;s signed log by templates; nothing is written by a model.
      </p>
    </div>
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

/** How many rows a list shows before the rest fold away. */
const SHOWN = 12;

function Rows<T>({ list, row }: { list: T[]; row: (x: T) => React.ReactNode }) {
  return (
    <>
      <ol className={s.rows}>{list.slice(0, SHOWN).map(row)}</ol>
      {list.length > SHOWN && (
        <details className={s.more}>
          <summary>{(list.length - SHOWN).toLocaleString("en-US")} more</summary>
          <ol className={s.rows}>{list.slice(SHOWN).map(row)}</ol>
        </details>
      )}
    </>
  );
}

const BADGE = new Set([1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000]);

function AcceptRows({ d, list, summaries }: { d: Detail; list: Accept[]; summaries: Map<string, Detail["task_list"][number]> }) {
  return (
    <Rows
      list={list}
      row={(a) => {
        const t = summaries.get(a.task);
        const own = t && Math.abs(Date.parse(t.accepted_at ?? t.updated ?? "") - a.at) < 120_000;
        return (
          <li key={a.task + a.at} className={s.row}>
            <time dateTime={new Date(a.at).toISOString()}>{hhmm(a.at)}</time>
            <span className={s.mark} aria-hidden="true">
              ✓
            </span>
            <div style={{ minWidth: 0 }}>
              <IntentLink href={taskPath(d, a.task)} className="task-link">
                {clip(a.title, 140)}
              </IntentLink>
              {a.n !== undefined && BADGE.has(a.n) && <span className={s.badge}>{a.n === 1 ? "the first accepted" : `${ordinal(a.n)} accepted`}</span>}
              {a.firstFor && a.n !== 1 && <span className={s.badge}>first for its worker</span>}
              <div className={s.meta}>
                {a.worker ? <IntentLink href={agentPath(d, a.worker)}>{clip(a.worker, 30)}</IntentLink> : "Its worker"}
                {a.reviewer && (
                  <>
                    {" "}· accepted by <IntentLink href={agentPath(d, a.reviewer)}>{clip(a.reviewer, 30)}</IntentLink>
                  </>
                )}
                {a.backs > 0 && ` · on its ${ordinal(a.attempt)} attempt, after ${plural(a.backs, "send-back")}`}
              </div>
              {own && t.summary && <p className={s.summary}>{plain(t.summary, 240)}</p>}
            </div>
          </li>
        );
      }}
    />
  );
}
