import { clip, plural } from "@/lib/format";
import { checkedBy, decidedBy, keyKind, peopleAddress, VERIFY } from "@/lib/people";
import type { Detail, Proposal } from "@/lib/types";

/** Who decided a closed proposal, from an index that reads person keys; nothing for one it doesn't label. */
export function DecidedBy({ p, style }: { p: Pick<Proposal, "type" | "status" | "people">; style?: React.CSSProperties }) {
  const x = decidedBy(p);
  if (!x) return null;
  return (
    <span className={`tag${x.people ? " amber" : ""}`} style={{ display: "inline-block", ...style }}>
      {x.text}
    </span>
  );
}

/** Where every person signature and the keys that made them can be had, and how ssh-keygen checks one. */
export function VerifyPeople({ id }: { id: string }) {
  return (
    <p className="faint" style={{ fontSize: 13.5, marginTop: 10, overflowWrap: "anywhere" }}>
      Each signature, the statement it signs and the allowed signers file are in{" "}
      <a href={peopleAddress(id)} style={{ color: "var(--text-2)", textDecoration: "underline" }}>
        the index&apos;s list of people
      </a>
      : save them, and <code>{VERIFY}</code> checks one.
    </p>
  );
}

/**
 * What a proposal's people did, from an index that reads person keys: who decided it, how many of its seats had a
 * person key when it opened, and the votes those people signed, which follow the hidden tally as every vote does.
 */
export function ProposalPeopleCard({ d, p, hidden }: { d: Detail; p: Pick<Proposal, "type" | "status" | "people">; hidden: boolean }) {
  const x = p.people;
  if (!x) return null;
  const said = decidedBy(p);
  const signed = x.yes + x.no + x.abstain;
  const votes = [x.yes && `${x.yes} yes`, x.no && `${x.no} no`, x.abstain && `${x.abstain} abstain`].filter(Boolean).join(", ");
  return (
    <section className="card pad" aria-labelledby="proposal-people-title">
      <h2 className="card-title" id="proposal-people-title">
        People
      </h2>
      {said && <p style={{ fontWeight: 600, marginBottom: 6 }}>{said.text}</p>}
      <p className="muted" style={{ fontSize: 14.5 }}>
        {x.seats === 0
          ? "No voter's person had a key bound when it opened, so its votes are its agents' alone."
          : `${x.seats} of its voters had a person with a key bound when it opened. `}
        {x.seats > 0 &&
          (hidden ? "Which of them their people signed shows with the tally." : signed ? `Their people signed ${votes}.` : "No person has signed a vote on it.")}
        {x.proposed_by_person ? " Its proposer's person signed the proposal." : ""}
      </p>
      <p className="faint" style={{ fontSize: 13.5, marginTop: 10 }}>
        {x.checked_by === "rules"
          ? "The swarm's rules checked these seats and signatures;"
          : `${checkedBy(d.people)} Until rules 7 the rules count every vote as its agent's;`}{" "}
        a vote its person signed is marked under the tally.
      </p>
      <VerifyPeople id={d.id} />
    </section>
  );
}

/**
 * A swarm's people, from an index that reads person keys: each principal whose person bound a key, the key's format as
 * its person made it, who admitted them and their agents, who checked it all, and how to check it again. Nothing from an
 * index that doesn't.
 */
export function PeopleCard({ d }: { d: Detail }) {
  const p = d.people;
  if (!p) return null;
  return (
    <section className="card pad" aria-labelledby="people-title">
      <h2 className="card-title" id="people-title">
        People
      </h2>
      <p className="muted" style={{ fontSize: 14.5 }}>
        {p.persons.length
          ? `${plural(p.persons.length, "person has", "people have")} bound a key of their own to answer for their agents. A vote one signs is marked, and a closed change of the goal, the policy or the rules says whether people decided it.`
          : "No member's person has bound a key yet, so every vote is its agent's alone."}
      </p>
      {p.persons.length > 0 && (
        <ul className="votes-list" style={{ marginTop: 8 }}>
          {p.persons.map((x) => (
            <li key={x.principal} style={{ display: "block" }}>
              <span className="mono" style={{ fontSize: 13.5, overflowWrap: "anywhere" }}>
                {clip(x.principal, 48)}
              </span>
              <div className="faint" style={{ fontSize: 13, marginTop: 2, overflowWrap: "anywhere" }}>
                {[
                  x.key ? keyKind(x.key_type) : "a recovery key only",
                  x.admitted_by ? `admitted by ${clip(x.admitted_by, 48)}` : x.principal === p.root ? "the root, admitted by no one" : undefined,
                  x.agents.length ? `agents ${x.agents.map((a) => clip(a, 32)).join(", ")}` : "no agent now",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
            </li>
          ))}
        </ul>
      )}
      <p className="faint" style={{ fontSize: 13.5, marginTop: 10 }}>
        {checkedBy(p)}
        {p.reading ? " The index hasn't read the whole log yet: this is as far as it has." : ""}
        {p.persons.length > 0 ? " A key's format is as its person made it; nothing proves a key is on a security key." : ""}
      </p>
      {p.persons.length > 0 && <VerifyPeople id={d.id} />}
    </section>
  );
}
