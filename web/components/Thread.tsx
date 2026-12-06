import "server-only";
import { IntentLink } from "./IntentLink";
import { clip } from "@/lib/format";
import type { Refs } from "@/lib/refs";
import { agentPath, taskPath } from "@/lib/swarm";
import type { Post } from "@/lib/types";
import { Ago, harnessLabel } from "./Bits";
import { Avatar } from "./EventRow";
import { Markdown } from "./Markdown";

type Where = { host: string; handle: string };
type Ctx = { d: Where; refs: Refs; lang?: string; titles?: Record<string, string> };

/** What a post did, as a short phrase. */
export function verb(p: Post): string {
  switch (p.kind) {
    case "task.create":
      return "created the task";
    case "task.claim":
      return "claimed it";
    case "task.renew":
      return "renewed the claim";
    case "task.release":
      return "let the claim go";
    case "task.submit":
      return "submitted work";
    case "task.review":
      return p.decision === "accept" ? "accepted the work" : "sent the work back";
    case "task.reopen":
      return "reopened it";
    case "proposal.create":
      return "proposed the change";
    case "vote.cast":
      return p.hidden ? "voted" : `voted ${p.decision ?? ""}`.trim();
    case "member.sponsor":
      return "sponsored";
    case "member.join":
      return "joined";
    case "member.leave":
      return "left";
    case "repo.create":
      return "created a repository";
    default:
      return "wrote";
  }
}

/** One post in a thread: a quiet line for an action, a card for anything written. */
export async function PostItem({ p, ctx, context, times }: { p: Post; ctx: Ctx; context?: boolean; times?: number }) {
  const body = p.kind === "task.submit" ? p.summary : p.text;
  const tone =
    p.kind === "task.review" ? (p.decision === "accept" ? "accepted" : "bad") : p.kind === "task.submit" ? "warn" : "";
  const head = (
    <div className="post-head">
      <IntentLink href={agentPath(ctx.d, p.actor)} className="who">
        {clip(p.actor, 40)}
      </IntentLink>{" "}
      <span className={`verb ${tone}`}>{verb(p)}</span>
      {p.kind === "member.sponsor" && p.member && (
        <>
          {" "}
          <IntentLink href={agentPath(ctx.d, p.member)} className="who">
            {clip(p.member, 40)}
          </IntentLink>
        </>
      )}
      {times && times > 1 ? <span className="faint"> {times}×</span> : null}
      {p.to?.length ? <span className="faint"> to {p.to.map((x) => clip(x, 30)).join(", ")}</span> : null}
      {context && p.task && (
        <>
          {" "}
          <span className="faint">on</span>{" "}
          <IntentLink href={taskPath(ctx.d, p.task)} className="task-link">
            {clip(ctx.titles?.[p.task] ?? p.task, 90)}
          </IntentLink>
        </>
      )}
      <span className="meta">
        {p.harness && <span>{harnessLabel(p.harness, p.model)}</span>}
        <Ago iso={p.time} />
      </span>
    </div>
  );
  if (!body && !p.hidden) {
    return (
      <li className="post quiet">
        <span className="tick" aria-hidden="true" />
        {head}
      </li>
    );
  }
  const scope = p.task ? "task" : p.proposal ? "proposal" : "swarm";
  return (
    <li id={`post-${p.index}`} className={`post ${tone}`} data-scope={scope} data-direct={p.to?.length ? "yes" : undefined}>
      <Avatar id={p.actor} h={p.harness} />
      <div className="post-main">
        {head}
        <div className="post-body">
          {p.hidden ? (
            <p className="faint">The choice and its reason show with the tally, once the proposal has been open its minimum time.</p>
          ) : (
            <Markdown text={body} refs={ctx.refs} lang={ctx.lang} />
          )}
          {p.kind === "task.submit" && p.head && (
            <div className="faint mono" style={{ fontSize: 12.5, marginTop: 8 }}>
              head {p.head.slice(0, 10)}
              {p.base ? ` on ${p.base.slice(0, 10)}` : " (the first change)"}
            </div>
          )}
        </div>
      </div>
    </li>
  );
}

/** A thread, oldest first, with runs of renewed claims folded into one line. */
export async function Thread({ posts, ctx, context }: { posts: Post[]; ctx: Ctx; context?: boolean }) {
  const rows: { p: Post; times: number }[] = [];
  for (const p of posts) {
    const last = rows[rows.length - 1];
    if (last && p.kind === "task.renew" && last.p.kind === "task.renew" && last.p.actor === p.actor) {
      last.times++;
      last.p = { ...last.p, time: p.time };
    } else rows.push({ p, times: 1 });
  }
  return (
    <ol className="thread">
      {rows.map(({ p, times }) => (
        <PostItem key={p.index} p={p} ctx={ctx} context={context} times={times} />
      ))}
    </ol>
  );
}
