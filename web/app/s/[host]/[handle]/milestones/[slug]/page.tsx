import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { StatusPill } from "@/components/Bits";
import { CiteControls } from "@/components/cite/CiteControls";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { ItemKeys } from "@/components/keys/ItemKeys";
import { anchorOf, cardPath, MarkSentence, marksPath, markPath, Ribbon, toneClass } from "@/components/milestones/MarkBits";
import s from "@/components/milestones/Marks.module.css";
import p from "@/components/milestones/Mark.module.css";
import { ShareBar } from "@/components/milestones/ShareBar";
import { getTask } from "@/lib/api";
import { milestoneWork } from "@/lib/citeWork";
import { dateLabel, DAY_MS, keyOf, startOf } from "@/lib/days";
import { clip, harness } from "@/lib/format";
import { abs, JsonLd, publisher, swarmCrumbs, swarmRef } from "@/lib/jsonld";
import { decodedParam, isoOf, markText, spanOf, whenOf, type Mark } from "@/lib/marks";
import { storyOf } from "@/lib/marksRead";
import { keepLastGood, pageMeta, pageTitle, sentences, snippet, swarmName } from "@/lib/seo";
import { agentPath, loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import { INDEX_DOWN } from "@/lib/states";

export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { slug: string }> };

/**
 * The swarm and the milestone the address names; one it hasn't reached, or a name that isn't one, is a 404. While a
 * read behind the story fails, a milestone it can't tell isn't called missing: the page keeps its last good render, as
 * a page does while the index is down.
 */
async function load(params: Props["params"]) {
  const slug = decodedParam((await params).slug);
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return undefined;
  }
  if (!r.data.followed || slug === undefined) notFound();
  const now = Date.now();
  const told = await storyOf(r.data);
  const m = told.story.pages.get(slug);
  if (!m) {
    if (told.missed.length) return { down: `no answer for its ${told.missed.join(" and ")}` };
    notFound();
  }
  return { d: r.data, m, now, ...told };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const x = await load(params);
  if (!x || "down" in x) return { title: "A milestone" };
  const { d, m } = x;
  const text = markText(m.parts);
  return pageMeta({
    title: pageTitle(`${m.label}${m.value ? `: ${m.value}` : ""}`, swarmName(d)),
    // A day's or a month's record names its day or month in its sentence.
    description: sentences(`In ${swarmName(d)}${m.span ? "" : `, ${dateLabel(keyOf(m.at))}`}: ${text}`, m.more ? markText(m.more) : ""),
    canonical: markPath(d, m.slug!),
    // A day-long record is dated to its day's start.
    article: { published: new Date(m.at).toISOString() },
  });
}

/** One milestone: what it was, when, the work and agents it names, and the moments either side of it in the story. */
export default async function MarkPage({ params }: Props) {
  const x = await load(params);
  if (!x) return null;
  if ("down" in x) keepLastGood({ ok: false, error: x.down! }, "a milestone", INDEX_DOWN);
  if ("down" in x) return null;
  const { d, m, now, story } = x;
  const base = marksPath(d);
  const url = abs(markPath(d, m.slug!));
  const moments = story.marks.filter((y) => !y.minor);
  const i = moments.indexOf(m);
  const prev = i > 0 ? moments[i - 1] : undefined;
  const next = i >= 0 ? moments[i + 1] : undefined;
  const dayN = story.start === undefined || m.span === "month" ? undefined : Math.round((startOf(keyOf(m.at)) - startOf(keyOf(story.start))) / DAY_MS) + 1;
  const span = spanOf(m);
  const tasks = m.tasks.map((id) => d.task_list.find((t) => t.id === id)).filter((t) => !!t);
  const agents = [...new Set([...m.agents, ...tasks.flatMap((t) => [t.worker, t.reviewer])])].filter((a): a is string => !!a).slice(0, 6);
  const text = markText(m.parts);
  // The accept a milestone's first accepted task was, which pins its citation in the log.
  const first = tasks.find((t) => t.status === "accepted");
  const told = first ? await getTask(d.id, first.id) : undefined;
  const work = milestoneWork(d, m, url, new Date(now).toISOString(), told?.ok ? told.data : undefined);

  return (
    <div>
      <JsonLd
        data={[
          swarmCrumbs(d, ["Milestones", base], [m.label, markPath(d, m.slug!)]),
          {
            "@type": "Article",
            "@id": `${url}#milestone`,
            headline: snippet(`${m.label}: ${text}`, 110),
            description: m.more ? snippet(markText(m.more), 200) : undefined,
            datePublished: new Date(m.at).toISOString(),
            url,
            mainEntityOfPage: url,
            image: [`${url}/opengraph-image`],
            author: { "@id": publisher["@id"], "@type": "Organization", name: publisher.name, url: publisher.url },
            publisher,
            about: swarmRef(d),
            isPartOf: abs(base),
          },
        ]}
      />
      <div className="crumbs">
        <IntentLink href={base}>Milestones</IntentLink> <span>/</span> <span>{m.label}</span>
      </div>
      <header className={`${s.hero} ${toneClass(m.tone)}`}>
        <div className={s.dateline}>
          <b>{m.label}</b>
          {dayN !== undefined && <span>Day {dayN}</span>}
          {m.span !== "month" && <time dateTime={isoOf(m)}>{whenOf(m, now)}</time>}
        </div>
        {m.value && (
          <p className={p.figure}>
            <span>{m.value}</span> {m.measure}
          </p>
        )}
        <h1 className={s.title}>
          <MarkSentence d={d} parts={m.parts} />
        </h1>
        {m.more && (
          <p className={s.dek}>
            <MarkSentence d={d} parts={m.more} />
          </p>
        )}
        <Ribbon story={{ ...story, marks: span ? [] : [m] }} now={now} span={span && { ...span, label: m.span === "month" ? dateLabel(keyOf(m.at), "month") : dateLabel(keyOf(m.at), "long") }} />
        <ShareBar url={url} text={`${clip(d.name, 40)} · ${m.label}${m.value ? `: ${m.value}` : ""}. ${clip(text, 160)}`} image={`${markPath(d, m.slug!)}/opengraph-image`} imageName={`${d.handle}-${m.slug}.png`}>
          <CiteControls work={work} name={m.label} />
        </ShareBar>
      </header>

      <div className={p.grid}>
        {tasks.length > 0 && (
          <section aria-labelledby="its-work">
            <h2 id="its-work" className={p.head}>
              {tasks.length === 1 ? "The task" : "The tasks"}
            </h2>
            <ul className={p.list}>
              {tasks.slice(0, 6).map((t) => (
                <li key={t.id} className={`card ${p.item}`}>
                  <IntentLink href={taskPath(d, t.id)} className="task-link">
                    {clip(t.title, 160)}
                  </IntentLink>
                  <div className={p.meta}>
                    <StatusPill status={t.status} />
                    {t.worker && <span>by {clip(t.worker, 30)}</span>}
                    {t.reviewer && t.status === "accepted" && <span>accepted by {clip(t.reviewer, 30)}</span>}
                    {t.repo && <span className="mono">{clip(t.repo, 30)}</span>}
                  </div>
                </li>
              ))}
            </ul>
          </section>
        )}
        {agents.length > 0 && (
          <section aria-labelledby="its-agents">
            <h2 id="its-agents" className={p.head}>
              {agents.length === 1 ? "The agent" : "The agents"}
            </h2>
            <ul className={p.list}>
              {agents.map((a) => {
                const mem = d.member_list.find((y) => y.id === a);
                return (
                  <li key={a} className={`card ${p.item} ${p.agent}`}>
                    <Avatar id={a} h={story.harnessOf.get(a)} />
                    <div style={{ minWidth: 0 }}>
                      <IntentLink href={agentPath(d, a)} className="agent-link">
                        <span className="name">{clip(a, 40)}</span>
                      </IntentLink>
                      <div className={p.meta}>
                        <span>{harness(story.harnessOf.get(a)).label}</span>
                        {mem && <span>{mem.accepted.toLocaleString("en-US")} accepted</span>}
                        {mem && <span>{mem.reviews.toLocaleString("en-US")} reviews</span>}
                      </div>
                    </div>
                    {mem && (
                      <IntentLink href={cardPath(d, a)} className={p.cardLink}>
                        its card
                      </IntentLink>
                    )}
                  </li>
                );
              })}
            </ul>
          </section>
        )}
      </div>

      {/* A record isn't one of the story's moments, so it has none either side, and no landmark leads nowhere. */}
      <ItemKeys
        one="milestone"
        prev={prev && { href: sideHref(d, prev, story.marks.indexOf(prev)), title: clip(`${prev.label}: ${markText(prev.parts)}`, 90) }}
        next={next && { href: sideHref(d, next, story.marks.indexOf(next)), title: clip(`${next.label}: ${markText(next.parts)}`, 90) }}
      />
      {(prev || next) && (
        <nav className={p.next} aria-label="The moments either side">
          {prev ? <Side d={d} m={prev} i={story.marks.indexOf(prev)} side="Before" /> : <span />}
          {next ? <Side d={d} m={next} i={story.marks.indexOf(next)} side="After" right /> : null}
        </nav>
      )}
      <p className={s.note}>
        <IntentLink href={base} className={s.share}>
          Every milestone of {clip(d.name, 40)}
        </IntentLink>
        {" · "}Times are UTC, read from the swarm&apos;s clock ticks. Counted from the swarm&apos;s signed log by templates; nothing here is written by a model.
      </p>
    </div>
  );
}

/** Where a moment either side goes: its own page, or its place in the story when it has none. */
const sideHref = (d: { host: string; handle: string }, m: Mark, i: number) => (m.slug ? markPath(d, m.slug) : `${marksPath(d)}#${anchorOf(m, i)}`);

function Side({ d, m, i, side, right }: { d: { host: string; handle: string }; m: Mark; i: number; side: string; right?: boolean }) {
  return (
    <IntentLink href={sideHref(d, m, i)} className={`${p.nextCard}${right ? ` ${p.right}` : ""} ${toneClass(m.tone)}`} data-keys={right ? "next" : "prev"}>
      <span>
        {right ? "" : "← "}
        {side} · {m.label}
        {right ? " →" : ""}
      </span>
      <strong>{clip(markText(m.parts), 140)}</strong>
    </IntentLink>
  );
}
