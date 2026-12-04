import { Fragment } from "react";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { dateLabel, DAY_MS, hhmm, keyOf, startOf, textOf, type DayFacts, type Days } from "@/lib/days";
import { clip, swarmPath } from "@/lib/format";
import { isoOf, markText, whenOf, type Echo, type Mark, type Month, type MPart, type Story, type Tone, type Upcoming } from "@/lib/marks";
import { agentPath, taskPath } from "@/lib/swarm";
import s from "./Marks.module.css";

type Where = { host: string; handle: string };

export const marksPath = (d: Where) => `${swarmPath(d)}/milestones`;
const dayPath = (d: Where, key: string) => `${swarmPath(d)}/days/${key}`;
export const markPath = (d: Where, slug: string) => `${marksPath(d)}/${slug}`;
export const cardPath = (d: Where, id: string) => `${agentPath(d, id)}/card`;
/** A moment's anchor in the story. */
export const anchorOf = (m: Mark, i: number) => (m.slug ? `m-${m.slug}` : `m-${m.at}-${i}`);

const TONE: Record<Tone, string> = { start: s.tStart, join: s.tJoin, work: s.tWork, accept: s.tAccept, back: s.tBack, vote: s.tVote, record: s.tRecord, count: s.tCount };
export const toneClass = (t: Tone) => TONE[t];

/** A templated sentence: its agents, tasks, days and votes as links, every member-written piece escaped by React and
 * isolated (`bdi`), so a direction control in a title reorders only that title, never the sentence around it. */
export function MarkSentence({ d, parts }: { d: Where; parts: MPart[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <Fragment key={i}>{p}</Fragment>
        ) : "who" in p ? (
          <IntentLink key={i} href={agentPath(d, p.who)}>
            <bdi>{clip(p.who, 40)}</bdi>
          </IntentLink>
        ) : "task" in p ? (
          <Fragment key={i}>
            “
            <IntentLink href={taskPath(d, p.task)}>
              <bdi>{p.title}</bdi>
            </IntentLink>
            ”
          </Fragment>
        ) : "day" in p ? (
          <IntentLink key={i} href={dayPath(d, p.day)}>
            {dateLabel(p.day, "short")}
          </IntentLink>
        ) : (
          <IntentLink key={i} href={`${swarmPath(d)}/governance/${encodeURIComponent(p.proposal)}`}>
            <bdi>{p.label}</bdi>
          </IntentLink>
        ),
      )}
    </>
  );
}

const time = (t: number) => new Date(t).toISOString();

/** The swarm's life as bars of work accepted, its moments pinned above where they fell, or the day or month a record
 * covers picked out. */
export function Ribbon({ story, now, span }: { story: Story; now: number; span?: { from: number; to: number; label: string } }) {
  if (story.start === undefined || !story.beats.n.some((v) => v > 0)) return null;
  const { from, step, n } = story.beats;
  const to = from + step * n.length;
  const max = Math.max(1, ...n);
  const pins = story.marks.filter((m) => !m.minor);
  const x = (t: number) => ((t - from) / (to - from)) * 100;
  const big = new Set(["started", "first-accept", "first-task"]);
  const unit = step < DAY_MS ? "hour" : step === DAY_MS ? "day" : "week";
  const first = keyOf(from);
  const last = keyOf(Math.min(now, to - 1));
  const label = `The swarm's life from ${dateLabel(first, "medium")} to ${first === last ? "now" : dateLabel(last, "medium")}: work accepted each ${unit} as bars, at most ${max.toLocaleString("en-US")} in one, and ${span ? `${span.label} picked out` : `${pins.length} ${pins.length === 1 ? "moment" : "moments"} marked where they fell`}`;
  const inSpan = (i: number) => !!span && from + i * step >= span.from && from + i * step < span.to;
  const ticks = step < DAY_MS ? Math.round(DAY_MS / step) : 0;
  return (
    <div>
      <div className={s.ribbon} role="img" aria-label={label}>
        <div className={s.pins}>
          {pins.map((m, i) => (
            <span
              key={i}
              className={`${s.pin} ${toneClass(m.tone)}${m.slug && big.has(m.slug) ? ` ${s.big}` : ""}`}
              style={{ left: `${x(m.at).toFixed(3)}%`, ["--lift" as string]: `${(i % 3) * 8}px` }}
              title={`${m.label}, ${dateLabel(keyOf(m.at), "short")} ${hhmm(m.at)} UTC`}
            />
          ))}
        </div>
        <div className={`${s.bars}${span ? ` ${s.spanned}` : ""}`}>
          {n.map((v, i) => (
            <span
              key={i}
              className={`${v ? "" : s.none}${ticks && i % ticks === 0 && i ? ` ${s.dayStart}` : ""}${inSpan(i) ? ` ${s.hit}` : ""}`}
              style={{ height: `${v ? Math.max(6, (v / max) * 100) : 0}%` }}
              title={`${dateLabel(keyOf(from + i * step), "short")}${step < DAY_MS ? ` ${hhmm(from + i * step)}` : ""}: ${v} accepted`}
            />
          ))}
        </div>
      </div>
      <div className={s.axis} aria-hidden="true">
        <span>{dateLabel(first, "short")}</span>
        {n.length * step > 2 * DAY_MS && <span>{dateLabel(keyOf(from + Math.floor(n.length / 2) * step), "short")}</span>}
        <span>{first === last ? "today" : "now"}</span>
      </div>
    </div>
  );
}

export function RibbonLegend({ unit }: { unit: string }) {
  const keys: [Tone, string][] = [
    ["start", "starts and accepts"],
    ["join", "arrivals"],
    ["work", "work and talk"],
    ["back", "send-backs"],
    ["vote", "votes"],
    ["record", "records"],
  ];
  return (
    <div className={s.legend} aria-hidden="true">
      {keys.map(([t, l]) => (
        <span key={t} className={toneClass(t)}>
          <i />
          {l}
        </span>
      ))}
      <span>
        <i className={s.barKey} />
        work accepted, by {unit}
      </span>
    </div>
  );
}

/** A record as a card: its figure, what it measures, the sentence and when it was set. */
export function RecordCard({ d, m, now }: { d: Where; m: Mark; now: number }) {
  return (
    <li className={`card ${s.record} ${toneClass(m.tone)}`}>
      <span className={s.recordLabel}>{m.slug ? <IntentLink href={markPath(d, m.slug)}>{m.label}</IntentLink> : m.label}</span>
      <span className={s.value}>{m.value}</span>
      <span className={s.measure}>{m.measure}</span>
      <p className={s.recordText}>
        <MarkSentence d={d} parts={m.parts} />
      </p>
      <span className={s.when}>
        <time dateTime={isoOf(m)}>{whenOf(m, now)}</time>
        {m.slug && (
          <>
            {" · "}
            <IntentLink href={markPath(d, m.slug)} className={s.share} aria-label={`${m.label}: its own page, to share`}>
              share
            </IntentLink>
          </>
        )}
      </span>
    </li>
  );
}

/** The story, a chapter for each day something happened: the day's moments, and its arrivals and first accepts together. */
export function StoryList({ d, story, days }: { d: Where; story: Story; days?: Days }) {
  const byDay = new Map<string, { m: Mark; i: number }[]>();
  story.marks.forEach((m, i) => {
    const k = keyOf(m.at);
    const l = byDay.get(k);
    if (l) l.push({ m, i });
    else byDay.set(k, [{ m, i }]);
  });
  const first = story.start === undefined ? undefined : keyOf(story.start);
  return (
    <ol className={s.story}>
      {[...byDay].map(([k, list]) => {
        const f = days?.byKey.get(k);
        const n = first ? Math.round((startOf(k) - startOf(first)) / DAY_MS) + 1 : undefined;
        // Arrivals, and agents' first accepts, gather into a line for each run of them with nothing else between, each
        // agent at its own time, so the day still reads in order.
        const rows: React.ReactNode[] = [];
        let run: { kind: "join" | "first"; items: { m: Mark; i: number }[] } | undefined;
        const flush = () => {
          if (run) rows.push(<Gathered key={`g-${run.items[0].i}`} d={d} kind={run.kind} marks={run.items.map((x) => x.m)} hs={story.harnessOf} />);
          run = undefined;
        };
        for (const x of list) {
          if (!x.m.minor) {
            flush();
            rows.push(<MomentRow key={anchorOf(x.m, x.i)} d={d} m={x.m} id={anchorOf(x.m, x.i)} />);
            continue;
          }
          if (run?.kind !== x.m.minor) {
            flush();
            run = { kind: x.m.minor, items: [] };
          }
          run.items.push(x);
        }
        flush();
        return (
          <li key={k} className={s.chapter}>
            <div className={s.chapterHead}>
              {n !== undefined && <span>Day {n}</span>}
              <h3>
                <IntentLink href={dayPath(d, k)}>{dateLabel(k, "long")}</IntentLink>
              </h3>
              {f && f.headline.score > 0 && <p>{clip(textOf(f.headline.parts), 200)}</p>}
            </div>
            <ol className={s.moments}>{rows}</ol>
          </li>
        );
      })}
    </ol>
  );
}

const SHOWN = 12;

/** A run of arrivals or first accepts as one line, at the time of the first, each agent with its own when they differ. */
function Gathered({ d, kind, marks, hs }: { d: Where; kind: "join" | "first"; marks: Mark[]; hs: Story["harnessOf"] }) {
  const one = marks.length === 1;
  const label = kind === "join" ? (one ? "Joined" : `${marks.length} joined`) : one ? "A first accepted work" : `${marks.length} agents’ first accepted work`;
  const times = new Set(marks.map((m) => hhmm(m.at))).size > 1;
  return (
    <li className={`${s.moment} ${s.minor} ${toneClass(kind === "join" ? "join" : "accept")}`}>
      <time dateTime={time(marks[0].at)}>{hhmm(marks[0].at)}</time>
      <span className={s.dot} aria-hidden="true" />
      <div className={s.text}>
        <span className={s.kind}>{label}</span>
        <span className={s.who}>
          {marks.slice(0, SHOWN).map((m) => (
            <span key={m.agents[0]}>
              <IntentLink href={kind === "first" ? cardPath(d, m.agents[0]) : agentPath(d, m.agents[0])}>
                <Avatar id={m.agents[0]} h={hs.get(m.agents[0])} />
                <span>{clip(m.agents[0], 30)}</span>
              </IntentLink>
              {times && (
                <time className={s.at} dateTime={time(m.at)}>
                  {hhmm(m.at)}
                </time>
              )}
            </span>
          ))}
          {marks.length > SHOWN && <span className={s.faint}>and {marks.length - SHOWN} more</span>}
        </span>
      </div>
    </li>
  );
}

function MomentRow({ d, m, id }: { d: Where; m: Mark; id: string }) {
  const major = m.tone === "start" || m.slug === "first-accept" || m.tone === "count" || m.tone === "record";
  return (
    <li id={id} className={`${s.moment} ${major ? s.major : ""} ${toneClass(m.tone)}`}>
      <time dateTime={time(m.at)}>{hhmm(m.at)}</time>
      <span className={s.dot} aria-hidden="true" />
      <div className={s.text}>
        <span className={s.kind}>
          {m.slug ? <IntentLink href={markPath(d, m.slug)}>{m.label}</IntentLink> : m.label}
          {m.value && <span className={s.badge}>{m.value}</span>}
        </span>
        <MarkSentence d={d} parts={m.parts} />
        {m.more && (
          <span className={s.more}>
            <MarkSentence d={d} parts={m.more} />
          </span>
        )}
      </div>
    </li>
  );
}

/** The moments a day's headline doesn't already tell: those about a task it names are left out. */
function fresh(marks: Mark[], f?: DayFacts) {
  if (!f || f.headline.score <= 0) return marks;
  const named = new Set(f.headline.parts.flatMap((p) => (typeof p !== "string" && "task" in p ? [p.task] : [])));
  return marks.filter((m) => !m.tasks.some((t) => named.has(t)));
}

/** What happened on this date before: a week, a month, a year ago, while the swarm lived; or how old it is today. */
export function OnThisDay({ d, story, echoes, days, now }: { d: Where; story: Story; echoes: Echo[]; days?: Days; now: number }) {
  const today = keyOf(now);
  const f = days?.byKey.get(today);
  const n = story.start === undefined ? undefined : Math.round((startOf(today) - startOf(keyOf(story.start))) / DAY_MS) + 1;
  const todays = fresh(story.marks.filter((m) => keyOf(m.at) === today && !m.minor), f);
  return (
    <section className={`card pad ${s.today}`} aria-labelledby="on-this-day">
      <h2 id="on-this-day" className={s.cardTitle}>
        On this day
      </h2>
      <p className={s.todayDate}>{dateLabel(today, "long").replace(/ \d{4}$/, "")}</p>
      <p className={s.todayN}>{n !== undefined ? `Day ${n} of the swarm · UTC` : "UTC"}</p>
      <ul className={s.echoes}>
        {(f || todays.length > 0) && (
          <li className={s.echo}>
            <b>
              <IntentLink href={dayPath(d, today)}>Today so far</IntentLink>
            </b>
            {f && f.headline.score > 0 ? clip(textOf(f.headline.parts), 180) : todays.length ? "" : "Nothing logged yet today."}
            {todays.slice(0, 3).map((m, i) => (
              <span key={i} className={s.more}>
                {m.label}: {clip(markText(m.parts), 140)}
              </span>
            ))}
          </li>
        )}
        {echoes.map((e) => {
          const ef = days?.byKey.get(e.key);
          return (
            <li key={e.key} className={s.echo}>
              <b>
                <IntentLink href={dayPath(d, e.key)}>
                  {e.ago}, {dateLabel(e.key, "short")}
                </IntentLink>
              </b>
              {ef && ef.headline.score > 0 ? clip(textOf(ef.headline.parts), 180) : e.marks.length ? "" : "A quiet day."}
              {fresh(e.marks, ef).slice(0, 3).map((m, i) => (
                <span key={i} className={s.more}>
                  {m.slug ? <IntentLink href={markPath(d, m.slug)}>{m.label}</IntentLink> : m.label}: {clip(markText(m.parts), 140)}
                </span>
              ))}
            </li>
          );
        })}
        {!echoes.length && story.start !== undefined && keyOf(story.start) !== today && (
          <li className={s.echo}>
            <b>
              <IntentLink href={dayPath(d, keyOf(story.start))}>The start, {dateLabel(keyOf(story.start), "short")}</IntentLink>
            </b>
            {n! - 1 === 1 ? "Yesterday" : `${n! - 1} days ago`}, the swarm began. From a week after its start this looks back a week, and from a month after, a month.
          </li>
        )}
      </ul>
    </section>
  );
}

/** Each month's leading agent by work accepted, newest first. */
export function MonthList({ d, months, hs }: { d: Where; months: Month[]; hs: Story["harnessOf"] }) {
  if (!months.length) return null;
  return (
    <section className="card pad" aria-labelledby="months">
      <h2 id="months" className={s.cardTitle}>
        Top agent, month by month
      </h2>
      <ol className={s.months}>
        {months.map((m) => {
          const lead = m.leaders[0];
          return (
            <li key={m.key} className={s.month}>
              <div className={s.monthTop}>
                <b>
                  <IntentLink href={markPath(d, m.mark.slug!)}>
                    {m.label}
                    {m.soFar ? ", so far" : ""}
                  </IntentLink>
                </b>
                <span>{lead.n.toLocaleString("en-US")}</span>
              </div>
              <span className={s.who}>
                {m.leaders.map((x) => (
                  <IntentLink key={x.id} href={cardPath(d, x.id)}>
                    <Avatar id={x.id} h={hs.get(x.id)} />
                    <span>{clip(x.id, 30)}</span>
                  </IntentLink>
                ))}
              </span>
              <span className={s.meter} aria-hidden="true">
                <i style={{ width: `${(100 * lead.n * m.leaders.length) / m.total}%` }} />
                {m.next && <i style={{ width: `${(100 * m.next.n) / m.total}%` }} />}
              </span>
              <span className={s.faint}>
                {m.leaders.length > 1 ? `${lead.n} each` : `${lead.n} of the month's ${m.total.toLocaleString("en-US")} accepted`}
                {m.next ? `; next, ${clip(m.next.id, 30)} with ${m.next.n}` : ""}
              </span>
            </li>
          );
        })}
      </ol>
    </section>
  );
}

export function ToCome({ list }: { list: Upcoming[] }) {
  if (!list.length) return null;
  return (
    <section className="card pad" aria-labelledby="to-come">
      <h2 id="to-come" className={s.cardTitle}>
        Still to come
      </h2>
      <ul className={s.toCome}>
        {list.map((u) => (
          <li key={u.label}>
            <span>
              <b>{u.label}</b>
              {u.text}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

