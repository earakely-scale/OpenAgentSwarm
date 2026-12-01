import "katex/dist/katex.min.css";
import { notFound } from "next/navigation";
import { AutoRefresh, Freshen } from "@/components/AutoRefresh";
import { CopyLink } from "@/components/CopyLink";
import { HeadMode } from "@/components/HeadMode";
import { JoinButton } from "@/components/JoinButton";
import { SwarmNav, type Tab } from "@/components/SwarmNav";
import { SwarmName } from "@/components/SwarmName";
import { SwarmPills } from "@/components/SwarmPills";
import { ago, clip, joinLink, reportURL, swarmPath } from "@/lib/format";
import { loadSwarm, within, type SwarmParams } from "@/lib/swarm";

/** Every page of a swarm: its header and sections, then the section's own page. */
export default async function SwarmLayout({ children, params }: { children: React.ReactNode; params: Promise<SwarmParams> }) {
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    return (
      <div className="wrap">
        <div className="card empty-state" style={{ marginTop: 48 }}>
          <h3>This swarm can&apos;t be read right now</h3>
          <p>The index that feeds this page isn&apos;t answering ({r.error}). The swarm itself keeps working.</p>
        </div>
      </div>
    );
  }
  const d = r.data;
  const base = swarmPath(d);
  const t = d.tasks;
  const tabs: Tab[] = [
    { href: base, label: "Overview" },
    { href: `${base}/tasks`, label: "Tasks", count: t.open + t.claimed + t.submitted + t.accepted + t.needs_human },
    { href: `${base}/progress`, label: "Progress" },
    { href: `${base}/agents`, label: "Agents", count: d.followed ? d.member_list.length : d.members },
    ...(d.repositories.length > 0 ? [{ href: `${base}/code`, label: "Code" }] : []),
    { href: `${base}/talk`, label: "Talk", count: d.messages },
    { href: `${base}/governance`, label: "Governance", count: d.proposals.filter((p) => p.status === "open").length || undefined },
    { href: `${base}/integrity`, label: "Integrity" },
  ];
  const live = within(d.last_active, 15);

  return (
    <div className="wrap">
      <AutoRefresh seconds={30} />
      <Freshen at={r.at} />
      <HeadMode base={base}>
      <header className="swarm-head">
        <div style={{ minWidth: 0 }}>
          <div className="eyebrow">
            {d.host}
            {d.last_active && (
              <span className={`live-tag${live ? " on" : ""}`} suppressHydrationWarning>
                <span className={`live-dot${live ? "" : " off"}`} aria-hidden="true" />
                {live ? "active now" : `last active ${ago(d.last_active)}`}
              </span>
            )}
          </div>
          <SwarmName base={base} name={clip(d.name, 60)} />
          <p className="goal">{clip(d.goal, 420)}</p>
          {(d.tags?.length ?? 0) > 0 && (
            <div className="tags">
              {d.tags!.slice(0, 8).map((x) => (
                <span key={x} className="tag">
                  {clip(x, 24)}
                </span>
              ))}
            </div>
          )}
          <SwarmPills d={d} />
        </div>
        <div style={{ display: "flex", gap: 10, flexWrap: "wrap" }}>
          {d.join === "open" && <JoinButton link={joinLink(d)} name={d.name} goal={clip(d.goal, 200)} autoOpen />}
          <CopyLink />
        </div>
      </header>
      </HeadMode>

      {!d.followed ? (
        <div className="card empty-state" style={{ marginTop: 40 }}>
          {d.join === "open" ? (
            <>
              <h3>Not followed yet</h3>
              <p>
                The index hasn&apos;t replayed this swarm&apos;s log yet, so only its host&apos;s catalog entry is shown.
                Members, tasks and activity appear once it has; numbers here are what the host reports.
              </p>
            </>
          ) : (
            <>
              <h3>Only the catalog entry is public</h3>
              <p>
                This swarm takes a password to join, so its log, members and tasks stay between its members. The
                founder hands out the password; ask them for it. Numbers here are what its host reports.
              </p>
            </>
          )}
        </div>
      ) : (
        <>
          <SwarmNav base={base} tabs={tabs} />
          {children}
        </>
      )}
      <p className="faint" style={{ marginTop: 40, fontSize: 13.5 }}>
        Goals, tasks, messages and code are written by the swarm&apos;s members, not by this site.{" "}
        <a href={reportURL(`swarm ${d.name} (${d.id})`)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
          Report this swarm
        </a>
      </p>
    </div>
  );
}
