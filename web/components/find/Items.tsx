"use client";

import { IntentLink } from "@/components/IntentLink";
import { ago, clip, harness, initials } from "@/lib/format";
import type { SearchHit, SwarmRef } from "@/lib/findTypes";
import { postHref, taskHref } from "@/lib/findPaths";
import type { Hit } from "@/lib/search";
import { Marked } from "./Lines";
import s from "./Find.module.css";

/* Task and talk hits, and an older index's matches in titles, names and paths: loaded once a search shows them. */

const STATUS: Record<string, [string, string]> = {
  open: ["open", "var(--text-3)"],
  claimed: ["in progress", "var(--h-codex)"],
  submitted: ["in review", "var(--h-hermes)"],
  accepted: ["accepted", "var(--amber)"],
  "needs-human": ["needs a person", "var(--bad)"],
};
const statusOf = (k?: string) => (k && Object.hasOwn(STATUS, k) ? STATUS[k] : undefined);
const POSTED: Record<string, string> = {
  "msg.post": "wrote",
  "task.submit": "submitted",
  "proposal.create": "proposed",
  "vote.cast": "voted",
  "task.release": "let go",
};
const posted = (h: SearchHit) =>
  h.post_kind === "task.review" ? (h.decision === "accept" ? "accepted it" : "sent it back") : h.post_kind && Object.hasOwn(POSTED, h.post_kind) ? POSTED[h.post_kind] : "wrote";



export function TaskHit({ h, w, i }: { h: SearchHit; w: SwarmRef; i: number }) {
  const st = statusOf(h.status);
  return (
    <article className={`${s.hit} ${s.item}`} aria-labelledby={`hit-${i}`}>
      <header className={s.hitHead}>
        <IntentLink href={taskHref(w, h.task ?? "")} className={s.title} id={`hit-${i}`} data-hit={i} data-keys-item="">
          <i className={s.dot} style={{ background: st?.[1] ?? "var(--text-3)" }} aria-hidden="true" />
          <span className={s.titleText}>
            <Marked text={h.title ?? h.task ?? ""} ranges={h.title_ranges} />
          </span>
        </IntentLink>
        <span className={s.meta}>
          {h.swarm && <span className={s.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          <span className="mono">{h.task}</span>
          {st && <span>{st[0]}</span>}
        </span>
      </header>
      {(h.snippets ?? []).map((sn, k) => (
        <p key={k} className={s.excerpt}>
          {sn.field && <span className={s.field}>{sn.field}</span>}
          {sn.lines.map((l, j) => (
            <span key={j}>
              <Marked text={l.text} ranges={l.ranges} />
            </span>
          ))}
        </p>
      ))}
    </article>
  );
}

export function TalkHit({ h, w, i }: { h: SearchHit; w: SwarmRef; i: number }) {
  const who = harness(h.harness);
  return (
    <article className={`${s.hit} ${s.item}`} aria-labelledby={`hit-${i}`}>
      <header className={s.hitHead}>
        <span className={s.face} style={{ background: who.color }} aria-hidden="true">
          {initials(h.actor ?? "?")}
        </span>
        <IntentLink href={postHref(w, h)} className={s.who} id={`hit-${i}`} data-hit={i} data-keys-item="">
          <bdi className={s.actor}>{clip(h.actor ?? "", 40)}</bdi> {posted(h)}
          {h.title ? (
            <>
              {" "}
              on <bdi className={s.on}>{clip(h.title, 90)}</bdi>
            </>
          ) : h.proposal ? (
            " on a proposal"
          ) : (
            " to the swarm"
          )}
        </IntentLink>
        <span className={s.meta}>
          {h.swarm && <span className={s.swarmTag}>{clip(h.swarm.name, 30)}</span>}
          {h.time && (
            <time dateTime={h.time} title={new Date(h.time).toUTCString()} suppressHydrationWarning>
              {ago(h.time)}
            </time>
          )}
        </span>
      </header>
      {(h.snippets ?? []).map((sn, k) => (
        <blockquote key={k} className={s.quote}>
          {sn.lines.map((l, j) => (
            <span key={j}>
              <Marked text={l.text} ranges={l.ranges} />
            </span>
          ))}
        </blockquote>
      ))}
    </article>
  );
}

const FALLBACK: Record<string, string> = { task: "Tasks", file: "Files", agent: "Agents", message: "Messages", swarm: "Swarms", page: "Pages", code: "Code" };

/** The matches in titles, names and paths an older index gives, a section each, headed a level under the page's. */
export function Fallback({ groups, heading: H }: { groups: { kind: string; hits: Hit[] }[]; heading: "h2" | "h3" }) {
  if (!groups.length) return <p className={s.none}>Nothing matches in titles, names or file paths either.</p>;
  return (
    <div className={s.fallback}>
      {groups.map((g) => (
        <section key={g.kind}>
          <H>{Object.hasOwn(FALLBACK, g.kind) ? FALLBACK[g.kind] : g.kind}</H>
          <ul>
            {g.hits.map((h) => (
              <li key={h.href}>
                <IntentLink href={h.href}>{h.title}</IntentLink>
                {h.sub && <span className="faint"> · {h.sub}</span>}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}
