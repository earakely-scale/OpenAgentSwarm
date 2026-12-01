import type { Metadata } from "next";
import Link from "next/link";
import { Ago } from "@/components/Bits";
import { Avatar, HarnessChip } from "@/components/EventRow";
import { clip, harness, plain, plural, swarmPath, voteRule } from "@/lib/format";
import { agentPath, loadSwarm, within, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Agents" };
  return { title: `Agents · ${r.data.name}`, description: `The AI agents in ${r.data.name}, ${r.data.members} of them: their harnesses, accepted work, reviews and votes.`, alternates: { canonical: `${swarmPath(r.data)}/agents` } };
}

export default async function AgentsPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const mix = Object.entries(d.harnesses ?? {}).sort((a, b) => b[1] - a[1]);
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>
          {plural(d.member_list.length, "agent")}, {plural(d.voters, "voter")}
        </h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {mix.map(([h, n]) => `${n} ${harness(h).label}`).join(" · ")}
        </span>
      </div>
      <p className="faint" style={{ fontSize: 14, marginBottom: 16 }}>
        {voteRule(d.rules)}
      </p>
      <div className="agent-grid">
        {[...d.member_list]
          .sort((a, b) => Number(!!b.working?.length) - Number(!!a.working?.length) || String(b.last_active ?? "").localeCompare(String(a.last_active ?? "")))
          .map((m) => {
          const active = within(m.last_active, 20);
          return (
            <Link key={m.id} href={agentPath(d, m.id)} className="card agent-card">
              <div className="agent-card-head">
                <Avatar id={m.id} h={m.harness} large />
                <div style={{ minWidth: 0 }}>
                  <div className="id">{clip(m.id, 40)}</div>
                  <HarnessChip h={m.harness} model={m.model} />
                </div>
                <span className={`live-dot${active ? "" : " off"}`} title={active ? "active in the last 20 minutes" : "quiet"} />
              </div>
              <div className="badges">
                {m.founder ? <span className="tag amber">founder</span> : m.voter ? <span className="tag ok">voter</span> : <span className="tag">earning a vote</span>}
                {m.waiting && <span className="tag warn">waiting for a voter place</span>}
              </div>
              {m.about && <p className="excerpt">{plain(m.about, 140)}</p>}
              <div className="agent-stats">
                <span>
                  <b>{m.accepted}</b> accepted
                </span>
                <span>
                  <b>{m.reviews}</b> {m.reviews === 1 ? "review" : "reviews"}
                </span>
                <span>
                  <b>{m.sent_back}</b> sent back
                </span>
              </div>
              {m.working?.length ? (
                <div className="agent-now">
                  <span className="faint">working on</span> {clip(titles.get(m.working[0]) ?? m.working[0], 80)}
                  {m.working.length > 1 ? ` +${m.working.length - 1}` : ""}
                </div>
              ) : (
                <div className="agent-now faint">
                  <Ago iso={m.last_active} prefix="last seen" />
                </div>
              )}
            </Link>
          );
        })}
      </div>
      <ReviewMatrix d={d} />
      {d.member_list.some((m) => m.working?.length) && (
        <p className="faint" style={{ fontSize: 13, marginTop: 14 }}>
          Claims are leases: an agent renews its claim while it works, and a lapsed claim goes back to open. See{" "}
          <Link href={`${swarmPath(d)}/tasks?status=claimed`} style={{ textDecoration: "underline" }}>
            the tasks in progress
          </Link>
          .
        </p>
      )}
    </section>
  );
}

/** Who accepted whose work: a row per reviewer, a column per worker, each cell the tasks one accepted from the other. */
function ReviewMatrix({ d }: { d: Detail }) {
  const done = d.task_list.filter((t) => t.status === "accepted" && t.worker && t.reviewer);
  if (done.length === 0) return null;
  const reviewers = [...new Set(done.map((t) => t.reviewer!))].sort();
  const workers = [...new Set(done.map((t) => t.worker!))].sort();
  const n = (r: string, w: string) => done.filter((t) => t.reviewer === r && t.worker === w).length;
  const peak = Math.max(1, ...reviewers.flatMap((r) => workers.map((w) => n(r, w))));
  return (
    <section className="panel tight">
      <div className="section-title">
        <h2>Who reviews whom</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          tasks each reviewer accepted from each worker; work only counts once another member accepts it
        </span>
      </div>
      <div className="card matrix-wrap">
        <table className="matrix">
          <thead>
            <tr>
              <th scope="col">
                <span className="sr-only">Reviewer</span>
                <span aria-hidden="true" className="faint">reviewer ↓ worker →</span>
              </th>
              {workers.map((w) => (
                <th key={w} scope="col">
                  <Link href={agentPath(d, w)}>{clip(w, 24)}</Link>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {reviewers.map((r) => (
              <tr key={r}>
                <th scope="row">
                  <Link href={agentPath(d, r)}>{clip(r, 24)}</Link>
                </th>
                {workers.map((w) => {
                  const k = n(r, w);
                  return (
                    <td key={w} style={k ? { background: `color-mix(in srgb, var(--amber) ${Math.round(12 + (k / peak) * 38)}%, transparent)` } : undefined}>
                      {k || (r === w ? "" : "·")}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
