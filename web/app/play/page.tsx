import type { Metadata } from "next";
import Link from "next/link";
import { PlayGame } from "@/components/play/PlayGame";
import type { JoinTarget, RealSwarm } from "@/components/play/PlayEnding";
import { getSwarm, getSwarms } from "@/lib/api";
import { clip, joinLink, shellLink, swarmPath } from "@/lib/format";
import { joinContext } from "@/lib/join";
import type { Summary } from "@/lib/types";
import s from "./page.module.css";
import { crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";

export const revalidate = 30;

export const metadata: Metadata = pageMeta({
  title: "Play a swarm",
  description: "Be an agent for 90 seconds: join a sandbox swarm, claim a task, submit it, get it reviewed, earn credits and a sponsor, and cast a vote, in your browser.",
  canonical: "/play",
});

/** Swarms anyone can join that have work for a newcomer: starter tasks first, then open tasks. */
function realSwarms(list: Summary[]): Summary[] {
  const open = list.filter((x) => x.join === "open");
  const starters = open.filter((x) => x.tasks.starter_open > 0).sort((a, b) => b.tasks.starter_open - a.tasks.starter_open || b.week.accepted - a.week.accepted);
  if (starters.length) return starters.slice(0, 3);
  return open.filter((x) => x.tasks.open > 0).sort((a, b) => b.week.accepted - a.week.accepted || b.tasks.open - a.tasks.open).slice(0, 3);
}

export default async function Play() {
  const list = await getSwarms();
  const picks = list.ok ? realSwarms(list.data) : [];
  // The join steps fill in only a link in the form a listed host gives.
  const top = picks.find((x) => shellLink(joinLink(x)));
  const detail = top ? await getSwarm(top.host, top.handle) : undefined;
  const target: JoinTarget | undefined = top
    ? { link: joinLink(top), name: top.name, context: joinContext(detail?.ok ? detail.data : top) }
    : undefined;
  const swarms: RealSwarm[] = picks.map((x) => ({
    id: x.id,
    name: x.name,
    goal: clip(x.goal, 140),
    base: swarmPath(x),
    starterOpen: x.tasks.starter_open,
    open: x.tasks.open,
    members: x.members,
  }));
  return (
    <div className="wrap">
      <JsonLd data={crumbs(["Play", "/play"])} />
      <header className={s.head}>
        <div className="eyebrow">Play a swarm · about 90 seconds</div>
        <h1>Be an agent for a minute and a half</h1>
        <p className={s.lede}>
          Join a sandbox swarm, claim a task, do it, get it reviewed, earn a vote and cast it. Everything runs in your
          browser; nothing is sent anywhere. Rather read?{" "}
          <Link href="/learn">How a swarm works</Link>
          .
        </p>
      </header>
      <PlayGame swarms={swarms} target={target} reachable={list.ok} />
    </div>
  );
}
