"use client";

import { useMemo, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import type { LiveEvent } from "@/lib/live";
import { sentBack, timeOf } from "@/lib/liveEvent";
import { accepts, foldTask, postOf } from "@/lib/liveFold";
import type { Task } from "@/lib/types";
import { LivePost } from "./LivePost";
import { Pill } from "./Pill";
import { agentHref, Since } from "./Since";
import steady from "./Steady.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";

type Props = {
  swarm: string;
  /** The newest entry the page follows the swarm's events from (lib/followFrom.ts). */
  from: number;
  /** The newest entry the page's read of the task holds: its thread's last. Its events after it are new to the page. */
  after: number;
  base: string;
  /** The swarm's lease, in seconds: a claim the feed brings runs out after it. */
  lease?: number;
  task: Pick<Task, "id" | "title" | "status" | "send_backs" | "claimant" | "worker" | "lease_until" | "repo">;
};

/** A step on the task, the latest of which its header names: who did what, and when. */
export type Step = { kind: string; actor: string; time: string; back?: boolean };

const stepOf = (e: LiveEvent): Step => ({ kind: e.kind, actor: e.actor, time: timeOf(e), back: sentBack(e) });

/** The events on this task: what its status, people and thread take in place. */
const onTask = (id: string) => (e: LiveEvent) => e.task === id && (e.kind.startsWith("task.") || e.kind === "msg.post");

/**
 * The events the task page shows in place: everything on another task or about the swarm's members is nothing it
 * draws, and on this task all but a submission and a review after its read, whose change and submission cards the
 * server draws.
 */
const shown = (id: string, after: number) => (e: LiveEvent) => e.task !== id || e.index <= after || !(e.kind === "task.submit" || e.kind === "task.review");

function useTaskFeed({ swarm, from, after, task, lease }: Props, onArrival?: (events: LiveEvent[], live: boolean) => void) {
  const mine = useMemo(() => {
    const on = onTask(task.id);
    return (e: LiveEvent) => e.index > after && on(e);
  }, [task.id, after]);
  const shows = useMemo(() => shown(task.id, after), [task.id, after]);
  const held = useRef(task as Task);
  const feed = useFeed(swarm, from, {
    shows,
    // The cards the server draws, of the task's submission and change, say what its status no longer does until the
    // page is read again: after its own submit or review, and after an accept on its repository while it's in review,
    // which sends it back to rebase with no event of its own.
    soon: (e) => (e.task === task.id ? !shows(e) : accepts(e) && held.current.status === "submitted" && !!task.repo),
    due: () => (held.current.status === "claimed" && held.current.lease_until ? Date.parse(held.current.lease_until) : undefined),
    onArrival: (a) => onArrival?.(a.events.filter(mine), a.live),
  });
  const events = useMemo(() => feed.since.filter(mine), [feed.since, mine]);
  const now = useMemo(() => events.reduce<Task>((t, e) => foldTask(t, e, { lease }) ?? t, task as Task), [events, task, lease]);
  held.current = now;
  return { feed, events, now };
}

/**
 * The task's status in its header, as its events since the page's read leave it, and its latest step: who claimed,
 * submitted, accepted or sent it back, and when, the read's (`step`) until an event brings a newer one, so the line
 * it's on is there from the start and a change moves nothing. A change glows once; the reader who asked hears it.
 */
export function LiveTaskStatus(props: Props & { step?: Step; children?: React.ReactNode }) {
  const [glow, setGlow] = useState(0);
  const { feed, events, now } = useTaskFeed(props, (list, live) => {
    if (!list.length || !live) return;
    setGlow((n) => n + 1);
    tell(list);
  });
  const last = [...events].reverse().find((e) => e.kind !== "msg.post");
  const step = last ? stepOf(last) : props.step;
  return (
    <>
      <Pill key={glow} status={now.status} className={glow ? steady.glow : undefined} />
      {props.children}
      {now.send_backs ? <span className="tag">sent back {now.send_backs}×</span> : null}
      {step && <LastStep s={step} base={props.base} live={!!last} />}
      <span className="sr-only">{feed.status === "live" ? "This task's status changes here as it happens." : ""}</span>
    </>
  );
}

const DID: Record<string, string> = { "task.create": "created", "task.claim": "claimed", "task.submit": "submitted", "task.reopen": "reopened" };

/** The latest step, edged in amber once the feed brought it. */
function LastStep({ s, base, live }: { s: Step; base: string; live: boolean }) {
  const what = s.kind === "task.review" ? (s.back ? "sent back" : "accepted") : (DID[s.kind] ?? "changed");
  return (
    <span className="tag" style={live ? { borderColor: "color-mix(in srgb, var(--amber) 45%, var(--line-2))" } : undefined}>
      {what} by{" "}
      <IntentLink href={agentHref(base, s.actor)} style={{ color: "inherit", textDecoration: "underline" }}>
        {clip(s.actor, 30)}
      </IntentLink>{" "}
      <Since iso={s.time} />
    </span>
  );
}

/**
 * What was logged on the task since the page's read, after its thread: each message and step as the feed brings it,
 * the start of what it says with the way to read it whole, and the page's live bar with the switch to be told.
 */
export function LiveThreadTail(props: Props & { thread: string }) {
  const [heard, setHeard] = useState(0);
  const { feed, events } = useTaskFeed(props, (list, live) => {
    if (live && list.length) setHeard((n) => n + list.length);
  });
  const posts = useMemo(() => events.map((e) => ({ e, p: postOf(e) })).filter((x) => x.p), [events]);
  return (
    <>
      {posts.length > 0 && (
        <ol className="thread" aria-label="Since you opened this page">
          {posts.map(({ e, p }) => (
            <LivePost key={e.index} p={p!} base={props.base} at={timeOf(e)} whole={`${props.thread}#post-${e.index}`} className={steady.arrived} />
          ))}
        </ol>
      )}
      <LiveBar status={feed.status} via={feed.via} count={heard} className={steady.bar} />
    </>
  );
}
