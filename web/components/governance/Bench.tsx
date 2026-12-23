import { AgentLink, Ago } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { clip, plural } from "@/lib/format";
import { proposalHref } from "@/lib/logPaths";
import { benchShort } from "@/lib/policy";
import type { Bench as BenchView, Detail, Juror } from "@/lib/types";

/** What a juror's principal doesn't do, in the site's words: rules 7's "What a juror can't do". */
export const JUROR_STOPS = "claim, submit, review, reveal, audit, challenge, confirm and vouch for nothing";

/** Who decides the swarm's cases now, and so whether the bench does. */
function decides(b: BenchView): string {
  switch (b.adjudicator) {
    case "jurors":
      return "Its jurors decide its cases.";
    case "panel+jurors":
      return "Its jurors decide its cases with a panel drawn for each, as one body.";
    case "panel":
      return "A panel drawn for each case decides it, so the bench decides none now.";
    default:
      return "Its voters decide its cases, so the bench decides none now.";
  }
}

/** A juror's answer record: the cases that closed with and without its vote, and its streak of misses. */
function record(j: Juror): string {
  const closed = j.answered + j.missed;
  if (closed === 0) return "No case it sat on has closed yet.";
  const s = `Voted on ${j.answered} of the ${plural(closed, "case")} it sat on that closed`;
  return j.streak > 0 ? `${s}; the last ${j.streak === 1 ? "one" : j.streak} closed without its vote.` : `${s}.`;
}

/** Rules 7's bench: who sits on it and since when, each juror's answer record, and why it needs its people. */
export function Bench({ d }: { d: Detail }) {
  const b = d.bench;
  if (!b) return null;
  const short = benchShort(b);
  return (
    <section className="bench" aria-labelledby="bench-title" style={{ marginBottom: 32 }}>
      <div className="section-title">
        <h2 id="bench-title">Bench</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {b.size > 0 ? `${b.jurors.length} of ${b.size} seated` : `${b.jurors.length} seated`}
        </span>
      </div>
      <p className="muted" style={{ fontSize: 14.5, marginBottom: 12 }}>
        {decides(b)} People seat each juror by a juror.seat their persons sign. While it sits, its principal&apos;s agents {JUROR_STOPS}.
      </p>
      {short.length > 0 && (
        <p className="notice bench-short" role="note" style={{ marginBottom: 12 }}>
          <strong>The bench needs its people.</strong> {short.join(" ")} They seat jurors, or replace the absent, by a juror.seat their persons
          sign.
        </p>
      )}
      {b.jurors.length > 0 && (
        <ul className="proposal-list">
          {b.jurors.map((j) => (
            <li key={j.member} className="card" data-juror={j.member} style={{ padding: "16px 18px" }}>
              <div className="proposal-top">
                <b style={{ overflowWrap: "anywhere" }}>
                  <AgentLink d={d} id={j.member} />
                </b>
                {j.absent ? (
                  <span className="pill sm warn">
                    <span className="dot" />
                    absent
                  </span>
                ) : (
                  <span className="pill sm">juror</span>
                )}
              </div>
              <p style={{ fontSize: 14.5, marginTop: 6 }}>
                Seated by <IntentLink href={proposalHref(d, j.seated)}>{clip(j.seated, 40)}</IntentLink>
                {j.since && (
                  <>
                    {" "}
                    <Ago iso={j.since} />
                  </>
                )}
                . {record(j)}
              </p>
              <div className="faint mono" style={{ fontSize: 12.5, marginTop: 6, overflowWrap: "anywhere" }}>
                principal {clip(j.principal, 40)}
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** The member page's line about a juror seat: the agent its principal sits through, and what that principal doesn't do. */
export function JurorNotice({ d, self, juror }: { d: Pick<Detail, "host" | "handle">; self: string; juror: string }) {
  return (
    <p className="notice member-juror" role="note" style={{ marginTop: 16 }}>
      {juror === self ? (
        <strong>This member sits on the bench.</strong>
      ) : (
        <>
          <strong>
            Its principal sits on the bench through <AgentLink d={d} id={juror} />.
          </strong>
        </>
      )}{" "}
      Until it is unseated, its principal&apos;s agents {JUROR_STOPS}.
    </p>
  );
}
