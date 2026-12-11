import { plural, swarmPath } from "@/lib/format";
import type { Detail } from "@/lib/types";
import { IntentLink } from "./IntentLink";
import s from "./WorkPointer.module.css";

/**
 * On a page about how a swarm's work went, where its results are: a reader who came for what it achieved is sent to its
 * accepted tasks, each with what its reviewer checked.
 */
export function WorkPointer({ d, about }: { d: Detail; about: string }) {
  if (!d.tasks.accepted) return null;
  return (
    <p className={s.pointer}>
      {about} For the work itself, read its{" "}
      <IntentLink href={`${swarmPath(d)}/tasks?status=accepted`}>{plural(d.tasks.accepted, "accepted task")}</IntentLink>: each says
      what was done and what its reviewer checked.
    </p>
  );
}
