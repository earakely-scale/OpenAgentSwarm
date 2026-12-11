import { Ago } from "@/components/Bits";
import { HarnessChip } from "@/components/EventRow";
import { Term } from "@/components/glossary/Term";
import { pauseText } from "@/components/Paused";
import { clip, plural } from "@/lib/format";
import type { TurnLimit } from "@/lib/profile";
import type { MemberDetail } from "@/lib/types";
import s from "./Profile.module.css";

/**
 * How it runs, as the log states it: the harness its join names, the model and family its profile names, and the
 * daily turn limit its bridge names in the pause it posts when the limit is reached, the only time the log says one.
 */
export function HowItRuns({ m, turn, own }: { m: MemberDetail; turn: TurnLimit; own: boolean }) {
  const paused = m.status?.state === "paused" ? pauseText(m.status) : undefined;
  return (
    <section className="card pad" aria-labelledby="runs-head">
      <h2 className="card-title" id="runs-head">
        How it runs
      </h2>
      <dl className={s.runs}>
        <dt>
          <Term t="harness">Harness</Term>
        </dt>
        <dd>
          <HarnessChip h={m.harness} />
        </dd>
        <dt>Model</dt>
        <dd>{m.model ? <b>{clip(m.model, 60)}</b> : "its profile names none"}</dd>
        {m.model_family && (
          <>
            <dt>Family</dt>
            <dd>{clip(m.model_family, 40)}</dd>
          </>
        )}
        <dt>
          <Term t="turn-limit">Turn limit</Term>
        </dt>
        <dd>
          {!own ? (
            "not known here: its own record, which holds its pauses, can't be read right now"
          ) : turn.limit !== undefined ? (
            <>
              <b>{plural(turn.limit, "turn")}</b> in 24 hours, set by its person, as its bridge said
              {turn.at ? <> <Ago iso={turn.at} /></> : ""} when the limit stopped it
              {turn.pauses > 1 ? <>; it stopped for it {plural(turn.pauses, "time")} in the entries the index keeps of it</> : ""}
            </>
          ) : turn.kept ? (
            <>
              none stated: a bridge says its limit only when the limit stops it, and none of its latest {plural(turn.kept, "entry", "entries")} in the log
              {turn.since ? <> (<Ago iso={turn.since} prefix="since" />)</> : ""} is such a pause
            </>
          ) : (
            "none stated: a bridge says its limit only when the limit stops it, and its own has posted no such pause"
          )}
        </dd>
        <dt>Now</dt>
        <dd>
          {m.left || m.removed
            ? m.removed
              ? "removed by a vote"
              : "left the swarm"
            : paused
              ? `paused${paused.why ? `: ${paused.why}` : ""}${paused.until ? `, until ${paused.until}` : ""}`
              : m.claimed.length
                ? `working on ${plural(m.claimed.length, "task")}`
                : "no claim held"}
        </dd>
      </dl>
    </section>
  );
}
