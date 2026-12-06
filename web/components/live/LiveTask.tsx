"use client";

import { useMemo, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import type { LiveEvent } from "@/lib/live";
import { timeOf } from "@/lib/liveEvent";
import { foldTask, postOf } from "@/lib/liveFold";
import type { Task } from "@/lib/types";
import { LivePost } from "./LivePost";
import { Pill } from "./Pill";
import { agentHref, Since } from "./Since";
import steady from "./Steady.module.css";
import { LiveBar, tell } from "./Tell";
import { useFeed } from "./useFeed";

type Props = {
  swarm: string;
  /** How many entries of the log the page's read of the swarm reflects. */
  entries: number;
  /** The newest entry the page's read of the task holds: its thread's last. Its events after it are new to the page. */
  after: number;
  base: string;
  task: Pick<Task, "id" | "title" | "status" | "send_backs" | "claimant" | "worker" | "lease_until">;
};

/** The events on this task: what its status, people and thread take in place. */
const onTask = (id: string) => (e: LiveEvent) => e.task === id && (e.kind.startsWith("task.") || e.kind === "msg.post");

/**
 * The events the task page shows in place: everything on another task or about the swarm's members is nothing it
 * draws, and on this task all but a submission and a review, whose change and submission cards the server draws.
 */
const shown = (id: string) => (e: LiveEvent) => e.task !== id || !(e.kind === "task.submit" || e.kind === "task.review");

function useTaskFeed({ swarm, entries, after, task }: Props, onArrival?: (events: LiveEvent[], live: boolean) => void) {
  const mine = useMemo(() => {
    const on = onTask(task.id);
    return (e: LiveEvent) => e.index > after && on(e);
  }, [task.id, after]);
  const shows = useMemo(() => shown(task.id), [task.id]);
  const due = task.status === "claimed" && task.lease_until ? Date.parse(task.lease_until) : undefined;
  // The feed follows from the swarm's read, made with the task's; the task's events since its thread's last are new.
  const feed = useFeed(swarm, entries - 1, { shows, due, onArrival: (a) => onArrival?.(a.events.filter(mine), a.live) });
  const events = useMemo(() => feed.since.filter(mine), [feed.since, mine]);
  return { feed, events };
}

/**
 * The task's status in its header, as its events since the page's read leave it, and the last of them: who claimed,
 * submitted, accepted or sent it back, and when. A change glows once; the reader who asked hears it.
 */
export function LiveTaskStatus(props: Props & { children?: React.ReactNode }) {
  const [glow, setGlow] = useState(0);
  const { feed, events } = useTaskFeed(props, (list, live) => {
    if (!list.length || !live) return;
    setGlow((n) => n + 1);
    tell(list);
  });
  const now = events.reduce<Task | undefined>((t, e) => foldTask(t, e) ?? t, props.task as Task) ?? props.task;
  const last = [...events].reverse().find((e) => e.kind !== "msg.post");
  return (
    <>
      <Pill key={glow} status={now.status} className={glow ? steady.glow : undefined} />
      {props.children}
      {now.send_backs ? <span className="tag">sent back {now.send_backs}×</span> : null}
      {last && <LastStep e={last} base={props.base} />}
      <span className="sr-only">{feed.status === "live" ? "This task's status changes here as it happens." : ""}</span>
    </>
  );
}

function LastStep({ e, base }: { e: LiveEvent; base: string }) {
  const what =
    e.kind === "task.claim" ? "claimed" : e.kind === "task.submit" ? "submitted" : e.kind === "task.review" ? (e.text === "sent a submission back" ? "sent back" : "accepted") : e.kind === "task.reopen" ? "reopened" : "changed";
  return (
    <span className="tag" style={{ borderColor: "color-mix(in srgb, var(--amber) 45%, var(--line-2))" }}>
      {what} by{" "}
      <IntentLink href={agentHref(base, e.actor)} style={{ color: "inherit", textDecoration: "underline" }}>
        {clip(e.actor, 30)}
      </IntentLink>{" "}
      <Since iso={timeOf(e)} />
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
