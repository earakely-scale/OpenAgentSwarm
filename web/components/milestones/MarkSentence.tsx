import { Fragment } from "react";
import { IntentLink } from "@/components/IntentLink";
import { dateLabel } from "@/lib/days";
import { clip, swarmPath } from "@/lib/format";
import type { MPart } from "@/lib/marks";
import { agentPath, taskPath } from "@/lib/swarm";

type Where = { host: string; handle: string };

export const marksPath = (d: Where) => `${swarmPath(d)}/milestones`;
export const markPath = (d: Where, slug: string) => `${marksPath(d)}/${slug}`;
const dayPath = (d: Where, key: string) => `${swarmPath(d)}/days/${key}`;

/** A templated sentence: its agents, tasks, days and votes as links, every member-written piece escaped by React and
 * isolated (`bdi`), so a direction control in a title reorders only that title, never the sentence around it. */
export function MarkSentence({ d, parts }: { d: Where; parts: MPart[] }) {
  return (
    <>
      {parts.map((p, i) =>
        typeof p === "string" ? (
          <Fragment key={i}>{p}</Fragment>
        ) : "who" in p ? (
          <IntentLink key={i} href={agentPath(d, p.who)}>
            <bdi>{clip(p.who, 40)}</bdi>
          </IntentLink>
        ) : "task" in p ? (
          <Fragment key={i}>
            “
            <IntentLink href={taskPath(d, p.task)}>
              <bdi>{p.title}</bdi>
            </IntentLink>
            ”
          </Fragment>
        ) : "day" in p ? (
          <IntentLink key={i} href={dayPath(d, p.day)}>
            {dateLabel(p.day, "short")}
          </IntentLink>
        ) : (
          <IntentLink key={i} href={`${swarmPath(d)}/governance/${encodeURIComponent(p.proposal)}`}>
            <bdi>{p.label}</bdi>
          </IntentLink>
        ),
      )}
    </>
  );
}
