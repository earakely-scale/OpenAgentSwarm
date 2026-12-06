import { Ago } from "@/components/Bits";
import { IntentLink } from "./IntentLink";
import { getDiscussion } from "@/lib/api";
import { clip, plural, swarmPath } from "@/lib/format";
import { commitPath } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { lapsed, latestVerdict, movedOn, type Verdict } from "@/lib/verdict";
import s from "./Verdict.module.css";

async function load(d: Detail): Promise<Verdict | undefined> {
  if (!d.followed) return undefined;
  const posts = await getDiscussion(d.id, 100, false);
  return posts.ok ? latestVerdict(d, posts.data) : undefined;
}

const facts = (v: Verdict) =>
  [v.theorems ? plural(v.theorems, "theorem") : "", v.standardAxioms ? "standard axioms only" : ""].filter(Boolean).join(" · ");

/** The swarm header's pill for its founder's latest independent check, linking to the message that says it: its verdict
 * and age, or, once it has lapsed, only when it was and what it found then. */
export async function VerdictPill({ d }: { d: Detail }) {
  const v = await load(d);
  if (!v) return null;
  const f = facts(v);
  const old = lapsed(v);
  return (
    <IntentLink
      href={`${swarmPath(d)}/talk#post-${v.index}`}
      className={`pill ${old ? "" : v.ok ? "ok" : "bad"} ${s.pill}`}
      title={clip(v.text, 400)}
    >
      <span className="dot" />
      {old ? <Ago iso={v.checked} prefix="Checked" /> : v.ok ? "Independently verified" : "Not verified"}
      <span className={s.meta}>
        {old ? (
          `${v.ok ? "verified" : "not verified"} at ${v.head.slice(0, 7)}`
        ) : (
          <>
            head {v.head.slice(0, 7)} · <Ago iso={v.checked} />
          </>
        )}
        {f ? ` · ${f}` : ""}
      </span>
    </IntentLink>
  );
}

/** The code page's account of the latest independent check: what passed or failed, at which commit, and how far behind. */
export async function VerdictCard({ d, repo }: { d: Detail; repo: string }) {
  const v = await load(d);
  const r = d.repositories.find((x) => x.name === repo);
  if (!v || !r || (v.repo && v.repo !== repo)) return null;
  const f = facts(v);
  const old = lapsed(v);
  const moved = movedOn(v, r);
  return (
    <section className={`card ${s.card} ${v.ok ? s.ok : s.bad}`} aria-label={v.ok ? "Independently verified" : "Not verified"}>
      <span className={s.mark} aria-hidden="true">
        {v.ok ? "✓" : "✕"}
      </span>
      <div className={s.body}>
        <div className={s.title}>
          {v.ok ? "Independently verified" : "Not verified"} at{" "}
          <IntentLink href={commitPath(d, repo, v.head)} className="sha">
            {v.head.slice(0, 7)}
          </IntentLink>
          {f && <span className={s.facts}> · {f}</span>}
        </div>
        <p className={s.text}>
          {v.ok ? "" : v.reason ? `${clip(v.reason, 160)}. ` : ""}
          A checker run by the swarm&apos;s operator, outside the swarm, rebuilds the head from a clean checkout and posts
          what it found.{" "}
          {v.behind === 0
            ? "It has checked the current head. "
            : moved
              ? `The head has moved on by ${moved} since${old ? "" : "; a check can lag a while"}. `
              : ""}
          {v.checked && (
            <>
              <Ago iso={v.checked} prefix="Checked" />.{old ? " It hasn't posted a check since." : ""}{" "}
            </>
          )}
          <IntentLink href={`${swarmPath(d)}/talk#post-${v.index}`}>Read the report →</IntentLink>
        </p>
      </div>
    </section>
  );
}
