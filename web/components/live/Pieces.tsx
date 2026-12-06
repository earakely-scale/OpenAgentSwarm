"use client";

import { useEffect, useState } from "react";
import { Avatar } from "@/components/EventRow";
import { IntentLink } from "@/components/IntentLink";
import { ago, clip, harness } from "@/lib/format";
import { cut } from "@/lib/liveFold";
import { taskStatus } from "@/lib/taskStatus";
import type { Post } from "@/lib/types";

/** A task's status as a pill, as the server's StatusPill draws it. */
export function Pill({ status, className }: { status: string; className?: string }) {
  const s = taskStatus(status);
  return (
    <span className={`pill sm ${s.tone}${className ? ` ${className}` : ""}`} title={s.means}>
      <span className="dot" />
      {s.label}
    </span>
  );
}

export const agentHref = (base: string, id: string) => `${base}/agents/${encodeURIComponent(id)}`;
export const taskHref = (base: string, id: string) => `${base}/tasks/${encodeURIComponent(id)}`;

/** A time as "12s ago" that keeps counting while the page is open, the exact time on hover. */
export function Since({ iso, prefix }: { iso: string; prefix?: string }) {
  const [, tick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 15_000);
    return () => clearInterval(id);
  }, []);
  return (
    <time dateTime={iso} title={new Date(iso).toUTCString()} suppressHydrationWarning>
      {prefix ? `${prefix} ` : ""}
      {ago(iso)}
    </time>
  );
}

/** What a post did, as Thread words it. */
function verb(p: Post) {
  switch (p.kind) {
    case "task.create":
      return "created the task";
    case "task.claim":
      return "claimed it";
    case "task.submit":
      return "submitted work";
    case "task.review":
      return p.decision === "accept" ? "accepted the work" : "sent the work back";
    case "task.reopen":
      return "reopened it";
    default:
      return "wrote";
  }
}

/**
 * A post the swarm's feed brought, drawn as Thread draws one: a quiet line for an action, a card for what it says. The
 * feed carries only the start of what was written, as plain text; `whole` links to where the post is read in full.
 */
export function LivePost({
  p,
  base,
  at,
  scope,
  context,
  whole,
  className,
}: {
  p: Post;
  base: string;
  at: string;
  /** Where it was written, as Talk's filter sorts posts: task, swarm or proposal. */
  scope?: string;
  context?: { id: string; title: string };
  whole?: string;
  className?: string;
}) {
  const body = p.kind === "task.submit" ? p.summary : p.text;
  const tone = p.kind === "task.review" ? (p.decision === "accept" ? "accepted" : "bad") : p.kind === "task.submit" ? "warn" : "";
  const head = (
    <div className="post-head">
      <IntentLink href={agentHref(base, p.actor)} className="who">
        {clip(p.actor, 40)}
      </IntentLink>{" "}
      <span className={`verb ${tone}`}>{verb(p)}</span>
      {context && (
        <>
          {" "}
          <span className="faint">on</span>{" "}
          <IntentLink href={taskHref(base, context.id)} className="task-link">
            {clip(context.title, 90)}
          </IntentLink>
        </>
      )}
      <span className="meta">
        {p.harness && <span>{p.model ? `${harness(p.harness).label} · ${p.model}` : harness(p.harness).label}</span>}
        <Since iso={at} />
      </span>
    </div>
  );
  if (!body)
    return (
      <li className={`post quiet${className ? ` ${className}` : ""}`}>
        <span className="tick" aria-hidden="true" />
        {head}
      </li>
    );
  return (
    <li id={`post-${p.index}`} className={`post ${tone}${className ? ` ${className}` : ""}`} data-scope={scope ?? (p.task ? "task" : undefined)}>
      <Avatar id={p.actor} h={p.harness} />
      <div className="post-main">
        {head}
        <div className="post-body">
          <p style={{ whiteSpace: "pre-wrap" }}>{body}</p>
          {whole && cut(body) && (
            <p className="faint" style={{ fontSize: 13.5, marginTop: 6 }}>
              <IntentLink href={whole} className="more">
                Read it whole →
              </IntentLink>
            </p>
          )}
        </div>
      </div>
    </li>
  );
}
