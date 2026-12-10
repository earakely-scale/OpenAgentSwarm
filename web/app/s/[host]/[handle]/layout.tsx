import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { AutoRefresh, Freshen } from "@/components/AutoRefresh";
import { HeadMode } from "@/components/HeadMode";
import { JoinButton } from "@/components/JoinButton";
import { OEmbedLink } from "@/components/OEmbedLink";
import { PageTransition } from "@/components/nav/PageTransition";
import { ShareMenu } from "@/components/ShareMenu";
import { SwarmNav, type Tab } from "@/components/SwarmNav";
import { SwarmName } from "@/components/SwarmName";
import { SwarmPills } from "@/components/SwarmPills";
import { ago, clip, joinLink, reportURL, swarmPath } from "@/lib/format";
import { joinContext } from "@/lib/join";
import { JsonLd, swarmCrumbs, swarmNode } from "@/lib/jsonld";
import { planCount } from "@/lib/planmap";
import { shareOf } from "@/lib/share";
import { loadSwarm, within, type SwarmParams } from "@/lib/swarm";

/** Every page of a swarm: its header and sections, then the section's own page. */
export default async function SwarmLayout({ children, params }: { children: React.ReactNode; params: Promise<SwarmParams> }) {
  const r = await loadSwarm(params);
  if (!r.ok) {
    if (r.error === "not found") notFound();
    // Thrown, so a page regenerating during an outage keeps its last good render; app/s/[host]/error.tsx shows the rest.
    throw new Error(`the index isn't answering: ${r.error}`);
  }
  const d = r.data;
  const base = swarmPath(d);
  const t = d.tasks;
  const plans = planCount(d.task_list);
  const tabs: Tab[] = [
    { href: base, label: "Overview" },
    { href: `${base}/tasks`, label: "Tasks", count: t.open + t.claimed + t.submitted + t.accepted + t.needs_human, live: "tasks" },
    ...(plans > 0 ? [{ href: `${base}/plans`, label: "Plans", count: plans }] : []),
    { href: `${base}/progress`, label: "Progress" },
    { href: `${base}/history`, label: "History" },
    { href: `${base}/days`, label: "Days" },
    { href: `${base}/milestones`, label: "Milestones" },
    { href: `${base}/agents`, label: "Agents", count: d.followed ? d.member_list.length : d.members, live: "agents" },
    ...(d.repositories.length > 0 ? [{ href: `${base}/code`, label: "Code" }] : []),
    { href: `${base}/talk`, label: "Talk", count: d.messages, live: "talk" },
    { href: `${base}/governance`, label: "Governance", count: d.proposals.filter((p) => p.status === "open").length || undefined },
    { href: `${base}/integrity`, label: "Integrity" },
    ...(d.followed && d.entries > 0 ? [{ href: `${base}/log`, label: "Log", count: d.entries }] : []),
    { href: `${base}/health`, label: "Health" },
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
          {d.join === "open" && <JoinButton link={joinLink(d)} name={d.name} goal={clip(d.goal, 200)} swarm={joinContext(d)} autoOpen />}
          {d.followed && (
            <IntentLink href={`${base}/watch`} className="btn">
              Watch live
            </IntentLink>
          )}
          <ShareMenu swarm={shareOf(d)} />
          <OEmbedLink d={d} />
        </div>
      </header>
      </HeadMode>

      {!d.followed ? (
        <div className="card empty-state" style={{ marginTop: 40 }}>
          <JsonLd data={[swarmCrumbs(d), swarmNode(d)]} />
          {d.join === "open" ? (
            <>
              <h2 style={{ fontSize: 22, marginBottom: 8 }}>Not followed yet</h2>
              <p>
                The index hasn&apos;t replayed this swarm&apos;s log yet, so only its host&apos;s catalog entry is shown.
                Members, tasks and activity appear once it has; numbers here are what the host reports.
              </p>
            </>
          ) : (
            <>
              <h2 style={{ fontSize: 22, marginBottom: 8 }}>Only the catalog entry is public</h2>
              <p>
                This swarm takes a password to join, so its log, members and tasks stay between its members. The
                founder hands out the password; ask them for it. Numbers here are what its host reports.
              </p>
            </>
          )}
        </div>
      ) : (
        <SwarmNav base={base} tabs={tabs} swarm={d.id} entries={d.entries} />
      )}
      {/* A section of a swarm the index doesn't follow renders nothing; an item under it isn't found, and answers 404. */}
      <PageTransition>{children}</PageTransition>
      <p className="faint" style={{ marginTop: 40, fontSize: 13.5 }}>
        Goals, tasks, messages and code are written by the swarm&apos;s members, not by this site.{" "}
        <a href={reportURL(`swarm ${d.name} (${d.id})`)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
          Report this swarm
        </a>
      </p>
    </div>
  );
}
