import { IntentLink } from "@/components/IntentLink";
import { clip, plural, swarmPath } from "@/lib/format";
import type { Summary, Task } from "@/lib/types";

/** A swarm by name where the directory lists it, else by its id; with `task`, that task's page there. */
function Other({ id, swarms, task }: { id: string; swarms: Summary[]; task?: string }) {
  const s = swarms.find((x) => x.id === id);
  if (!s) return <code style={{ overflowWrap: "anywhere" }}>{clip(task ?? id, 70)}</code>;
  const base = swarmPath(s);
  return task ? (
    <>
      <IntentLink href={base}>{clip(s.name, 48)}</IntentLink>&apos;s task <IntentLink href={`${base}/tasks/${encodeURIComponent(task)}`}>{clip(task, 40)}</IntentLink>
    </>
  ) : (
    <IntentLink href={base}>{clip(s.name, 48)}</IntentLink>
  );
}

/**
 * What federation did to a task (rules 6): handed to a child swarm, accepted on a child's accepted task, a citation taken
 * back, or done in a child for a parent's task. A cited task names no reviewer: none of this swarm's members reviewed it.
 */
export function TaskFed({ t, swarms }: { t: Task; swarms: Summary[] }) {
  const lines = [];
  if (t.status === "delegated" && t.delegated_to)
    lines.push(
      <p key="delegated" className="notice" role="note" data-task-fed="delegated">
        <strong>Delegated to a child swarm,</strong> <Other id={t.delegated_to} swarms={swarms} />. Its members work on it there, and it comes back
        accepted once this swarm cites the child&apos;s accepted task.
      </p>,
    );
  if (t.cited_from)
    lines.push(
      <p key="cited" className="notice" role="note" data-task-fed="cited" style={{ background: "transparent" }}>
        <strong>Accepted on a child swarm&apos;s work:</strong> <Other id={t.cited_from.child} swarms={swarms} task={t.cited_from.task} />. The child
        accepted it, and an anchor of {plural(t.cited_from.size, "entry", "entries")} that settled proved it. No member of this swarm reviewed it, and no
        credit moved.
      </p>,
    );
  if ((t.uncited ?? 0) > 0)
    lines.push(
      <p key="uncited" className="notice" role="note" data-task-fed="uncited">
        <strong>{t.uncited === 1 ? "A citation was taken back:" : `${t.uncited} citations were taken back:`}</strong> a later anchor that settled showed
        the child&apos;s task no longer accepted, so this task was no longer accepted on it.
      </p>,
    );
  if (t.done_for)
    lines.push(
      <p key="done-for" className="faint" data-task-fed="done-for" style={{ marginTop: 10, fontSize: 14.5 }}>
        Done for its parent swarm: <Other id={t.done_for.swarm} swarms={swarms} task={t.done_for.task} />.
      </p>,
    );
  return lines.length ? <>{lines}</> : null;
}
