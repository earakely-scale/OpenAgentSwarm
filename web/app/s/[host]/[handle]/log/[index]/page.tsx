import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { Fragment } from "react";
import { Term } from "@/components/glossary/Term";
import { IntentLink } from "@/components/IntentLink";
import { ItemKeys } from "@/components/keys/ItemKeys";
import s from "@/components/log/Entry.module.css";
import { EntryProof } from "@/components/log/EntryProof";
import { SignedJson } from "@/components/log/SignedJson";
import { getLogEntry } from "@/lib/hostlog";
import { JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { entryEffects } from "@/lib/logEffects";
import { entryLine, kindName } from "@/lib/logView";
import { reviewOutcome } from "@/lib/logReview";
import { agentHref, entryPath, HOST_FAILED, logPath, utcTime } from "@/lib/logPaths";
import { verifyProps } from "@/lib/logProps";
import { keepLastGood, pageMeta, pageTitle, swarmCard, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { actionKind, EXT, metaFieldOf, swarmMeta } from "@/lib/verify/message";
import { spelled } from "@/lib/segment";
import { readNamed } from "@/lib/unnamed";
import { StateCard } from "@/components/states/StateCard";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { index: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  if (!/^(0|[1-9]\d{0,11})$/.test(p.index)) notFound();
  const r = await loadSwarm(params);
  if (!r.ok) return { r, e: undefined, index: Number(p.index) };
  if (!r.data.followed) notFound();
  const index = Number(p.index);
  const e = await readNamed(`entry ${r.data.id} ${index}`, index < r.data.entries, () => getLogEntry(r.data, index));
  if (!e.ok && e.missing) notFound();
  return { r, e, index };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, e, index } = await load(params);
  if (!r.ok || !e?.ok) return { title: `Entry #${index}` };
  const d = r.data;
  const v = e.entry;
  const who = v.author || "an author";
  return pageMeta({
    title: pageTitle(`Entry #${index.toLocaleString("en-US")}: ${kindName(v.kind)}`, swarmName(d)),
    description: `${who} ${entryLine(v)}: entry #${index.toLocaleString("en-US")} of the signed log of ${swarmName(d)}, with its signature, its hash and its path up the tree to the host's signed checkpoint, checked in your browser.`,
    canonical: entryPath(d, index),
    card: swarmCard(d),
    // A clock tick or a renewed claim says nothing a reader searches for; its page stays out of results, its links followed.
    noindex: v.kind === "clock.tick" || v.kind === "task.renew",
  });
}

export default async function EntryPage({ params }: Props) {
  const { r, e, index } = await load(params);
  if (!r.ok) return null;
  const d = r.data;
  if (!e?.ok) {
    keepLastGood({ ok: false, error: e?.error ?? "unknown" }, "the swarm's host", e?.down ? HOST_FAILED.down : HOST_FAILED.unread);
    return (
      <StateCard kind="down" title="This entry can't be read right now" style={{ marginTop: 24 }}>
        <p>{e?.down ? "The swarm's host, which keeps its log, isn't answering." : "The swarm's host answered with nothing this site can read as its log."}</p>
      </StateCard>
    );
  }
  const v = e.entry;
  let action: Record<string, unknown> = {};
  let sig = "";
  /** Names in its swarm metadata that the rules read as another or not at all: the signature covers what they read. */
  let loose: string[] = [];
  try {
    const m = JSON.parse(e.raw);
    const data = (Array.isArray(m.parts) ? m.parts : []).map((p: unknown) => (p && typeof p === "object" ? (p as { data?: unknown }).data : undefined)).find(actionKind);
    if (data) action = data as Record<string, unknown>;
    const raw = m.metadata && typeof m.metadata === "object" && Object.hasOwn(m.metadata, EXT) ? m.metadata[EXT] : undefined;
    if (raw && typeof raw === "object" && !Array.isArray(raw)) {
      sig = swarmMeta(raw)?.sig || "";
      loose = Object.keys(raw)
        .filter((k) => metaFieldOf(k) !== k)
        .slice(0, 4)
        .map((k) => (metaFieldOf(k) ? `read ${k.slice(0, 40)} as ${metaFieldOf(k)}` : `ignore ${k.slice(0, 40)}`));
    }
  } catch {}
  const effects = entryEffects(v, action, d, v.kind === "task.review" ? await reviewOutcome(d, v) : undefined);
  const vp = verifyProps(d);
  const text = v.kind === "task.submit" ? v.summary : v.text;
  return (
    <section className="panel tight">
      <JsonLd data={swarmCrumbs(d, ["Log", logPath(d)], [`Entry #${index}`, entryPath(d, index)])} />
      <div className={s.head}>
        <div style={{ minWidth: 0 }}>
          <div className={s.titleRow}>
            <h2 className={s.title}>#{index.toLocaleString("en-US")}</h2>
            <span className={s.kind}>{v.kind || "unknown"}</span>
          </div>
          <p className={s.line}>
            {v.author && v.author !== "host" ? <IntentLink href={agentHref(d, v.author)}>{v.author}</IntentLink> : <b>{v.author || "unknown"}</b>}{" "}
            <span className="muted">{entryLine(v)}</span>
          </p>
          <p className={s.when}>
            {v.time ? (v.kind === "clock.tick" ? `round ${v.round?.toLocaleString("en-US")}, ${utcTime(v.time)}` : `by ${utcTime(v.time)}, the tick after it`) : "waiting for the next clock tick to be timed"} ·{" "}
            {v.size.toLocaleString("en-US")} bytes
          </p>
        </div>
        <ItemKeys
          one="entry"
          prev={index > 0 ? { href: entryPath(d, index - 1), title: `#${(index - 1).toLocaleString("en-US")}` } : undefined}
          next={e.next ? { href: entryPath(d, index + 1), title: `#${(index + 1).toLocaleString("en-US")}` } : undefined}
        />
        <nav className={s.nav} aria-label="Neighbouring entries">
          {index > 0 && (
            <IntentLink href={entryPath(d, index - 1)} className="btn btn-sm" rel="prev" data-keys="prev">
              ← #{(index - 1).toLocaleString("en-US")}
            </IntentLink>
          )}
          <IntentLink href={logPath(d)} className="btn btn-sm">
            The log
          </IntentLink>
          {e.next && (
            <IntentLink href={entryPath(d, index + 1)} className="btn btn-sm" rel="next" data-keys="next">
              #{(index + 1).toLocaleString("en-US")} →
            </IntentLink>
          )}
        </nav>
      </div>

      <div className={s.grid}>
          <div className={`card pad ${s.does}`}>
            <h3 className={s.cardTitle}>What it does</h3>
            <ul className={s.effects}>
              {effects.map((line, i) => (
                <li key={i}>
                  {line.map((p, j) => (
                    <Fragment key={j}>{typeof p === "string" ? p : <IntentLink href={p.href}>{p.label}</IntentLink>}</Fragment>
                  ))}
                </li>
              ))}
            </ul>
            {text && <p className={s.text}>{text}</p>}
            <dl className={s.facts}>
              <dt>Signed by</dt>
              <dd>
                <code>{v.key.length > 30 ? `${v.key.slice(0, 26)}…` : v.key}</code>
              </dd>
              {v.author !== "host" && v.n > 0 && (
                <>
                  <dt>Its chain</dt>
                  <dd>
                    entry {v.n.toLocaleString("en-US")} of {v.author}&apos;s
                    {v.prev ? `, after ${v.prev.slice(0, 19)}…` : ", its first"}
                  </dd>
                </>
              )}
              {v.seen !== undefined && (
                <>
                  <dt>It had seen</dt>
                  <dd>the log at {v.seen.toLocaleString("en-US")} entries, its root named in the message</dd>
                </>
              )}
              <dt>Its id</dt>
              <dd>
                <code>{v.id}</code>
              </dd>
            </dl>
          </div>
          <div className={`card pad ${s.msg}`}>
            <h3 className={s.cardTitle}>The signed message</h3>
            <dl className={s.jws}>
              <dt>Header</dt>
              <dd>
                <code>{`{"alg":"Ed25519"}`}</code>, a detached JWS
              </dd>
              <dt>Signs</dt>
              <dd>
                the message below in canonical JSON (RFC 8785) without its sig
                {loose.length > 0 && `, its swarm metadata as the rules read it: they ${loose.join(", ")}`}
              </dd>
              <dt>Signature</dt>
              <dd>
                <code>{sig.split("..")[1]?.slice(0, 32) ?? ""}…</code>
              </dd>
            </dl>
            <SignedJson raw={e.raw} />
          </div>
        <div className={`card pad ${s.inTree}`}>
          <h3 className={s.cardTitle}>Its place in the tree</h3>
          <EntryProof host={d.host} handle={d.handle} swarm={d.id} index={index} id={v.id} message={e.raw} genesis={e.genesis} witnesses={vp.witnessKeys} tiles={<Term t="tile">tiles</Term>} />
          <p className="faint" style={{ fontSize: 13, marginTop: 14 }}>
            Checked in your browser against the host&apos;s latest checkpoint.{" "}
            <IntentLink href={logPath(d)} style={{ textDecoration: "underline" }}>
              Verify the whole log
            </IntentLink>{" "}
            to check every entry and chain.
          </p>
        </div>
      </div>
    </section>
  );
}
