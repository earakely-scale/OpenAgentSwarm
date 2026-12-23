import { AgentLink, Ago, TaskLink, Until } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { clip, duration, plural } from "@/lib/format";
import { entryPath, proposalHref } from "@/lib/logPaths";
import type { Case, Challenge, Detail, TaskDetail } from "@/lib/types";

type Where = Pick<Detail, "host" | "handle">;

const STATUS: Record<string, { tone: string; label: string }> = {
  open: { tone: "warn", label: "taking confirmations" },
  heard: { tone: "", label: "became a case" },
  lapsed: { tone: "", label: "lapsed" },
};

/** Log entries by index, each linked: what a challenge, a confirmation or a case cites. */
export function Entries({ d, ids }: { d: Where; ids?: number[] }) {
  return (
    <>
      {(ids ?? []).map((n, i) => (
        <span key={n}>
          {i > 0 && ", "}
          <IntentLink href={entryPath(d, n)} className="mono">
            #{n}
          </IntentLink>
        </span>
      ))}
    </>
  );
}

/** Members as "a, b and c", linked. */
function Members({ d, ids }: { d: Where; ids: string[] }) {
  return (
    <>
      {ids.map((id, i) => (
        <span key={`${id}-${i}`}>
          {i > 0 && (i === ids.length - 1 ? " and " : ", ")}
          <AgentLink d={d} id={id} />
        </span>
      ))}
    </>
  );
}

function behindLine(c: Challenge, k?: number): string {
  if (c.status === "open" && k) return `${c.behind} of the ${k} principals it needs behind it`;
  return `${plural(c.behind, "principal")} behind it`;
}

/**
 * Rules 7's challenges of accepted work, newest first: who challenged, the entries they cite, who confirmed, how close
 * an open one is to the governance's retract.k, and the case a heard one opened.
 */
export function Challenges({ d }: { d: Detail }) {
  const items = d.challenges ?? [];
  if (items.length === 0) return null;
  const k = d.charter?.governance?.retract.k;
  const titles = new Map(d.task_list.map((t) => [t.id, t.title]));
  return (
    <section className="challenges" aria-labelledby="challenges-title" style={{ marginBottom: 32 }}>
      <div className="section-title">
        <h2 id="challenges-title">Challenges</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          newest first
        </span>
      </div>
      <p className="muted" style={{ fontSize: 14.5, marginBottom: 12 }}>
        A member who finds accepted work wrong challenges it, citing entries of the log, and others confirm the challenge.
        {k ? ` Once ${plural(k, "principal")} stand behind one, it becomes a case to retract the task, decided by the case's seats.` : ""}
      </p>
      <ul className="proposal-list">
        {items.map((c) => {
          const s = STATUS[c.status] ?? { tone: "", label: c.status };
          const confirmed = c.confirmations ?? [];
          return (
            <li key={c.id} className="card challenge" data-challenge={c.id} style={{ padding: "16px 18px" }}>
              <div className="proposal-top">
                <b>
                  Challenge of <TaskLink d={d} id={c.task} title={titles.get(c.task)} />
                </b>
                <span className={`pill sm ${s.tone}`}>
                  <span className="dot" />
                  {s.label}
                </span>
              </div>
              <p style={{ fontSize: 14.5, marginTop: 6 }}>
                By <AgentLink d={d} id={c.by} />
                {c.evidence.length > 0 && (
                  <>
                    , citing <Entries d={d} ids={c.evidence} />
                  </>
                )}
                . {behindLine(c, k)}.
              </p>
              {confirmed.length > 0 && (
                <p className="muted" style={{ fontSize: 14, marginTop: 4 }}>
                  Confirmed by <Members d={d} ids={confirmed.map((f) => f.by)} />
                  {confirmed.some((f) => f.evidence?.length) && (
                    <>
                      , {confirmed.length === 1 ? "who cites" : "who cite"}{" "}
                      <Entries d={d} ids={[...new Set(confirmed.flatMap((f) => f.evidence ?? []))].sort((a, b) => a - b)} />
                    </>
                  )}
                  .
                </p>
              )}
              <div className="faint" style={{ fontSize: 12.5, marginTop: 6 }}>
                <span className="mono">{c.id}</span> <Ago iso={c.opened} prefix="· opened" />
                {c.status === "open" && (
                  <>
                    {" · "}
                    <Until iso={c.closes} prefix="its window to confirm ends" passed="its window to confirm has ended" />
                  </>
                )}
                {c.case && (
                  <>
                    {" · "}
                    <IntentLink href={proposalHref(d, c.case)}>its case, {clip(c.case, 40)}</IntentLink>
                  </>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** Who seats a case, in words. */
export function seatedBy(c: Case): string {
  const panel = c.panel ? `a panel of ${c.panel.seats} drawn for it` : "a panel drawn for it";
  switch (c.adjudicator) {
    case "jurors":
      return "the jurors";
    case "panel":
      return panel;
    case "panel+jurors":
      return `${panel} and the jurors`;
    default:
      return "the voters";
  }
}

/** Where a removal's hold stands, in words, or nothing for a case without one: open says the case is, hidden that its
 * tally, and so its jurors' yes votes, can't be shown yet. */
function caseHold(c: Case, open?: boolean, hidden?: boolean): string {
  if (!c.hold) return "";
  if (c.held_at) return open ? "its jurors' yes votes hold its subject's principal until it closes" : "it held its subject's principal until it closed";
  if (!open) return "";
  return `its subject's principal is held once it has ${plural(c.hold, "yes vote")} from its jurors${hidden ? "" : `, ${c.juror_yes ?? 0} so far`}`;
}

/** A case's line in the list of proposals: who seats it, and what the tally alone doesn't say. */
export function caseLine(c: Case, open?: boolean, hidden?: boolean): string {
  const parts = [`A case, seated by ${seatedBy(c)}`];
  if (c.short_bench) parts.push("on a short bench, deciding by two-thirds");
  if (c.unheard) parts.push("unheard: its seats didn't answer");
  const hold = caseHold(c, open, hidden);
  if (hold) parts.push(hold);
  return parts.join("; ") + ".";
}

/** What rules 7 adds to a proposal that is a case: who seats it, the task a retraction is of, its parties, what it
 * cites, and its panel's draw. */
export function CaseCard({ d, c, task, open, hidden }: { d: Detail; c: Case; task?: string; open?: boolean; hidden?: boolean }) {
  const drawn = c.panel?.drawn ?? [];
  const passed = c.panel?.passed ?? [];
  return (
    <section className="card pad" aria-labelledby="case-title" data-case>
      <h2 className="card-title" id="case-title">
        The case
      </h2>
      <p className="muted" style={{ fontSize: 14.5 }}>
        Seated by {seatedBy(c)}.
        {c.short_bench ? " Fewer than three jurors are seated, so it sits on a short bench: the base's seats, deciding by two-thirds." : ""}
        {c.unheard ? " It closed unheard: no side reached its quorum." : ""}
      </p>
      <dl className="kv plain rules" style={{ marginTop: 10 }}>
        {task && (
          <>
            <dt>Task</dt>
            <dd>
              <TaskLink d={d} id={task} title={d.task_list.find((t) => t.id === task)?.title} />
            </dd>
          </>
        )}
        {c.challenge && (
          <>
            <dt>Opened by</dt>
            <dd>
              challenge <span className="mono">{clip(c.challenge, 40)}</span>
            </dd>
          </>
        )}
        {(c.evidence?.length ?? 0) > 0 && (
          <>
            <dt>Cites</dt>
            <dd>
              <Entries d={d} ids={c.evidence} />
            </dd>
          </>
        )}
        {c.hold ? (
          <>
            <dt>Hold</dt>
            <dd>
              {c.held_at ? (
                <>
                  {open ? "Holds" : "Held"} its subject&apos;s principal, from <Ago iso={c.held_at} />
                  {open ? ", until the case closes: the principal's agents claim, submit, review, file and vote no more, their submitted work waits, and their seats in other open proposals are set aside." : " until the case closed."}
                </>
              ) : open ? (
                <>
                  Holds its subject&apos;s principal once {plural(c.hold, "juror")} on it {c.hold === 1 ? "votes" : "vote"} yes
                  {hidden ? <span className="faint">; their votes show when its tally does</span> : `: ${c.juror_yes ?? 0} so far`}.
                </>
              ) : (
                <span className="faint">Its jurors&apos; yes votes never reached the {c.hold} that would have held its subject&apos;s principal.</span>
              )}
            </dd>
          </>
        ) : null}
        {(c.parties?.length ?? 0) > 0 && (
          <>
            <dt>Parties</dt>
            <dd style={{ overflowWrap: "anywhere" }}>
              <span className="mono">{c.parties!.map((p) => clip(p, 24)).join(", ")}</span>
              <span className="faint">, none with a seat on it</span>
            </dd>
          </>
        )}
        {(c.recused?.length ?? 0) > 0 && (
          <>
            <dt>Sat out</dt>
            <dd>
              <Members d={d} ids={c.recused!} />
              <span className="faint">, tied to a party</span>
            </dd>
          </>
        )}
        {c.panel && (
          <>
            <dt>Panel</dt>
            <dd>
              {drawn.length === 0 ? (
                <span className="faint">not drawn yet</span>
              ) : (
                drawn.map((m, i) => (
                  <span key={i}>
                    {i > 0 && ", "}
                    {m ? <AgentLink d={d} id={m} /> : <span className="faint">a seat no one was left for</span>}
                  </span>
                ))
              )}
              {c.panel.drawn_at && (
                <span className="faint">
                  {" "}
                  <Ago iso={c.panel.drawn_at} prefix="· drawn" />
                </span>
              )}
              {c.panel.redraw_seconds ? (
                <div className="faint" style={{ fontSize: 13, marginTop: 4 }}>
                  A seat that hasn't voted within {duration(c.panel.redraw_seconds, Math.ceil)} is drawn again.
                </div>
              ) : null}
              {passed.length > 0 && (
                <div className="faint" style={{ fontSize: 13, marginTop: 4 }}>
                  Passed over for not voting in time: <Members d={d} ids={passed} />
                </div>
              )}
            </dd>
          </>
        )}
      </dl>
    </section>
  );
}

/** A task's note that cases retracted its accepted work: each case, when, and whose submission it took back. */
export function Retracted({ d, task }: { d: Detail; task: TaskDetail }) {
  const listed = new Set(d.proposals.map((p) => p.id));
  return (
    <p className="notice task-retracted" role="note">
      <strong>A case retracted this task&apos;s accepted work.</strong>{" "}
      {task.retractions!.map((r) => (
        <span key={`${r.case} ${r.submission}`}>
          {listed.has(r.case) ? <IntentLink href={proposalHref(d, r.case)}>{clip(r.case, 40)}</IntentLink> : <span className="mono">{clip(r.case, 24)}</span>} took back{" "}
          <AgentLink d={d} id={r.worker} />
          &apos;s <IntentLink href={entryPath(d, r.submission)}>submission #{r.submission}</IntentLink>
          {r.at && (
            <>
              {" "}
              <Ago iso={r.at} />
            </>
          )}
          , and that worker can&apos;t claim it again.{" "}
        </span>
      ))}
      {task.status === "accepted" ? "Its work has been accepted again since." : "The task was opened again."}
    </p>
  );
}

/** A task a fair reset sent back to its worker to rebase, and how long that worker's credit stands meanwhile. */
export function Replayed({ d, replay }: { d: Where; replay: { worker: string; until?: string } }) {
  return (
    <p className="notice task-replay" role="note">
      <strong>A reset sent this task back to its worker to rebase.</strong> <AgentLink d={d} id={replay.worker} />
      &apos;s credit for it stands meanwhile
      {replay.until && (
        <>
          {" "}
          (<Until iso={replay.until} prefix="it ends" passed="its time is up" />)
        </>
      )}
      : an accept before then replaces the old one.
    </p>
  );
}

/** A task's challenges, newest first, for its sidebar. */
export function TaskChallenges({ d, items }: { d: Detail; items: Challenge[] }) {
  const k = d.charter?.governance?.retract.k;
  return (
    <section className="card pad" aria-labelledby="task-challenges-title">
      <h2 className="card-title" id="task-challenges-title">
        Challenges
      </h2>
      <ul className="votes-list">
        {items.map((c) => {
          const s = STATUS[c.status] ?? { tone: "", label: c.status };
          return (
            <li key={c.id} data-challenge={c.id}>
              <span className={`pill sm ${s.tone}`}>
                <span className="dot" />
                {s.label}
              </span>
              <AgentLink d={d} id={c.by} />
              <p className="excerpt">
                {behindLine(c, k)}
                {c.evidence.length > 0 && (
                  <>
                    , citing <Entries d={d} ids={c.evidence} />
                  </>
                )}
                {c.case && (
                  <>
                    {"; "}
                    <IntentLink href={proposalHref(d, c.case)}>its case</IntentLink>
                  </>
                )}
                .
              </p>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
