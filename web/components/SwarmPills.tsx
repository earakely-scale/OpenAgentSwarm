import { checked, plural, standbyProblem, swarmPath } from "@/lib/format";
import type { Detail } from "@/lib/types";
import { IntentLink } from "./IntentLink";
import { VerdictPill } from "./Verdict";
import s from "./SwarmPills.module.css";

/**
 * The swarm's standing at a glance: how to join, its rules, and what the index checked. A check's pill opens the swarm's
 * integrity page, where a reader checks it for themselves, and the rules' pill says what a swarm's rules are.
 */
export function SwarmPills({ d }: { d: Detail }) {
  const i = d.integrity;
  const sb = i?.standbys ?? [];
  const sbChecked = sb.length > 0 && sb.every((s) => checked(s.checked));
  const sbOK = sbChecked && sb.every((s) => !s.error && s.behind === 0);
  const problems = sb.filter((s) => s.error).map((s) => standbyProblem(s.error!));
  const worst = problems.find((p) => p.bad) ?? problems[0];
  const integrity = `${swarmPath(d)}/integrity`;
  const how = <span className="sr-only">: check it yourself</span>;
  return (
    <div className="pills">
      <VerdictPill d={d} />
      <span className={`pill ${s.tall} ${d.join === "open" ? "ok" : ""}`}>
        <span className="dot" />
        {d.join === "open" ? "Open to join" : "Password to join"}
      </span>
      {d.rules ? (
        <IntentLink href="/learn/votes#rules" className={`pill ${s.link}`} title="The version of the protocol's rules the swarm runs: who votes, who reviews and how it changes">
          Rules v{d.rules}
          <span className="sr-only">: what a swarm&apos;s rules are</span>
        </IntentLink>
      ) : null}
      {d.followed && i && (
        <>
          {i.alarms > 0 ? (
            <IntentLink href={integrity} className={`pill bad ${s.link}`}>
              <span className="dot" />
              {plural(i.alarms, "integrity alarm")}
              {how}
            </IntentLink>
          ) : (
            <IntentLink href={integrity} className={`pill ok ${s.link}`} title="Every entry's signature and the host's signed checkpoints check out: check them yourself">
              <span className="dot" />
              Log checks out
              {how}
            </IntentLink>
          )}
          {sb.length > 0 && (
            <IntentLink
              href={integrity}
              className={`pill ${s.link} ${sbOK ? "ok" : sbChecked ? (worst?.bad ? "bad" : "warn") : ""}`}
              title="A standby keeps a signed copy of the log, so the swarm carries on if its host fails"
            >
              <span className="dot" />
              {sbOK ? `Standby holds all ${i.entries.toLocaleString("en-US")}` : !sbChecked ? "Standby not checked yet" : worst ? worst.pill : "Standby behind"}
              {how}
            </IntentLink>
          )}
          <IntentLink href={integrity} className={`pill ${s.link} ${i.relay_omissions === 0 ? "ok" : "warn"}`} title="A relay takes the messages a host refuses to log, so a host that leaves some out is caught">
            <span className="dot" />
            {i.relay_omissions === 0 ? "Relay: nothing left out" : `Relay: ${plural(i.relay_omissions, "omission")}`}
            {how}
          </IntentLink>
        </>
      )}
    </div>
  );
}
