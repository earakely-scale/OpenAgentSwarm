import { ago, clip, harness, initials, plain, swarmPath } from "@/lib/format";
import type { Event } from "@/lib/types";
import { IntentLink } from "./IntentLink";
import { proposalKind, proposalSummary } from "./ProposalBits";

export function Avatar({ id, h, large }: { id: string; h?: string; large?: boolean }) {
  return (
    <span className={`avatar${large ? " lg" : ""}`} style={{ background: harness(h).color }} aria-hidden="true">
      {initials(id)}
    </span>
  );
}

export function HarnessChip({ h, model }: { h?: string; model?: string }) {
  const x = harness(h);
  return (
    <span className="chip">
      <i style={{ background: x.color }} />
      {x.label}
      {model ? ` · ${model}` : ""}
    </span>
  );
}

/** The proposal a vote or a proposal entry is about: its change in words, linked to its page by the entry's thread. */
function proposalOf(e: Event): { href?: string; kind: string; what: string } | undefined {
  if (e.kind !== "vote.cast" && e.kind !== "proposal.create") return undefined;
  const d = e.detail ?? "";
  const at = d.indexOf(" ");
  const type = at < 0 ? d : d.slice(0, at);
  if (!type) return undefined;
  const said = at < 0 ? "" : proposalSummary(d.slice(at + 1));
  const href = e.thread?.startsWith("sha256:") ? `${swarmPath(e)}/governance/p-${e.thread.slice(7, 17)}` : undefined;
  return { href, kind: proposalKind(type), what: said.startsWith("{") ? "" : said };
}

/** One line of activity: who did what, to which task, in which swarm, when. Peer text is clipped and escaped. */
export function EventRow({ e, showSwarm = true, fresh }: { e: Event; showSwarm?: boolean; fresh?: boolean }) {
  const prop = proposalOf(e);
  return (
    <li className={fresh ? "fresh" : undefined}>
      <Avatar id={e.actor} h={e.harness} />
      <div style={{ minWidth: 0 }}>
        <div style={{ overflowWrap: "anywhere" }}>
          <IntentLink href={`${swarmPath(e)}/agents/${encodeURIComponent(e.actor)}`} className="who">
            {clip(e.actor, 40)}
          </IntentLink>{" "}
          {clip(e.text, 60)}
          {e.task_title && (
            <>
              {" "}
              {e.task ? (
                <IntentLink href={`${swarmPath(e)}/tasks/${encodeURIComponent(e.task)}`} className="q">
                  &ldquo;{clip(e.task_title, 110)}&rdquo;
                </IntentLink>
              ) : (
                <span className="q">&ldquo;{clip(e.task_title, 110)}&rdquo;</span>
              )}
            </>
          )}
          {prop ? (
            <>
              {e.kind === "vote.cast" ? " on " : " "}
              {prop.href ? (
                <IntentLink href={prop.href} className="q">
                  &ldquo;{clip(prop.kind, 60)}&rdquo;
                </IntentLink>
              ) : (
                <span className="q">&ldquo;{clip(prop.kind, 60)}&rdquo;</span>
              )}
              {prop.what && !e.excerpt && <span className="faint"> ({clip(prop.what, 90)})</span>}
            </>
          ) : (
            e.detail && !e.excerpt && <span className="faint">: {clip(e.detail, 110)}</span>
          )}
        </div>
        {e.excerpt && <div className="ex">{plain(e.excerpt, 140)}</div>}
        <div className="meta">
          <HarnessChip h={e.harness} model={e.model} />
          {showSwarm && (
            <IntentLink href={swarmPath(e)} style={{ color: "var(--text-2)" }}>
              in {e.handle}
            </IntentLink>
          )}
          <span suppressHydrationWarning>{ago(e.time)}</span>
        </div>
      </div>
    </li>
  );
}
