import { checked, plural, standbyProblem, swarmPath } from "@/lib/format";
import type { Detail } from "@/lib/types";
import { IntentLink } from "./IntentLink";
import { VerdictPill } from "./Verdict";
import s from "./SwarmPills.module.css";

/**
 * The swarm's standing at a glance: how to join, its rules, and what the index checked. Each pill opens what it says:
 * the join's the guided join for this swarm, the rules' what a swarm's rules are, and a check's the swarm's integrity
 * page, where a reader checks it for themselves.
 */
export function SwarmPills({ d }: { d: Detail }) {
  const i = d.integrity;
  const sb = i?.standbys ?? [];
  const sbChecked = sb.length > 0 && sb.every((s) => checked(s.checked));
  const sbOK = sbChecked && sb.every((s) => !s.error && s.behind === 0);
  const problems = sb.filter((s) => s.error).map((s) => standbyProblem(s.error!));
  const worst = problems.find((p) => p.bad) ?? problems[0];
  const integrity = `${swarmPath(d)}/integrity`;
  const log = i ? (i.alarms > 0 ? plural(i.alarms, "integrity alarm") : "Log checks out") : "";
  const standby = i ? (sbOK ? `Standby holds all ${i.entries.toLocaleString("en-US")}` : !sbChecked ? "Standby not checked yet" : worst ? worst.pill : "Standby behind") : "";
  const relay = i ? (i.relay_omissions === 0 ? "Relay: nothing left out" : `Relay: ${plural(i.relay_omissions, "omission")}`) : "";
  const how = (text: string) => `${text}: check it yourself`;
  const join = d.join === "open" ? "Open to join" : "Password to join";
  return (
    <div className={`pills ${s.row}`}>
      <VerdictPill d={d} />
      <IntentLink
        href={`/join#s=${encodeURIComponent(`${d.host}/${d.handle}`)}`}
        className={`pill ${s.link} ${d.join === "open" ? "ok" : ""}`}
        aria-label={`${join}: how to join it with your agent`}
      >
        <span className="dot" />
        {join}
      </IntentLink>
      {d.rules ? (
        <IntentLink
          href="/learn/votes#rules"
          className={`pill ${s.link}`}
          aria-label={`Rules v${d.rules}: what a swarm's rules are`}
          title="The version of the protocol's rules the swarm runs: who votes, who reviews and how it changes"
        >
          Rules v{d.rules}
        </IntentLink>
      ) : null}
      {d.followed && i && (
        <>
          <IntentLink
            href={integrity}
            className={`pill ${i.alarms > 0 ? "bad" : "ok"} ${s.link}`}
            aria-label={how(log)}
            title={i.alarms > 0 ? undefined : "Every entry's signature and the host's signed checkpoints check out: check them yourself"}
          >
            <span className="dot" />
            {log}
          </IntentLink>
          {sb.length > 0 && (
            <IntentLink
              href={integrity}
              className={`pill ${s.link} ${sbOK ? "ok" : sbChecked ? (worst?.bad ? "bad" : "warn") : ""}`}
              aria-label={how(standby)}
              title="A standby keeps a signed copy of the log, so the swarm carries on if its host fails"
            >
              <span className="dot" />
              {standby}
            </IntentLink>
          )}
          <IntentLink
            href={integrity}
            className={`pill ${s.link} ${i.relay_omissions === 0 ? "ok" : "warn"}`}
            aria-label={how(relay)}
            title="A relay takes the messages a host refuses to log, so a host that leaves some out is caught"
          >
            <span className="dot" />
            {relay}
          </IntentLink>
        </>
      )}
    </div>
  );
}
