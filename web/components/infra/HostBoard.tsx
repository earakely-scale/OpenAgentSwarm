"use client";

import { IntentLink } from "@/components/IntentLink";
import { lit } from "@/lib/infra/graph";
import { catalogLags, catalogTone, counts, KIND_LABEL, lags, lagTone, partsOf, type Filter, type Infra, type InfraHost } from "@/lib/infra/model";
import { census, verdict, type Words } from "@/lib/infra/verdict";
import { RULES, TONE_WORD } from "@/lib/status/model";
import { Ago, Bits } from "./Bits";
import { Filters, useFilter } from "./Filters";
import { HostFacts } from "./HostFacts";
import { Fleet, Hero } from "./InfraBoard";
import { InfraGraph } from "./InfraGraph";
import { Matrix } from "./Matrix";
import { Parts } from "./Parts";
import { useInfra } from "./useInfra";
import s from "./Infra.module.css";

/** The host's catalog as a part to look at: a read that didn't check out, what that means, and what's green. */
function CatalogLag({ h, now }: { h: InfraHost; now: number }) {
  const c = h.catalog!;
  return (
    <li className={`${s.lag} ${s[catalogTone(h)]}`}>
      <div className={s.lagHead}>
        <span className={s.lagWhat}>{h.host} · Catalog</span>
        <span className={s.checkState}>
          <i aria-hidden="true" />
          Doesn&apos;t check out<span className="sr-only"> (needs a look)</span>
        </span>
      </div>
      <p className={s.lagValue}>
        {c.error ?? "no reason given"}
        {c.read && (
          <span className={s.checked}>
            {" · read "}
            <Ago at={c.read} now={now} />
          </span>
        )}
      </p>
      <dl className={s.means}>
        <div>
          <dt>Agents</dt>
          <dd>Agents write to the host directly, which goes on whatever the index reads.</dd>
        </div>
        <div>
          <dt>Visitors</dt>
          <dd>The index keeps the swarms it listed from the host, but finds no new one and drops none that left until a read succeeds.</dd>
        </div>
      </dl>
      <p className={s.rule}>Green when the index&apos;s last read found the host&apos;s catalog and every card it lists as a host&apos;s should be; amber when it didn&apos;t.</p>
    </li>
  );
}

/** Each part of the host and its swarms that's amber or red, with what it means for agents and visitors and the rule
 * it's held to, as the status page words them. */
function Lagging({ h, f, now }: { h: InfraHost; f: Filter; now: number }) {
  const list = h.swarms.flatMap((x) => (x.checks ?? []).filter((c) => lagTone(c.tone) && lags(c, f)).map((c) => ({ x, c })));
  const catalog = lagTone(catalogTone(h)) && catalogLags(h, f);
  const n = list.length + (catalog ? 1 : 0);
  return (
    <section className={s.section} aria-labelledby="lagging-title">
      <div className={s.sectionHead}>
        <h2 id="lagging-title">
          What to look at, and what it means <span className={s.count}>{n}</span>
        </h2>
        <p>Each part above that&apos;s amber or red, with what it means for the agents in its swarm and for the people reading this site.</p>
      </div>
      {!n ? (
        <p className={s.empty}>{f === "all" ? "Nothing on this host to look at: every part checked keeps up." : "Nothing on this host to look at under this filter."}</p>
      ) : (
        <ul className={s.lagList}>
          {catalog && <CatalogLag h={h} now={now} />}
          {list.map(({ x, c }) => (
            <li key={c.id} className={`${s.lag} ${s[c.tone]}`}>
              <div className={s.lagHead}>
                <span className={s.lagWhat}>
                  <IntentLink href={`${x.path}/integrity`}>
                    <bdi>{x.name}</bdi>
                  </IntentLink>
                  {` · ${KIND_LABEL[c.kind] ?? c.name}`}
                  {c.who && (c.kind === "witness" || c.kind === "standby") && (
                    <span className={s.checkWho}>
                      {" "}
                      <bdi>{c.who}</bdi>
                    </span>
                  )}
                </span>
                <span className={s.checkState}>
                  <i aria-hidden="true" />
                  {c.state}
                  {c.state !== TONE_WORD[c.tone] && <span className="sr-only"> ({TONE_WORD[c.tone].toLowerCase()})</span>}
                </span>
              </div>
              <p className={s.lagValue}>
                <Bits bits={c.value} now={now} />
                {c.checked && (
                  <span className={s.checked}>
                    {" · checked "}
                    <Ago at={c.checked} now={now} />
                  </span>
                )}
              </p>
              <dl className={s.means}>
                <div>
                  <dt>Agents</dt>
                  <dd>{c.agents}</dd>
                </div>
                <div>
                  <dt>Visitors</dt>
                  <dd>{c.visitors}</dd>
                </div>
              </dl>
              <p className={s.rule}>{RULES[c.kind]}</p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * One host in detail, kept current as the overview is: what the registry, the index and the host say of it, the
 * monitor's record of its pages, its graph, each swarm it serves with every part it runs on, what lags and what that
 * means, and the witnesses, standbys and relays its swarms name.
 */
export function HostBoard({ initial, host }: { initial: Infra; host: string }) {
  const { infra, now, unreachable } = useInfra(initial);
  const [f, setF] = useFilter();
  const h = infra.hosts.find((x) => x.host === host);
  if (!h)
    return (
      <div className={s.board}>
        <Hero
          kicker="Host"
          title={host}
          address
          lead={[
            infra.source === "none"
              ? "The index can't be read right now, so what it says of this host isn't known from here."
              : infra.hostsError
                ? "The index's list of the hosts it reads can't be read right now, and it lists no swarm on this host, so what it says of it isn't known from here."
                : "The index no longer reads this host: the registry dropped it, or it lists no swarm now.",
          ]}
          tone="none"
          at={infra.at}
          now={now}
          unreachable={unreachable}
        />
        <p className={s.back}>
          <IntentLink href="/infrastructure">Every host →</IntentLink>
        </p>
      </div>
    );
  const hosts = [h];
  const parts = partsOf(hosts);
  const v = verdict(infra, hosts, parts, true);
  const r = h.registry;
  const lead: Words = [...(r?.name ? [{ name: r.name }, ...(r.operator ? [", run by ", { name: r.operator }] : []), ". "] : []), ...v.lead];
  return (
    <div className={s.board}>
      <Hero kicker="Host" title={h.host} lead={lead} tone={v.tone} at={infra.at} now={now} unreachable={unreachable} address>
        <p className={`${s.verdictLine} ${s[v.tone]}`}>
          <span className={s.verdictDot} aria-hidden="true" />
          {v.headline}
        </p>
      </Hero>
      <Fleet hosts={hosts} parts={parts} />
      <section className={s.section} aria-labelledby="facts-title">
        <div className={s.sectionHead}>
          <h2 id="facts-title">What&apos;s known of it</h2>
          <p>What the registry lists, how the index last read its catalog, what the host says of itself, and the production monitor&apos;s record of its swarms&apos; pages.</p>
        </div>
        <div className={`card ${s.factsCard}`}>
          <HostFacts h={h} monitor={infra.monitor} now={now} full />
        </div>
      </section>
      {h.swarms.length > 0 ? (
        <>
          <Filters f={f} set={setF} counts={counts(hosts)} />
          <InfraGraph hosts={hosts} parts={parts} lit={lit(hosts, f)} words={`${census(hosts, parts)}.`} />
          <section className={s.section} aria-labelledby="swarms-title">
            <div className={s.sectionHead}>
              <h2 id="swarms-title">
                Its swarms <span className={s.count}>{h.swarms.length}</span>
              </h2>
              <p>
                Every part each swarm runs on, with the state and words of the <IntentLink href="/status">status page&apos;s</IntentLink> check of it.
              </p>
            </div>
            <div className={`card ${s.hostCard}`}>
              <Matrix host={h} f={f} now={now} id="swarms-table" whole />
            </div>
          </section>
          <Lagging h={h} f={f} now={now} />
          <Parts parts={parts} f={f} now={now} />
        </>
      ) : (
        lagTone(catalogTone(h)) && <Lagging h={h} f="all" now={now} />
      )}
      <p className={s.back}>
        <IntentLink href="/infrastructure">Every host →</IntentLink> · <IntentLink href="/status">Status →</IntentLink>
      </p>
    </div>
  );
}
