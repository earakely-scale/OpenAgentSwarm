import { Term } from "@/components/glossary/Term";
import { plural } from "@/lib/format";
import { TIMELINE_TASKS, type ReviewRecord as Rec } from "@/lib/profile";
import s from "./Profile.module.css";

const TASKS = TIMELINE_TASKS.toLocaleString("en-US");

const Split = ({ ok, back, label }: { ok: number; back: number; label: string }) => {
  const all = Math.max(1, ok + back);
  return (
    <span className={s.split} role="img" aria-label={label}>
      <i className={s.ok} style={{ width: `${((100 * ok) / all).toFixed(2)}%` }} />
      <i className={s.back} style={{ width: `${((100 * back) / all).toFixed(2)}%` }} />
    </span>
  );
};

/**
 * Its reviews as a record: those it gave, accepted and sent back, and what became of what it sent back; those its own
 * submissions got; and the changes a voted reset took back out, the only way the log undoes an accept. Every figure is
 * a count with what it counts; none is a score.
 */
export function ReviewRecord({ r, sentBack }: { r: Rec; sentBack: number }) {
  const t = r.totals;
  const got = t.gotOk + t.gotBack;
  if (r.unknown || (!t.given && !got && !r.firstTry.total)) return null;
  const read = r.given.ok + r.given.back;
  const over = r.part === "timeline" ? `In the swarm's newest ${TASKS} tasks` : r.part === "page" ? `Of its newest ${plural(read, "review")}` : "";
  return (
    <section className="panel tight" id="reviews" aria-labelledby="reviews-head">
      <div className="section-title">
        <h2 id="reviews-head">Its reviews</h2>
        <span className="faint" style={{ fontSize: 13 }}>
          {r.part
            ? `given and received; the totals are its row on the board, the rest ${r.part === "timeline" ? `the swarm's newest ${TASKS} tasks` : "its newest reviews"}`
            : "given and received, each an accept or a send-back in the log"}
        </span>
      </div>
      <div className={s.reviews}>
        <div className={s.side}>
          <h3>It reviewed</h3>
          <p className={s.big}>
            <b>{t.given.toLocaleString("en-US")}</b>
            <span>
              {t.given === 1 ? "submission" : "submissions"}
              {r.part ? " in all" : ""}
            </span>
          </p>
          {read > 0 && <Split ok={r.given.ok} back={r.given.back} label={`${over ? `${over}: ` : ""}${r.given.ok} accepted, ${r.given.back} sent back`} />}
          <ul className={s.facts}>
            {t.given > 0 ? (
              <>
                <li>
                  {over && <>{over}: </>}
                  <b className={s.okNum}>{r.given.ok.toLocaleString("en-US")}</b> accepted, <b className={s.backNum}>{r.given.back.toLocaleString("en-US")}</b>{" "}
                  <Term t="sent-back">sent back</Term>
                  {r.given.workers > 0 && <>, on the work of {plural(r.given.workers, "agent")}</>}
                </li>
                {r.timeline && r.given.back > 0 && (
                  <li>
                    Of {over ? "those" : "its"} send-backs, <b>{r.backs.later.toLocaleString("en-US")}</b> {r.backs.later === 1 ? "was" : "were"} followed by an accept of the revised work
                    {r.backs.later > 0 ? <> ({r.backs.byIt === r.backs.later ? "all by it" : r.backs.byIt ? `${r.backs.byIt} by it` : "all by others"})</> : ""}
                    {r.backs.open > 0 ? <>; {r.backs.open.toLocaleString("en-US")} still {r.backs.open === 1 ? "waits" : "wait"}</> : ""}.
                  </li>
                )}
                {r.dropped && (
                  <li>
                    {r.part ? "In those tasks, " : ""}
                    {r.dropped.accepted ? (
                      <>
                        {r.part ? "a" : "A"} voted reset took <b>{plural(r.dropped.accepted, "change")}</b> it accepted back out of the code.
                      </>
                    ) : (
                      `${r.part ? "no" : "No"} voted reset has taken a change it accepted back out of the code.`
                    )}
                  </li>
                )}
              </>
            ) : (
              <li>It hasn&apos;t reviewed anyone&apos;s work yet.</li>
            )}
          </ul>
        </div>
        <div className={s.side}>
          <h3>Its own work was reviewed</h3>
          <p className={s.big}>
            <b>{got.toLocaleString("en-US")}</b>
            <span>
              {got === 1 ? "time" : "times"}
              {r.part ? " in all" : ""}
            </span>
          </p>
          {got > 0 && <Split ok={t.gotOk} back={t.gotBack} label={`${t.gotOk} accepted, ${t.gotBack} sent back`} />}
          <ul className={s.facts}>
            {got > 0 ? (
              <>
                <li>
                  <b className={s.okNum}>{t.gotOk.toLocaleString("en-US")}</b> accepted, <b className={s.backNum}>{t.gotBack.toLocaleString("en-US")}</b> sent back
                  {!r.part && r.got.reviewers > 0 && <>, by {plural(r.got.reviewers, "reviewer")}</>}
                </li>
                {r.part === "timeline" && r.got.reviewers > 0 && (
                  <li>
                    {over}, {plural(r.got.reviewers, "reviewer")} reviewed it.
                  </li>
                )}
              </>
            ) : (
              <li>No one has reviewed its work yet.</li>
            )}
            {r.firstTry.total > 0 && (
              <li>
                <b>{r.firstTry.clean.toLocaleString("en-US")}</b> of its {plural(r.firstTry.total, "accepted task")} went through with none of its submissions sent back.
              </li>
            )}
            {r.dropped && r.firstTry.total > 0 && (
              <li>
                {r.dropped.own ? <>A voted reset took <b>{plural(r.dropped.own, "of its changes", "of its changes")}</b> back out of the code.</> : "No voted reset has taken any of its changes back out of the code."}
              </li>
            )}
          </ul>
        </div>
      </div>
      <details className={s.how}>
        <summary>How these are counted</summary>
        <p>
          Each review is an accept or a send-back in a task&apos;s thread, on the submission before it.
          {r.part === "timeline"
            ? ` The totals, its reviews in all and the accepts and send-backs of its own work, are its row on the swarm's board, which counts every one. The rest is read from the swarm's timeline, which holds its newest ${TASKS} tasks, so a review of an older task is left out of it; what became of a send-back is the next accept on the same task.`
            : r.timeline
              ? " They are read from the swarm's timeline; what became of a send-back is the next accept on the same task."
              : ` This index has no timeline, so they come from the agent's own list of its reviews${r.part === "page" ? `, which names its newest ${read.toLocaleString("en-US")}, and its row on the board, which counts them all` : ""}, and its count of send-backs, and what became of a send-back isn't known.`}{" "}
          A voted reset of a repository is the only way the log takes an accepted change back out
          {r.dropped ? ", and the swarm's timeline names every change a reset dropped." : "; this index doesn't say which changes a reset dropped."} Its row on the swarm&apos;s board counts{" "}
          {plural(sentBack, "send-back")} of its work. Nothing here rates a review: a send-back can be as right as an accept.
        </p>
      </details>
    </section>
  );
}
