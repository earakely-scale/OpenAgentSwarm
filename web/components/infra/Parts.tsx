"use client";

import { IntentLink } from "@/components/IntentLink";
import { plural } from "@/lib/format";
import { lags, partSection, partTone, type Filter, type Part } from "@/lib/infra/model";
import { RULES, TONE_WORD } from "@/lib/status/model";
import { Ago, Bits } from "./Bits";
import { Glyph } from "./InfraGraph";
import s from "./Infra.module.css";

const WORDS = {
  witness: { title: "Witnesses", one: "witness", lead: "Each cosigns its swarms' checkpoints, so a host can't show anyone a different history. Its latest cosignature on each, and how old it is:" },
  standby: { title: "Standbys", one: "standby", lead: "Each keeps its own checked copy of its swarms' logs, for the voters to move a swarm to if its host fails. How far behind each copy is:" },
  relay: { title: "Relays", one: "relay", lead: "Each takes a member's message when the host refuses it or doesn't log it in time. Whether each host has logged everything it holds:" },
} as const;

function PartCard({ p, f, now, many }: { p: Part; f: Filter; now: number; many: boolean }) {
  const tone = partTone(p);
  const rows = p.rows.filter((r) => lags(r.check, f));
  return (
    <li className={`${s.part} ${s[tone]}`}>
      <div className={s.partHead}>
        <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" className={s.partGlyph}>
          <Glyph kind={p.kind} x={8} y={8} />
        </svg>
        <h3 className={s.partName}>
          <bdi>{p.who}</bdi>
        </h3>
        <span className={s.partState}>
          {TONE_WORD[tone]}
          {p.rows.length > 1 && ` · ${plural(p.rows.length, "swarm")}`}
        </span>
      </div>
      {p.url && (
        <p className={s.partUrl}>
          {p.kind === "witness" ? <a href={p.url}>{p.url.replace(/^https:\/\//, "").replace(/\/$/, "")}</a> : p.url.replace(/^https:\/\//, "")}
        </p>
      )}
      <ul className={s.partRows}>
        {rows.map((r) => (
          <li key={r.check.id} className={`${s.check} ${s[r.check.tone]}`}>
            <span className={s.partSwarm}>
              <IntentLink href={`${r.swarm.path}/integrity`}>
                <bdi>{r.swarm.name}</bdi>
              </IntentLink>
              {many && <span className={s.rowMeta}> on {r.host}</span>}
            </span>
            <span className={s.checkState}>
              <i aria-hidden="true" />
              {r.check.state}
              {r.check.tone !== "none" && r.check.state !== TONE_WORD[r.check.tone] && <span className="sr-only"> ({TONE_WORD[r.check.tone].toLowerCase()})</span>}
            </span>
            <span className={s.checkValue}>
              <Bits bits={r.check.value} now={now} />
              {r.check.checked && (
                <span className={s.checked}>
                  {" · checked "}
                  <Ago at={r.check.checked} now={now} />
                </span>
              )}
            </span>
          </li>
        ))}
      </ul>
    </li>
  );
}

/**
 * The witnesses, standbys and relays the swarms name, each once however many swarms name it, with what its check on
 * each says: a witness's latest cosignature and its age, a standby's lag, whether a relay's messages were all logged.
 */
export function Parts({ parts, f, now, kinds = ["witness", "standby", "relay"] }: { parts: Part[]; f: Filter; now: number; kinds?: Part["kind"][] }) {
  const many = new Set(parts.flatMap((p) => p.rows.map((r) => r.host))).size > 1;
  return (
    <>
      {kinds.map((k) => {
        const list = parts.filter((p) => p.kind === k);
        const shown = list.filter((p) => p.rows.some((r) => lags(r.check, f)));
        const w = WORDS[k];
        return (
          <section key={k} className={s.section} id={partSection(k)} aria-labelledby={`${partSection(k)}-title`}>
            <div className={s.sectionHead}>
              <h2 id={`${partSection(k)}-title`}>
                {w.title} <span className={s.count}>{list.length}</span>
              </h2>
              <p>{list.length ? w.lead : `The swarms checked here name no ${w.one}.`}</p>
            </div>
            {list.length > 0 && !shown.length && <p className={s.empty}>No {w.one} to look at under this filter.</p>}
            {shown.length > 0 && (
              <ul className={s.parts}>
                {shown.map((p) => (
                  <PartCard key={p.ref} p={p} f={f} now={now} many={many} />
                ))}
              </ul>
            )}
            <p className={s.rule}>{RULES[k]}</p>
          </section>
        );
      })}
    </>
  );
}
