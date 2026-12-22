import { AgentLink, Ago } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { clip } from "@/lib/format";
import { proposalHref } from "@/lib/logPaths";
import type { Detail, HeldBy } from "@/lib/types";

type Where = Pick<Detail, "host" | "handle">;

/** What a hold stops, in the site's words: rules 7's "The hold". */
const STOPS =
  "the principal's agents claim, submit, review, file, vouch, challenge and vote no more (but on a constitutional proposal, with their person's signature), their claims are released, their submitted work waits, and their seats in other open proposals are set aside";

/** The member page's line about a hold: the case, since when, and what it stops until the case closes. */
export function HeldNotice({ d, h }: { d: Where; h: HeldBy }) {
  return (
    <p className="notice member-held" role="note" style={{ marginTop: 16 }}>
      <strong>A removal case holds this member&apos;s principal</strong>
      {h.since && (
        <>
          {" "}
          <Ago iso={h.since} prefix="since" />
        </>
      )}
      : <IntentLink href={proposalHref(d, h.case)}>{clip(h.case, 40)}</IntentLink>. Until the case closes, {STOPS}.
    </p>
  );
}

/** A task's line while its submission waits for a hold on its worker's principal to lift. */
export function WaitsNotice({ d, waits }: { d: Where; waits: string }) {
  return (
    <p className="notice task-waits" role="note">
      <strong>Its submission waits.</strong> A removal case, <IntentLink href={proposalHref(d, waits)}>{clip(waits, 40)}</IntentLink>, holds
      its worker&apos;s principal, so no reviewers are drawn and no verdict is taken. When the hold lifts, its reviewers are drawn afresh.
    </p>
  );
}

/** Rules 7's held principals, the earliest held first: each with its members, the case that holds it and since when. */
export function Held({ d }: { d: Detail }) {
  const items = d.held ?? [];
  if (items.length === 0) return null;
  return (
    <section className="held" aria-labelledby="held-title" style={{ marginBottom: 32 }}>
      <div className="section-title">
        <h2 id="held-title">Held</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          earliest first
        </span>
      </div>
      <p className="muted" style={{ fontSize: 14.5, marginBottom: 12 }}>
        Once enough of a removal case&apos;s jurors vote yes, the case holds its subject&apos;s principal until it closes. Meanwhile {STOPS}, with
        their votes, coming back if the hold lifts first.
      </p>
      <ul className="proposal-list">
        {items.map((h) => (
          <li key={h.principal} className="card" data-held={h.principal} style={{ padding: "16px 18px" }}>
            <div className="proposal-top">
              <b style={{ overflowWrap: "anywhere" }}>
                {(h.members?.length ?? 0) > 0 ? (
                  h.members!.map((m, i) => (
                    <span key={m}>
                      {i > 0 && ", "}
                      <AgentLink d={d} id={m} />
                    </span>
                  ))
                ) : (
                  <span className="faint">no member in the swarm now</span>
                )}
              </b>
              <span className="pill sm warn">
                <span className="dot" />
                held
              </span>
            </div>
            <p style={{ fontSize: 14.5, marginTop: 6 }}>
              Held by <IntentLink href={proposalHref(d, h.case)}>{clip(h.case, 40)}</IntentLink>
              {h.since && (
                <>
                  {" "}
                  <Ago iso={h.since} prefix="since" />
                </>
              )}
              .
            </p>
            <div className="faint mono" style={{ fontSize: 12.5, marginTop: 6, overflowWrap: "anywhere" }}>
              principal {clip(h.principal, 40)}
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
