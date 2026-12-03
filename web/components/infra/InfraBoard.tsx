"use client";

import { useEffect, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { Ago } from "./Bits";
import { lit } from "@/lib/infra/graph";
import { counts, fleet, hostAllTone, hostPath, partsOf, type Infra, type InfraHost, type Part } from "@/lib/infra/model";
import { census, verdict } from "@/lib/infra/verdict";
import { plural, REPO } from "@/lib/format";
import { TONE_WORD } from "@/lib/status/model";
import { Filters, useFilter } from "./Filters";
import { HostFacts } from "./HostFacts";
import { InfraGraph } from "./InfraGraph";
import { Matrix } from "./Matrix";
import { Parts } from "./Parts";
import { useInfra } from "./useInfra";
import s from "./Infra.module.css";

/** The fleet in a strip: how many hosts, swarms, witnesses, standbys and relays, and how many of each lag. */
export function Fleet({ hosts, parts }: { hosts: InfraHost[]; parts: Part[] }) {
  return (
    <ul className={s.fleet} aria-label="How many of each, and how many lag">
      {fleet(hosts, parts).map((t) => (
        <li key={t.key} className={`${s.tile} ${s[t.tone]}`}>
          <span className={s.tileLabel}>{t.label}</span>
          <span className={s.fleetN}>{t.n.toLocaleString("en-US")}</span>
          <span className={s.tileDetail}>{!t.n ? "none checked" : t.behind ? `${t.behind} behind` : t.tone === "ok" ? "all keeping up" : "not checked"}</span>
          {t.tone !== "none" && <span className="sr-only">({TONE_WORD[t.tone]})</span>}
        </li>
      ))}
    </ul>
  );
}

/** The live headline and its announcement when it changes, as the status page does it. */
export function Hero({ kicker, title, lead, tone, at, now, unreachable, address, children }: { kicker: string; title: string; lead: string; tone: string; at: string; now: number; unreachable: boolean; address?: boolean; children?: React.ReactNode }) {
  const [said, setSaid] = useState("");
  const shown = useRef(title);
  useEffect(() => {
    if (title === shown.current) return;
    shown.current = title;
    setSaid(`${title}. ${lead}`);
  }, [title, lead]);
  return (
    <header className={`${s.hero} ${s[tone]}`}>
      <p className={s.kicker}>
        <span className={`${s.live}${unreachable ? ` ${s.lost}` : ""}`} aria-hidden="true" />
        {kicker} · checked <Ago at={at} now={now} /> · every 30 s
      </p>
      <h1 className={`${s.verdict}${address ? ` ${s.address}` : ""}`}>
        <span className={s.orb} aria-hidden="true" />
        <span>{title}</span>
      </h1>
      <p className={s.lead}>{lead}</p>
      {children}
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
      {unreachable && (
        <p className={s.banner} role="status">
          This browser can&apos;t reach the site right now. What&apos;s shown is as checked <Ago at={at} now={now} />.
        </p>
      )}
    </header>
  );
}

function HostCard({ h, f, since, now }: { h: InfraHost; f: ReturnType<typeof useFilter>[0]; since?: string; now: number }) {
  const tone = hostAllTone(h);
  const trouble = h.swarms.flatMap((x) => x.checks ?? []).filter((c) => c.tone === "warn" || c.tone === "bad").length + (h.catalog && !h.catalog.ok && h.catalog.read ? 1 : 0);
  const id = `host-${h.host.replace(/[^a-z0-9-]/g, "-")}`;
  return (
    <article className={`card ${s.hostCard} ${s[tone]}`} aria-labelledby={`${id}-name`}>
      <header className={s.hostHead}>
        <h3 id={`${id}-name`} className={s.hostName}>
          <IntentLink href={hostPath(h.host)}>{h.host}</IntentLink>
        </h3>
        <span className={s.hostState}>
          <i aria-hidden="true" />
          {trouble ? `${trouble} to look at` : tone === "ok" ? "All keeping up" : h.swarms.length ? "Nothing checked" : "No swarm listed"}
        </span>
        <IntentLink href={hostPath(h.host)} className={s.hostMore}>
          Its page →
        </IntentLink>
      </header>
      <HostFacts h={h} since={since} now={now} />
      <Matrix host={h} f={f} now={now} id={`${id}-table`} />
    </article>
  );
}

/**
 * Everything the swarms run on, read when the page rendered and again every 30 s while it's open: the verdict, the
 * fleet in numbers, the graph, each host with its swarms and every part they run on, then each witness, standby and
 * relay across the swarms that name it. A filter narrows all of it to what lags.
 */
export function InfraBoard({ initial }: { initial: Infra }) {
  const { infra, now, unreachable } = useInfra(initial);
  const [f, setF] = useFilter();
  const hosts = infra.hosts;
  const parts = partsOf(hosts);
  const v = verdict(infra, hosts, parts);
  const unchecked = hosts.reduce((n, h) => n + h.swarms.filter((x) => x.followed && !x.checks).length, 0);
  return (
    <div className={s.board}>
      <Hero kicker="Infrastructure" title={v.headline} lead={v.lead} tone={v.tone} at={infra.at} now={now} unreachable={unreachable} />
      {hosts.length > 0 && (
        <>
          <Fleet hosts={hosts} parts={parts} />
          <Filters f={f} set={setF} counts={counts(hosts)} />
          <InfraGraph hosts={hosts} parts={parts} lit={lit(hosts, f)} words={`${census(hosts, parts)}.`} />
          <section className={s.section} id="hosts" aria-labelledby="hosts-title">
            <div className={s.sectionHead}>
              <h2 id="hosts-title">
                Host by host <span className={s.count}>{hosts.length}</span>
              </h2>
              <p>
                What the registry and the index say of each host, what it says of itself, and the production monitor&apos;s record of its pages; then each
                swarm it serves, with the state of every part it runs on, as the <IntentLink href="/status">status page</IntentLink> checked it.
              </p>
            </div>
            {hosts.map((h) => (
              <HostCard key={h.host} h={h} f={f} since={infra.monitor.since} now={now} />
            ))}
          </section>
          <Parts parts={parts} f={f} now={now} />
        </>
      )}
      <section className={s.section} aria-labelledby="how-title">
        <div className={s.sectionHead}>
          <h2 id="how-title">How it&apos;s read</h2>
        </div>
        <ul className={s.notes}>
          <li>
            Every state here is the <IntentLink href="/status">status page&apos;s</IntentLink> check of the same part, made at the same moment, and each
            swarm&apos;s <span className={s.nowrap}>integrity page</span> holds what the index checked of its log: the numbers are the same in all three.
          </li>
          {infra.source === "index" && (
            <li>
              The hosts are those the index reads, as the registry lists them in{" "}
              <a href={`${REPO}/blob/main/registry/hosts.json`}>registry/hosts.json</a>, with each one&apos;s latest catalog read.
            </li>
          )}
          {infra.source === "swarms" && (
            <li>
              This index doesn&apos;t list the hosts it reads, so the hosts here are those it lists a swarm on; a host in the registry&apos;s{" "}
              <a href={`${REPO}/blob/main/registry/hosts.json`}>registry/hosts.json</a> with no swarm listed yet doesn&apos;t show.
            </li>
          )}
          {unchecked > 0 && (
            <li>
              {plural(unchecked, "swarm")} the index follows {unchecked === 1 ? "isn't" : "aren't"} checked here, past the most recently active the status
              checks; each one&apos;s integrity page shows its checks.
            </li>
          )}
          {infra.oldIndex && (
            <li>
              This index is older than the page: it doesn&apos;t report swarms&apos; standbys or relays, which show as not reported, or which cosignatures
              it verified.
            </li>
          )}
          <li>
            A witness, standby or relay is named by each swarm&apos;s charter; one that several swarms name shows once, with each swarm&apos;s check of it.
            A host&apos;s own description, at <code>/.well-known/oas-host.json</code>, gives its key, its protocol and the address of its witness.
          </li>
        </ul>
      </section>
    </div>
  );
}
