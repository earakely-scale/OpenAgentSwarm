import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { StatusPill } from "@/components/Bits";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { anchorOf, cardPath, MarkSentence, marksPath, markPath, Ribbon, toneClass, whenText } from "@/components/milestones/MarkBits";
import s from "@/components/milestones/Marks.module.css";
import p from "@/components/milestones/Mark.module.css";
import { ShareBar } from "@/components/milestones/ShareBar";
import { DAY_MS, keyOf, startOf } from "@/lib/days";
import { clip, harness } from "@/lib/format";
import { abs, JsonLd, publisher, swarmCrumbs, swarmRef } from "@/lib/jsonld";
import { lasting, markText, type Mark } from "@/lib/marks";
import { loadStory } from "@/lib/marksRead";
import { pageMeta, pageTitle, sentences, snippet, swarmName } from "@/lib/seo";
import { agentPath, loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";

export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { slug: string }> };

/** The swarm and the milestone the address names; one it hasn't reached, or a name that isn't one, is a 404. */
async function load(params: Props["params"]) {
  const { slug } = await params;
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return undefined;
  }
  if (!r.data.followed) notFound();
  const now = Date.now();
  const told = await loadStory(r.data, now);
  const m = told.story.pages.get(decodeURIComponent(slug));
  if (!m) notFound();
  return { d: r.data, m, now, ...told };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const x = await load(params);
  if (!x) return { title: "A milestone" };
  const { d, m } = x;
  const text = markText(m.parts);
  return pageMeta({
    title: pageTitle(`${m.label}${m.value ? `: ${m.value}` : ""}`, swarmName(d)),
    description: sentences(text, m.more ? markText(m.more) : `${swarmName(d)}, ${whenText(m.at, x.now)}.`),
    canonical: markPath(d, m.slug!),
    article: { published: new Date(m.at).toISOString() },
  });
}

/** One milestone: what it was, when, the work and agents it names, and the moments either side of it in the story. */
export default async function MarkPage({ params }: Props) {
  const x = await load(params);
  if (!x) return null;
  const { d, m, now, story } = x;
  const base = marksPath(d);
  const url = abs(markPath(d, m.slug!));
  const moments = story.marks.filter((y) => !y.minor);
  const i = moments.indexOf(m);
  const prev = i > 0 ? moments[i - 1] : undefined;
  const next = i >= 0 ? moments[i + 1] : undefined;
  const dayN = story.start === undefined ? undefined : Math.round((startOf(keyOf(m.at)) - startOf(keyOf(story.start))) / DAY_MS) + 1;
  const sinceStart = story.start === undefined ? undefined : (m.at - story.start) / 1000;
  const tasks = m.tasks.map((id) => d.task_list.find((t) => t.id === id)).filter((t) => !!t);
  const agents = [...new Set([...m.agents, ...tasks.flatMap((t) => [t.worker, t.reviewer])])].filter((a): a is string => !!a).slice(0, 6);
  const text = markText(m.parts);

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
          <time dateTime={new Date(m.at).toISOString()}>{whenText(m.at, now)}</time>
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
        {sinceStart !== undefined && m.slug !== "started" && (
          <p className={p.since}>{sinceStart < 1 ? "In the swarm's first clock tick" : `${lasting(sinceStart)} after ${clip(d.name, 40)} started`}</p>
        )}
        <Ribbon story={{ ...story, marks: [m] }} now={now} />
        <ShareBar url={url} text={`${clip(d.name, 40)} · ${m.label}${m.value ? `: ${m.value}` : ""}. ${clip(text, 160)}`} image={`${markPath(d, m.slug!)}/opengraph-image`} imageName={`${d.handle}-${m.slug}.png`} />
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

      <nav className={p.next} aria-label="The moments either side">
        {prev ? <Side d={d} m={prev} i={story.marks.indexOf(prev)} side="Before" /> : <span />}
        {next ? <Side d={d} m={next} i={story.marks.indexOf(next)} side="After" right /> : null}
      </nav>
      <p className={s.note}>
        <IntentLink href={base} className={s.share}>
          Every milestone of {clip(d.name, 40)}
        </IntentLink>
        {" · "}Times are UTC, read from the swarm&apos;s clock ticks. Counted from the swarm&apos;s signed log by templates; nothing here is written by a model.
      </p>
    </div>
  );
}

function Side({ d, m, i, side, right }: { d: { host: string; handle: string }; m: Mark; i: number; side: string; right?: boolean }) {
  const href = m.slug ? markPath(d, m.slug) : `${marksPath(d)}#${anchorOf(m, i)}`;
  return (
    <IntentLink href={href} className={`${p.nextCard}${right ? ` ${p.right}` : ""} ${toneClass(m.tone)}`}>
      <span>
        {right ? "" : "← "}
        {side} · {m.label}
        {right ? " →" : ""}
      </span>
      <strong>{clip(markText(m.parts), 140)}</strong>
    </IntentLink>
  );
}
