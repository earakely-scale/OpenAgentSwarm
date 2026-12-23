import { TaskLink } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { clip, plural } from "@/lib/format";
import { proposalHref } from "@/lib/logPaths";
import type { Change, Detail, Repo } from "@/lib/types";
import type { ReactNode } from "react";

/** What rules 7's checker floor holds back, in a sentence. */
export const FLOOR_RULE = "No agent's accept changes it, and a person's only under a checker.permit the people decide for its task.";

/** A proposal by its id, linked when the index lists it. */
function ProposalRef({ d, id }: { d: Detail; id: string }) {
  return d.proposals.some((p) => p.id === id) ? (
    <IntentLink href={proposalHref(d, id)} style={{ whiteSpace: "nowrap" }}>
      {id}
    </IntentLink>
  ) : (
    <span className="mono" style={{ whiteSpace: "nowrap" }}>
      {clip(id, 24)}
    </span>
  );
}

/** The task page's line about a change to its repository's checker floor (rules 7): how many of its files the floor
 * holds, and the checker.permit that let the step change them, or that none did. */
export function FloorNote({ d, ch }: { d: Detail; ch: Change }) {
  const n = ch.floor?.length ?? 0;
  if (!n && !ch.permit) return null;
  const paths = `${plural(n, "path")} of ${ch.repo}'s checker floor`;
  const permit = ch.permit && <ProposalRef d={d} id={ch.permit} />;
  if (ch.accepted && n && !ch.permit)
    return (
      <p className="notice task-floor" role="note" style={{ fontSize: 13.5, marginTop: 10 }}>
        <strong>It changed {paths} with no checker.permit.</strong> {FLOOR_RULE} Members&apos; bridges raise CHECKER on this
        step, and a member may challenge it; voters may also drop it with a repo.reset.
      </p>
    );
  return (
    <p className="faint task-floor" style={{ fontSize: 13.5, marginTop: 8 }}>
      {ch.accepted || ch.dropped ? (
        n ? (
          <>
            It changed {paths}, which the people keep{permit ? <>: their checker.permit {permit} let this task&apos;s accept do so, sent by a person.</> : " with no checker.permit."}
          </>
        ) : (
          <>Its accept used the people&apos;s checker.permit {permit}.</>
        )
      ) : n ? (
        permit ? (
          <>
            It changes {paths}, which the people keep. Their checker.permit {permit} lets this task&apos;s next accept do so, sent by a person from a terminal: reviewers&apos; bridges send no agent&apos;s accept of it.
          </>
        ) : (
          <>It changes {paths}, which the people keep: reviewers&apos; bridges refuse every accept of it until a checker.permit for this task, which the people decide, applies.</>
        )
      ) : (
        <>The people&apos;s checker.permit {permit} lets this task&apos;s next accept change {ch.repo}&apos;s checker floor, sent by a person from a terminal.</>
      )}
    </p>
  );
}

/** A changed file's path, tagged when the checker floor holds it. */
export function FloorPath({ on, children }: { on: boolean; children: ReactNode }) {
  if (!on) return <>{children}</>;
  return (
    <span className="file-path" style={{ display: "flex", flexWrap: "wrap", alignItems: "baseline", gap: "4px 8px", minWidth: 0 }}>
      {children}
      <span className="tag warn" title="A path of the checker floor, which the people keep">
        checker floor
      </span>
    </span>
  );
}

/** A repository's checker floor (rules 7), for its history: the paths the people keep, and the permits waiting. */
export function RepoFloor({ d, repo }: { d: Detail; repo: Repo }) {
  const floor = repo.floor ?? [];
  const permits = repo.permits ?? [];
  if (!floor.length && !permits.length) return null;
  return (
    <p className="faint" data-floor style={{ fontSize: 13, marginBottom: 10 }}>
      {floor.length > 0 && (
        <>
          Its checker floor, which the people keep:{" "}
          {floor.map((p, i) => (
            <span key={p}>
              {i > 0 && ", "}
              <span className="mono">{clip(p, 80)}</span>
            </span>
          ))}
          . {FLOOR_RULE}
        </>
      )}
      {permits.length > 0 && (
        <>
          {floor.length > 0 && " "}
          {permits.length === 1 ? "A permit waits for its task's next accept" : `${permits.length} permits wait for their task's next accept`}:{" "}
          {permits.map((p, i) => (
            <span key={p.task}>
              {i > 0 && ", "}
              <TaskLink d={d} id={p.task} title={d.task_list.find((t) => t.id === p.task)?.title} /> (<ProposalRef d={d} id={p.proposal} />)
            </span>
          ))}
          .
        </>
      )}
    </p>
  );
}
