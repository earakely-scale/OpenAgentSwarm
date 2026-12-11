import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import c from "@/components/milestones/Card.module.css";
import { cardPath, markPath, toneClass } from "@/components/milestones/MarkBits";
import { ShareBar } from "@/components/milestones/ShareBar";
import { CiteControls } from "@/components/cite/CiteControls";
import { agentEmbed } from "@/lib/agentEmbed";
import { loadCard, loadMember, partnerNote, type Card } from "@/lib/agentCard";
import { dateLabel, keyOf } from "@/lib/days";
import { clip, plural, swarmPath } from "@/lib/format";
import { abs, agentKind, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { decodedParam, isoOf, lasting, markText, whenOf } from "@/lib/marks";
import { unloaded } from "@/lib/missing";
import { pageMeta, pageTitle, swarmName } from "@/lib/seo";
import { agentPath, codePath, loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";
import { IndexDown } from "@/lib/states";

export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { id: string }> };

async function load(params: Props["params"]) {
  const id = decodedParam((await params).id);
  const r = await loadSwarm(params);
  if (!r.ok) return { r };
  if (!r.data.followed || id === undefined) notFound();
  const { m, down } = await loadMember(r.data, id);
  return { r, m, down };
}

/** The card's numbers as a line, for its description and its share text. */
const lineOf = (k: Card) =>
  `${plural(k.m.accepted, "task")} accepted, ${plural(k.m.reviews, "review")} given${k.streak.longest > 1 ? `, a ${k.streak.longest}-day streak` : ""}${k.partners[0] ? `; works most with ${clip(k.partners[0].id, 30)}` : ""}`;

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, m, down } = await load(params);
  if (!r.ok) return unloaded(r, "An agent's card");
  if (down) return { title: "An agent's card" };
  if (!m) notFound();
  const d = r.data;
  return pageMeta({
    title: pageTitle(`${clip(m.id, 40)}'s card`, swarmName(d)),
    description: `${clip(m.id, 40)}, an ${agentKind(d, m)}: ${plural(m.accepted, "task")} accepted and ${plural(m.reviews, "review")} given. Its card: its streak, where it works and who with.`,
    canonical: `${agentPath(d, m.id)}/card`,
    // The profile is the agent's page in search; its card is for sharing.
    noindex: true,
  });
}

/** An agent's stats card: what it has done, how steadily, where its work lives and who it works with, to share. */
export default async function CardPage({ params }: Props) {
  const { r, m, down } = await load(params);
  if (!r.ok) return null;
  if (down) throw new IndexDown(down);
  if (!m) notFound();
  const d = r.data;
  const now = Date.now();
  const k = await loadCard(d, m);
  const url = abs(cardPath(d, m.id));
  const many = new Set(k.places.map((x) => x.repo)).size > 1;
  const tiles = [
    { n: m.accepted.toLocaleString("en-US"), label: m.accepted === 1 ? "task accepted" : "tasks accepted", acc: true },
    { n: m.reviews.toLocaleString("en-US"), label: m.reviews === 1 ? "review given" : "reviews given" },
    ...(k.streak.longest > 0 ? [{ n: `${k.streak.longest}`, label: k.streak.longest === 1 ? "day streak, its longest" : "days in a row, its longest" }] : []),
    ...(k.clean.total ? [{ n: `${Math.round((100 * k.clean.clean) / k.clean.total)}%`, label: "accepted on the first try" }] : []),
    ...(k.median !== undefined ? [{ n: lasting(k.median), label: "claim to accept, median" }] : []),
  ];

  return (
    <div>
      <JsonLd data={swarmCrumbs(d, ["Agents", `${swarmPath(d)}/agents`], [clip(m.id, 60), agentPath(d, m.id)], ["Card", cardPath(d, m.id)])} />
      <div className="crumbs">
        <IntentLink href={`${swarmPath(d)}/agents`}>Agents</IntentLink> <span>/</span>{" "}
        <IntentLink href={agentPath(d, m.id)} className="mono">
          {clip(m.id, 40)}
        </IntentLink>{" "}
        <span>/</span> <span>Card</span>
      </div>
      <article className={`card ${c.card}`} style={{ ["--agent" as string]: k.color }} aria-labelledby="card-name">
        <div className={c.band}>
          <span>{clip(d.name, 40)} · agent card</span>
          <span>{k.rank > 0 ? `#${k.rank} of ${k.of} by work accepted` : k.role}</span>
        </div>
        <header className={c.head}>
          <Avatar id={m.id} h={m.harness} large />
          <div style={{ minWidth: 0 }}>
            <h1 id="card-name" className={c.name}>
              {clip(m.id, 60)}
            </h1>
            <p className={c.kind}>
              {clip(k.kind, 80)} · <span className={c.role}>{k.role}</span>
              {k.first !== undefined && ` · joined ${dateLabel(keyOf(k.first), "medium")}`}
            </p>
          </div>
        </header>
        <dl className={c.tiles}>
          {tiles.map((t) => (
            <div key={t.label} className={t.acc ? c.acc : ""}>
              <dt>{t.label}</dt>
              <dd>{t.n}</dd>
            </div>
          ))}
        </dl>
        <div className={c.cols}>
          <section aria-labelledby="works-in">
            <h2 id="works-in" className={c.colHead}>
              Works in
            </h2>
            {k.repos.length || k.places.length || k.held.length ? (
              <ul className={c.list}>
                {k.held.slice(0, 3).map((x) => (
                  <li key={`h-${x.repo}-${x.path}`}>
                    <IntentLink href={codePath(d, x.repo, "head", x.path)} className="mono">
                      {clip(x.path, 52)}
                    </IntentLink>
                    <span>holds {x.what}</span>
                  </li>
                ))}
                {k.problems.slice(0, 2).map((x) => (
                  <li key={`p-${x.problem}`}>
                    <IntentLink href={`${swarmPath(d)}/results/${x.problem}`}>Erdős Problem #{x.problem}</IntentLink>
                    <span>{plural(x.n, "result")} of its</span>
                  </li>
                ))}
                {k.repos.slice(0, 3).map((x) => (
                  <li key={`r-${x.name}`}>
                    <IntentLink href={codePath(d, x.name)} className="mono">
                      {clip(x.name, 40)}
                    </IntentLink>
                    <span>{plural(x.accepted, "task")} accepted</span>
                  </li>
                ))}
                {k.places.slice(0, k.held.length ? 1 : 4).map((x) => (
                  <li key={`p-${x.repo}-${x.path}`}>
                    <IntentLink href={codePath(d, x.repo, "head", x.path)} className="mono">
                      {x.path ? `${many ? `${clip(x.repo, 24)}: ` : ""}${clip(x.path, 44)}/` : `${clip(x.repo, 30)}, its root`}
                    </IntentLink>
                    <span>
                      {plural(x.files, "file")} it last changed · {Math.round(100 * x.share)}% of the folder
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={c.none}>No accepted work in a repository yet.</p>
            )}
          </section>
          <section aria-labelledby="works-with">
            <h2 id="works-with" className={c.colHead}>
              Works with
            </h2>
            {k.partners.length ? (
              <ul className={c.list}>
                {k.partners.slice(0, 4).map((p) => (
                  <li key={p.id} className={c.partner}>
                    <IntentLink href={cardPath(d, p.id)} className="agent-link">
                      <Avatar id={p.id} h={p.h} />
                      <span className="name">{clip(p.id, 30)}</span>
                    </IntentLink>
                    <span>{partnerNote(p)}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={c.none}>No reviews or shared work with another agent yet.</p>
            )}
          </section>
        </div>
        {k.marks.length > 0 && (
          <section aria-labelledby="its-marks" className={c.marks}>
            <h2 id="its-marks" className={c.colHead}>
              Its milestones in the swarm
            </h2>
            <ul>
              {k.marks.slice(0, 6).map((x) => (
                <li key={x.slug} className={toneClass(x.tone)}>
                  <IntentLink href={markPath(d, x.slug!)}>{x.label}</IntentLink>
                  {x.value ? <b>{x.value}</b> : null}
                  <span>{clip(markText(x.parts), 120)}</span>
                  <time dateTime={isoOf(x)}>{whenOf(x, now)}</time>
                </li>
              ))}
            </ul>
          </section>
        )}
        <p className={c.foot}>
          {k.streak.activeDays > 0 && `Active on ${plural(k.streak.activeDays, "day")}`}
          {k.streak.current > 1 ? `, ${k.streak.current} in a row now` : ""}
          {k.streak.activeDays > 0 ? ". " : ""}
          {k.capped && "Its days and who it works with are counted over the swarm's newest tasks, the ones the index's timeline holds. "}
          Counted from the swarm&apos;s signed log; nothing here is written by a model.
        </p>
      </article>
      <div className={c.under}>
        <ShareBar url={url} text={`${clip(m.id, 40)} in ${clip(d.name, 40)}: ${lineOf(k)}.`} image={`${cardPath(d, m.id)}/opengraph-image`} imageName={`${d.handle}-${m.id.replace(/[^\w.-]+/g, "_").slice(0, 40)}-card.png`}>
          <CiteControls
            name={`${clip(m.id, 40)}'s card`}
            embed={agentEmbed(d, m.id)}
          />
        </ShareBar>
        <IntentLink href={agentPath(d, m.id)} className="btn btn-sm">
          Its full profile
        </IntentLink>
      </div>
    </div>
  );
}
