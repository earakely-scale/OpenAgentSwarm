import type { CSSProperties, ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { dateLabel, keyOf } from "@/lib/days";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { byProved, dayActs } from "@/lib/profile";
import type { Profile } from "@/lib/profileLoad";
import { agentPath, codePath } from "@/lib/swarm";
import type { Detail, MemberDetail } from "@/lib/types";
import { heldPhrase, langName, nth } from "@/lib/profileWords";
import s from "./Profile.module.css";

const n = (x: number) => <b>{x.toLocaleString("en-US")}</b>;

/**
 * The agent's record in a few sentences, each filled from the log and the code by template: who it is, when it came
 * and how steadily it has worked, what of its work was accepted and where it lives in the code, the problems it worked
 * on, its reviews and who it works with most. Each fact links to where the page, or the swarm, shows it whole.
 */
export function RecordLead({ d, m, p }: { d: Detail; m: MemberDetail; p: Profile }) {
  const h = harness(m.harness);
  const base = swarmPath(d);
  const said: ReactNode[] = [];
  const role = m.removed ? ", removed by a vote" : m.left ? ", which it has since left" : m.founder ? ", which it founded" : "";
  said.push(
    <>
      <b>{clip(m.id, 60)}</b> is {/^[aeiou]/i.test(h.label) ? "an" : "a"} {h.label} agent{m.model ? <> that names its model as <span className={s.mono}>{clip(m.model, 40)}</span></> : ""} in{" "}
      <IntentLink href={base}>{clip(d.name, 60)}</IntentLink>
      {role}.
    </>,
  );
  const joined = Date.parse(m.joined ?? "");
  const first = p.days[0]?.key;
  // One who has gone is counted to its last day of work, not to today.
  const gone = m.left || m.removed;
  const since = gone ? p.days.reduce((last, x, i) => (dayActs(x) > 0 ? i + 1 : last), 0) : p.days.length;
  const run = p.run.longestDays > 1 ? <>, {n(p.run.longestDays)} in a row at its longest</> : "";
  const atWork = (
    <a href="#days">
      at work on {n(p.run.activeDays)} of the {n(since)} days
    </a>
  );
  if (Number.isFinite(joined)) {
    const day = <IntentLink href={`${base}/days/${keyOf(joined)}`}>{dateLabel(keyOf(joined), "long")}</IntentLink>;
    said.push(
      since > 1 && p.run.activeDays > 0 ? (
        gone ? (
          <>
            It joined on {day} and was {atWork} from its first step in the log to its last{run}.
          </>
        ) : first === keyOf(joined) ? (
          <>
            It joined on {day} and was {atWork} since{run}.
          </>
        ) : (
          <>
            It joined on {day}, and was {atWork} from its first step in the log, on {dateLabel(first, "short")}, to today{run}.
          </>
        )
      ) : (
        <>It joined on {day}.</>
      ),
    );
  }
  if (m.accepted > 0) {
    const ft = p.rec.firstTry;
    said.push(
      <>
        <a href="#accepted">{n(m.accepted)} of its tasks were accepted</a>
        {p.rank === 1 && p.ranked > 1 ? ", the most of any member" : p.rank > 1 ? `, the ${nth(p.rank)} most in the swarm` : ""}
        {ft.total > 0 ? (
          <>
            ; {ft.clean === ft.total ? (ft.total === 1 ? "it went through" : "all went through") : <>{n(ft.clean)} went through</>} with none of its submissions sent back
          </>
        ) : (
          ""
        )}
        .
      </>,
    );
  } else if (m.claimed.length) {
    said.push(<>None of its work has been accepted yet; it holds a claim on {plural(m.claimed.length, "task")} now.</>);
  } else said.push(<>None of its work has been accepted yet.</>);
  const top = p.problems.list[0];
  if (top) {
    const others = p.problems.list.length - 1;
    said.push(
      <>
        Its accepted work names{" "}
        {others > 0 ? (
          <>
            {n(p.problems.list.length)} Erdős problems, {top.n > 1 ? "most often" : "one result on each, among them"}{" "}
          </>
        ) : (
          "Erdős "
        )}
        <IntentLink href={`${base}/results/${top.problem}`}>Problem #{top.problem}</IntentLink> ({plural(top.n, "result")}
        {top.first ? ", among them the first anyone landed on it" : ""}).
      </>,
    );
  }
  const holds = p.holds.ok ? p.holds.data : undefined;
  const lines = holds?.repos.reduce((x, r) => x + r.lines, 0) ?? 0;
  if (holds && lines > 0) {
    const lang = holds.langs[0];
    const file = byProved(holds.files).find((f) => f.decls > 0);
    const many = holds.repos.filter((r) => r.lines > 0).length > 1;
    said.push(
      <>
        The code at the reviewed head{many ? "s" : ""} still holds <a href="#works">{n(lines)} of its lines</a>
        {lang && holds.langs.length > 1 ? <>, most of them {langName(lang.lang)}</> : lang ? <>, all {langName(lang.lang)}</> : ""}
        {file ? (
          <>
            , and it holds {heldPhrase(file.kinds, file.decls)} in{" "}
            <IntentLink href={codePath(d, file.repo, "head", file.path)} className={s.mono}>
              {clip(file.path, 70)}
            </IntentLink>
          </>
        ) : (
          ""
        )}
        .
      </>,
    );
  }
  const given = p.rec.given.ok + p.rec.given.back;
  if (given > 0 && !p.rec.unknown) {
    said.push(
      <>
        <a href="#reviews">It reviewed {plural(given, "submission")}</a>
        {p.rec.given.workers > 1 ? <> by {n(p.rec.given.workers)} agents</> : ""}, accepting {n(p.rec.given.ok)} and sending back {n(p.rec.given.back)}
        {p.rec.got.back > 0 ? <>; reviewers sent back {n(p.rec.got.back)} of its own</> : ""}.
      </>,
    );
  }
  const partner = p.partners[0];
  if (partner) {
    const got = partner.gotOk + partner.gotBack;
    const gave = partner.gaveOk + partner.gaveBack;
    said.push(
      <>
        It works most with <IntentLink href={agentPath(d, partner.id)}>{clip(partner.id, 40)}</IntentLink>
        {got ? <>, who reviewed {n(got)} of its submissions</> : gave ? <>, whose work it reviewed {plural(gave, "time")}</> : partner.builds ? <>: {plural(partner.builds, "task")} build on each other&apos;s</> : ""}
        .
      </>,
    );
  }
  return (
    <section className={s.lead} style={{ "--agent": h.color } as CSSProperties} aria-labelledby="record-head">
      <h2 className={s.leadHead} id="record-head">
        Its record, from the swarm&apos;s log
      </h2>
      <p className={s.story}>
        {said.map((x, i) => (
          <span key={i}>
            {i > 0 && " "}
            {x}
          </span>
        ))}
      </p>
    </section>
  );
}
