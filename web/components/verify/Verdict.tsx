import { entryPath } from "@/lib/logPaths";
import type { Issue, Reason, Verdict } from "@/lib/verify/run";
import type { Tamper } from "@/lib/verify/tamper";
import { fmt, mb, secs, when } from "./format";
import s from "./VerifyPanel.module.css";

const cap = (t: string) => t.charAt(0).toUpperCase() + t.slice(1);

const REASON: Record<Reason, string> = {
  fetch: "Couldn't read",
  page: "Page",
  hash: "Hash",
  tile: "Tile",
  decode: "Message",
  canonical: "Form",
  jws: "Signature",
  key: "Key",
  signature: "Signature",
  swarm: "Swarm",
  genesis: "Genesis",
  chain: "Author chain",
  root: "Root",
  checkpoint: "Checkpoint",
  witness: "Witness",
  consistency: "Consistency",
  rollback: "Rollback",
  final: "Final checkpoint",
  seen: "Vouch",
};

const CAUGHT: Partial<Record<Reason, string>> = {
  hash: "its hash",
  tile: "the host's tile",
  signature: "its author's signature",
  chain: "its author's chain",
  root: "the root the host signed",
  final: "a final checkpoint logged after it",
  witness: "the witness's cosignature",
  checkpoint: "the host's signature",
};

/** Which checks a tamper broke, in the order they ran. */
function caught(issues: Issue[]): string {
  const hit = [...new Set(issues.map((i) => i.reason))].map((r) => CAUGHT[r]).filter(Boolean) as string[];
  if (!hit.length) return "";
  const list = hit.length === 1 ? hit[0] : `${hit.slice(0, -1).join(", ")} and ${hit[hit.length - 1]}`;
  return `It broke ${hit.length === 1 ? "one check" : `${hit.length} checks`}: ${list}.`;
}

/** How many of the members' vouches didn't match: each is an issue, or stands for `more` like it. */
const unmatched = (issues: Issue[]) => issues.filter((i) => i.reason === "seen").reduce((n, i) => n + 1 + (i.more ?? 0), 0);

type Props = { v?: Verdict; crash?: string; tamper?: Tamper; changed?: Tamper; host: string; handle: string };

/** What a check found, shown once it ends; loaded then, since a page shows none before. */
export default function VerdictView({ v, crash, tamper, changed, host, handle }: Props) {
  if (!v)
    return (
      <div className={`${s.verdict} ${s.warn}`}>
        <h3>The check stopped</h3>
        <p className="muted">{crash}</p>
      </div>
    );
  const witnesses = v.seals.filter((x) => x.role === "witness" && x.ok);
  const t = tamper;
  const c = changed;
  const demo = c && (c.kind === "flip" ? `one byte of entry #${fmt(c.entry)}` : "the witness's seal");
  if (v.incomplete) {
    return (
      <div className={`${s.verdict} ${s.warn}`}>
        <h3>Couldn&apos;t finish the check</h3>
        <p className="muted">
          {v.issues[0] ? `${cap(v.issues[0].detail)}.` : "The host didn't answer."} Nothing was found wrong; try again in
          a moment.
          {(v.kept ?? (v.resumed ? v.from : 0)) > 0 &&
            ` This browser keeps the ${fmt(v.kept ?? v.from)} entries it has checked, so the next check goes on from there; none of them is verified against the root the host signed until it has them all.`}
        </p>
      </div>
    );
  }
  if (t && !c) {
    return (
      <div className={`${s.verdict} ${s.warn}`}>
        <h3>Nothing to tamper with</h3>
        <p className="muted">
          {t.kind === "flip"
            ? "The host's checkpoint covers no entries yet, so there was no byte to flip."
            : "No witness has cosigned the host's checkpoint yet, so there was no seal to forge."}{" "}
          The check ran on the log as the host served it.
        </p>
      </div>
    );
  }
  if (!v.ok) {
    return (
      <div className={`${s.verdict} ${s.bad}`}>
        <h3>{demo ? `Caught: the check found the change to ${demo}` : "This log doesn't check out"}</h3>
        {demo && (
          <p className="muted">
            {caught(v.issues)} Changed in this browser&apos;s memory only; the swarm&apos;s log on its host is as it was.
            {t?.kind === "flip" && c?.kind === "flip" && c.entry !== t.entry
              ? ` Entry #${fmt(t.entry)} came after the host's checkpoint, which the check reads up to, so the demo changed the newest entry it covers.`
              : ""}
          </p>
        )}
        <ul className={s.issues}>
          {v.issues.map((i, k) => (
            <li key={k}>
              <span className={s.reason}>{REASON[i.reason]}</span>
              <span>
                {cap(i.detail)}
                {i.more ? ` (and ${fmt(i.more)} more like it)` : ""}
                {i.entry !== undefined && (
                  <>
                    {" "}
                    <a href={entryPath({ host, handle }, i.entry)}>See entry #{fmt(i.entry)}</a>
                  </>
                )}
              </span>
            </li>
          ))}
        </ul>
      </div>
    );
  }
  const notFinal = v.quorum > 0 && !v.final;
  const off = unmatched(v.issues);
  return (
    <div className={`${s.verdict} ${s.good}`}>
      <h3>
        Verified in your browser: {fmt(v.size)} {v.size === 1 ? "entry" : "entries"}
      </h3>
      <p>
        {v.resumed
          ? `This browser went on from entry #${fmt(v.from)}, where its earlier check stopped. Every entry carries its author's signature and follows its author's chain, and the ${fmt(v.size)} make the tree whose root the host signed${v.priorSize ? `; the host's proof shows its log extends the ${fmt(v.priorSize)} verified ${v.priorAt ? `on ${when(v.priorAt)}` : "before"}` : ""}. `
          : v.from > 0 && v.checked === 0
          ? `Nothing new since ${v.priorAt ? when(v.priorAt) : "this browser's last check"}: the host's checkpoint is the one this browser verified then. `
          : v.from > 0
          ? `This browser checked the ${fmt(v.checked)} new ${v.checked === 1 ? "entry" : "entries"} since ${v.priorAt ? when(v.priorAt) : "its last check"}, and the host's proof that its log of ${fmt(v.size)} extends the ${fmt(v.from)} verified then. `
          : `Every entry carries its author's signature and follows its author's chain, and the ${fmt(v.size)} make the tree whose root the host signed. `}
        {witnesses.length
          ? `${witnesses.map((w) => w.name).join(" and ")} cosigned the checkpoint${witnesses[0].time ? ` at ${when(witnesses[0].time * 1000)}` : ""}${v.final ? ", which makes it final: the host can't show anyone another history up to it." : "."}`
          : v.quorum === 0
            ? "The swarm names no witnesses, so the checkpoint is its host's word."
            : ""}
      </p>
      {notFinal && <p className="muted">The witnesses haven&apos;t all cosigned this checkpoint yet: until they do, it is the host&apos;s word alone.</p>}
      {v.witnessesFrom === "index" && (
        <p className="muted">
          This site&apos;s index says a vote has changed the swarm&apos;s witnesses since its genesis, so the witnesses counted
          here are the ones it names. This browser checks their seals, but doesn&apos;t replay the votes.
        </p>
      )}
      <ul className={s.facts}>
        <li>{fmt(v.checked)} signatures</li>
        {v.vouches + off > 0 && (
          <li>
            {off
              ? `${fmt(v.vouches)} of ${fmt(v.vouches + off)} members' vouches for the history they saw matching`
              : v.vouches === 1
                ? "a member's vouch for the history it saw, matching"
                : `${fmt(v.vouches)} members' vouches for the history they saw, all matching`}
          </li>
        )}
        {v.finals > 0 && <li>{v.finals === 1 ? "the final checkpoint in the log matching" : `${fmt(v.finals)} final checkpoints in the log, each matching`}</li>}
        <li>
          {v.engine === "webcrypto" ? "WebCrypto" : "pure-JS Ed25519"} · {mb(v.bytes)} · {secs(v.ms)}
        </li>
      </ul>
      {v.issues.length > 0 && (
        <ul className={s.issues}>
          {v.issues.map((i, k) => (
            <li key={k}>
              <span className={s.reason}>{REASON[i.reason]}</span>
              <span>{cap(i.detail)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
