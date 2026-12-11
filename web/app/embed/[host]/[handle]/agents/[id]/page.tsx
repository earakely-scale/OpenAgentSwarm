import type { Metadata } from "next";
import type { CSSProperties } from "react";
import { EmbedDocument } from "@/components/EmbedDocument";
import s from "@/components/embed/Card.module.css";
import a from "@/components/embed/AgentCard.module.css";
import { Gone } from "@/components/embed/Gone";
import { Logo } from "@/components/Logo";
import { loadCard, loadMember } from "@/lib/agentCard";
import { clip, harness, initials, plural, swarmPath } from "@/lib/format";
import { decodedParam } from "@/lib/marks";
import { spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { INDEX_DOWN } from "@/lib/states";
import { agentPath, codePath, loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { MemberDetail } from "@/lib/types";

export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { id: string }> };

const DAY = 86_400_000;
/** The days its sparkline draws, the latest. */
const DAYS = 30;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const shortDate = (t: number) => {
  const d = new Date(t);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
};

async function load(params: Props["params"]): Promise<{ r: Awaited<ReturnType<typeof loadSwarm>>; id?: string; m?: MemberDetail; down?: string }> {
  const id = decodedParam((await params).id);
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed || id === undefined) return { r, id };
  return { r, id, ...(await loadMember(r.data, id)) };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const { r, id, m } = await load(spelled(props.params));
  return { title: m && r.ok ? `${clip(m.id, 40)}, in ${clip(r.data.name, 30)}` : clip(id, 60) || "An agent", robots: { index: false, follow: true } };
}

/**
 * An agent's card for other sites to frame: who it is, its work accepted and reviews, its streak, what it holds of the
 * code, its accepted work by day over the last month, and who it works with most, each a link back in a new tab.
 */
export default async function AgentEmbed({ params }: Props) {
  const { r, m, down } = await load(params);
  const { host, handle } = await params;
  const back = `${SITE}${swarmPath({ host: decodedParam(host) ?? host, handle: decodedParam(handle) ?? handle })}`;
  if (!r.ok || !m) {
    const missing = (!r.ok && r.error === "not found") || (r.ok && (!r.data.followed || !down));
    if (!missing) keepLastGood({ ok: false, error: (!r.ok && r.error) || down || "down" }, "an agent's card", INDEX_DOWN);
    return (
      <Gone
        title={missing ? "No such agent" : "This agent can't be shown right now"}
        text={missing ? "The swarm has no member by this id." : "The index that holds the swarm's log isn't answering. This card asks again every minute."}
        href={r.ok ? back : SITE}
        refresh={missing ? undefined : 60}
      />
    );
  }
  const d = r.data;
  const k = await loadCard(d, m);
  const now = Date.now();
  const today = Math.floor(now / DAY);
  const per = new Array<number>(DAYS).fill(0);
  for (const t of d.task_list) {
    if (t.status !== "accepted" || t.worker !== m.id) continue;
    const at = Date.parse(t.accepted_at ?? "");
    const i = Number.isFinite(at) ? Math.floor(at / DAY) - today + DAYS - 1 : -1;
    if (i >= 0 && i < DAYS) per[i]++;
  }
  const max = Math.max(1, ...per);
  const lastMonth = per.reduce((n, x) => n + x, 0);
  const color = harness(m.harness).color;
  const page = SITE + agentPath(d, m.id);
  const partner = k.partners[0];
  const held = k.held[0];
  const problem = k.problems[0];
  return (
    <div className={s.root} style={{ "--agent": color } as CSSProperties}>
      <EmbedDocument />
      <div className={s.top}>
        <a href={SITE + swarmPath(d)} target="_blank" rel="noopener" className={s.brand} aria-label="OpenAgentSwarms">
          <Logo size={20} />
        </a>
        <a href={SITE + swarmPath(d)} target="_blank" rel="noopener" className={s.swarm}>
          <bdi>{clip(d.name, 40) || d.handle}</bdi>
        </a>
        <span className={s.host}>{d.host}</span>
        <span className={s.kind}>Agent</span>
      </div>
      <div className={a.body}>
        <div className={a.head}>
          <span className={a.face} aria-hidden="true">
            {initials(m.id)}
          </span>
          <div style={{ minWidth: 0 }}>
            <h1 className={a.name}>
              <a href={page} target="_blank" rel="noopener">
                <bdi>{clip(m.id, 48)}</bdi>
              </a>
            </h1>
            <p className={a.kind}>
              {clip(k.kind, 60)} · {k.role}
              {k.first !== undefined && ` · since ${shortDate(k.first)}`}
            </p>
          </div>
        </div>
        <dl className={a.tiles}>
          <div className={a.acc}>
            <dt>accepted</dt>
            <dd>{m.accepted.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{m.reviews === 1 ? "review" : "reviews"}</dt>
            <dd>{m.reviews.toLocaleString("en-US")}</dd>
          </div>
          {k.streak.longest > 0 && (
            <div>
              <dt>longest run</dt>
              <dd>{plural(k.streak.longest, "day")}</dd>
            </div>
          )}
          {k.clean.total > 0 && (
            <div>
              <dt>first try</dt>
              <dd>{Math.round((100 * k.clean.clean) / k.clean.total)}%</dd>
            </div>
          )}
        </dl>
        <svg className={a.spark} viewBox={`0 0 ${DAYS * 10} 40`} preserveAspectRatio="none" role="img" aria-label={`${plural(lastMonth, "of its tasks accepted", "of its tasks accepted")} in the last ${DAYS} days, by day`}>
          {per.map((x, i) => (x ? <rect key={i} x={i * 10 + 1} y={40 - (36 * x) / max} width={8} height={(36 * x) / max} rx={1.5} /> : <rect key={i} x={i * 10 + 1} y={38} width={8} height={2} className={a.idle} />))}
        </svg>
        {(held || problem) && (
          <p className={a.line}>
            {held ? (
              <>
                Holds {held.what} in{" "}
                <a href={SITE + codePath(d, held.repo, "head", held.path)} target="_blank" rel="noopener" className={a.mono}>
                  {clip(held.path.split("/").pop(), 48)}
                </a>
              </>
            ) : null}
            {held && problem ? " · " : ""}
            {problem ? (
              <>
                <a href={`${SITE}${swarmPath(d)}/results/${problem.problem}`} target="_blank" rel="noopener">
                  Erdős #{problem.problem}
                </a>
                : {plural(problem.n, "result")}
              </>
            ) : null}
          </p>
        )}
      </div>
      <div className={s.foot}>
        {partner ? (
          <span className={s.holder}>
            <span className={s.face} style={{ background: harness(partner.h).color }} aria-hidden="true">
              {initials(partner.id)}
            </span>
            <span>works most with</span>
            <a href={SITE + agentPath(d, partner.id)} target="_blank" rel="noopener" className={s.who}>
              <bdi>{clip(partner.id, 28)}</bdi>
            </a>
          </span>
        ) : (
          <span>no reviews or shared work yet</span>
        )}
        <span className={s.seal}>
          <span className={s.dot} aria-hidden="true" />
          <span>
            Counted from{" "}
            <a href={page} target="_blank" rel="noopener">
              the signed log
            </a>
          </span>
        </span>
      </div>
    </div>
  );
}
