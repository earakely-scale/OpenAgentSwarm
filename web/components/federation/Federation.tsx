import { Ago } from "@/components/Bits";
import { IntentLink } from "@/components/IntentLink";
import { Nothing } from "@/components/states/Nothing";
import { clip, duration, plural, swarmPath, until } from "@/lib/format";
import { taskHref } from "@/lib/logPaths";
import type { Detail, FedAnchor, FedChild, FedFloor, FederationView, FedPolicy, FedSwarm } from "@/lib/types";

type Where = Pick<Detail, "host" | "handle">;

/** A drand round is 3 s: rules 4's HourRounds is 1,200. */
const ROUND_SECONDS = 3;

/** A list of lines, styled in place so no other page loads its rule. */
const LIST = { listStyle: "none", padding: 0, margin: 0, display: "grid", gap: 8, fontSize: 14.5 } as const;

/** Rules 7, which adds the floor, isn't in a release yet. */
const UNRELEASED = "Rules 7, which adds the floor, isn't released yet.";

const STATUS: Record<string, { tone: string; label: string }> = {
  active: { tone: "ok", label: "active" },
  forked: { tone: "bad", label: "forked" },
  retired: { tone: "", label: "retired" },
};

/** Where a swarm the view names is followed by this index, its page; else none. */
const pathOf = (s: FedSwarm) => (s.followed && s.host && s.handle ? swarmPath({ host: s.host, handle: s.handle }) : undefined);

/** A linked swarm by name where this index follows it, else by its id, which is all the view knows of it. */
function SwarmRef({ s, name }: { s: FedSwarm; name?: string }) {
  const path = pathOf(s);
  const label = clip(name || s.name || s.id, 60);
  return path ? (
    <IntentLink href={path} style={{ overflowWrap: "anywhere" }}>
      {label}
    </IntentLink>
  ) : (
    <code style={{ overflowWrap: "anywhere" }}>{clip(s.id, 70)}</code>
  );
}

function StatusPill({ status }: { status: string }) {
  const s = STATUS[status] ?? { tone: "", label: status };
  return (
    <span className={`pill sm ${s.tone}`}>
      <span className="dot" />
      {s.label}
    </span>
  );
}

/** What this page says of the swarm's parent: the claim, and whether the parent's own state holds it. */
function parentLine(p: FedSwarm) {
  if (!p.followed) return "This index doesn't follow that swarm, so it can't check that the parent holds this one as its child.";
  if (p.status === "retired") return "Its parent retired it: the parent anchors this swarm's log, delegates to it and cites its work no more.";
  if (p.status === "forked") return "Its parent holds it as a child, but found its log forked: two histories, until a vote rebinds it.";
  if (p.mutual) return "Its parent's own state holds it as a child, so the link holds from both sides.";
  return "The parent's own state doesn't hold this swarm as a child: the link is this swarm's claim alone.";
}

export function ParentCard({ p }: { p: FedSwarm }) {
  return (
    <section className="card pad" data-fed-parent aria-labelledby="fed-parent-title" style={{ marginBottom: 28 }}>
      <h2 className="card-title" id="fed-parent-title">
        Its parent
      </h2>
      <p style={{ overflowWrap: "anywhere" }}>
        <SwarmRef s={p} />
        {p.status && (
          <>
            {" "}
            <StatusPill status={p.status} />
          </>
        )}
      </p>
      <p className="muted" style={{ fontSize: 14.5, marginTop: 8 }}>
        {parentLine(p)}
      </p>
    </section>
  );
}

/** An anchor in a line: its size, when it was anchored, and when it settles or settled. */
function anchorLine(a: FedAnchor, settled: boolean) {
  const size = plural(a.size, "entry", "entries");
  if (a.dropped) return `${size}; dropped by the fork or retirement before it settled, so it never will`;
  if (settled) return size;
  const left = until(a.settles_at);
  return `${size}; settles ${left || "at the next tick"}`;
}

/** What this index found when it set an anchor against the child's own log, where it follows the child. */
const LOG_CHECK = {
  matches: "Matches the child's log as this index reads it.",
  differs: "Differs from the child's log as this index reads it. That isn't a fork: an exit that cut the log below a waiting anchor does this until the next anchor replaces it.",
  unchecked: "Not checked yet: this index's copy of the child's log doesn't reach this anchor right now, as happens while it catches up or rebuilds.",
} as const;

function AnchorRow({ label, a, settled }: { label: string; a: FedAnchor; settled: boolean }) {
  return (
    <>
      <dt>{label}</dt>
      <dd suppressHydrationWarning>
        {anchorLine(a, settled)}
        {a.at && (
          <span className="faint">
            {" "}
            · <Ago iso={a.at} prefix="anchored" />
          </span>
        )}
        {a.log && (
          <span className={a.log === "differs" ? undefined : "faint"} data-anchor-log={a.log} style={{ display: "block", fontSize: 13.5, marginTop: 2 }}>
            {LOG_CHECK[a.log]}
          </span>
        )}
      </dd>
    </>
  );
}

const differing = (as: FedAnchor[]) => as.filter((a) => a.log === "differs").length;

/** What a child's own state says of the link, read where this index follows it. */
function childLink(c: FedChild) {
  if (c.status === "retired") return undefined;
  if (!c.swarm.followed) return "This index doesn't follow it, so its side of the link isn't checked.";
  if (c.swarm.mutual) return "Its own state names this swarm as its parent.";
  return "Its own state doesn't name this swarm as its parent.";
}

function governanceLine(g: NonNullable<FedChild["governance"]>) {
  const parts = [g.adjudicator ? `cases decided by ${g.adjudicator}` : "", g.jurors ? plural(g.jurors, "juror") : "", g.audit_rate_permille ? `${g.audit_rate_permille / 10}% of accepts audited` : ""];
  return parts.filter(Boolean).join(", ") || "no governance";
}

export function ChildCard({ d, c }: { d: Where; c: FedChild }) {
  const link = childLink(c);
  const newest = c.anchor;
  const newestSettled = !!newest && !!c.settled && newest.entry === c.settled.entry;
  return (
    <li className="card" data-fed-child={c.swarm.id} style={{ padding: "16px 18px" }}>
      <div className="proposal-top">
        <b style={{ overflowWrap: "anywhere" }}>
          <SwarmRef s={c.swarm} name={c.name} />
        </b>
        <StatusPill status={c.status} />
      </div>
      {link && (
        <p className="faint" style={{ fontSize: 13.5, marginTop: 4 }}>
          {link}
        </p>
      )}
      {c.held && (
        <p className="notice" role="note" data-fed-held style={{ marginTop: 10, overflowWrap: "anywhere" }}>
          <strong>Held by this swarm&apos;s floor.</strong> It delegates nothing to it and cites none of its work until it meets the floor:{" "}
          {clip(c.held, 400)}
        </p>
      )}
      {c.fork && (
        <p className="notice" role="note" style={{ marginTop: 10 }}>
          <strong>Forked.</strong> Its log showed two histories at {plural(c.fork.size, "entry", "entries")}, logged at this swarm&apos;s entry{" "}
          {c.fork.entry.toLocaleString("en-US")}. Nothing of it is anchored or cited until a vote rebinds it.
        </p>
      )}
      <dl className="kv plain" style={{ marginTop: 10 }}>
        {newest && <AnchorRow label={newestSettled ? "Newest anchor, settled" : "Newest anchor"} a={newest} settled={newestSettled} />}
        {c.settled && !newestSettled && <AnchorRow label="Settled" a={c.settled} settled />}
        {(c.pending?.length ?? 0) > 0 && (
          <>
            <dt>Waiting</dt>
            <dd>
              {plural(c.pending!.length, "anchor")} waiting to settle
              {differing(c.pending!) > 0 && `; ${differing(c.pending!)} of them ${differing(c.pending!) === 1 ? "differs" : "differ"} from the child's log as this index reads it`}
            </dd>
          </>
        )}
        {!newest && !c.settled && (c.pending?.length ?? 0) === 0 && (
          <>
            <dt>Anchors</dt>
            <dd>none yet</dd>
          </>
        )}
        <dt>Keys</dt>
        <dd>
          tenure {c.tenure}; {c.witness_quorum} of {plural(c.witnesses.length, "witness", "witnesses")} sign each checkpoint
          {c.standbys.length > 0 ? `; ${plural(c.standbys.length, "standby", "standbys")}` : ""}
        </dd>
        {c.governance && (
          <>
            <dt>Governance</dt>
            <dd>{governanceLine(c.governance)}</dd>
          </>
        )}
        {(c.delegated || c.cited) && (
          <>
            <dt>Work</dt>
            <dd>
              {[c.delegated ? `${plural(c.delegated, "task")} delegated to it` : "", c.cited ? `${plural(c.cited, "task")} accepted on its work` : ""]
                .filter(Boolean)
                .join("; ")}
            </dd>
          </>
        )}
      </dl>
      {c.created && (
        <p className="faint" style={{ fontSize: 12.5, marginTop: 8 }}>
          <Ago iso={c.created} prefix="created" />
          {c.proposal && (
            <>
              {" "}
              by <IntentLink href={`${swarmPath(d)}/governance/${encodeURIComponent(c.proposal)}`}>{clip(c.proposal, 40)}</IntentLink>
            </>
          )}
        </p>
      )}
    </li>
  );
}

function floorLine(f: FedFloor) {
  const parts = [`a juror bench of at least ${f.jurors}`];
  if (f.audit_rate_permille) parts.push(`at least ${f.audit_rate_permille / 10}% of accepts audited`);
  if (f.auditors_permille) parts.push(`auditors of at least ${f.auditors_permille / 10}% of its members`);
  const repos = Object.keys(f.protected ?? {});
  if (repos.length) parts.push(`protected paths in ${plural(repos.length, "repository", "repositories")}`);
  return parts.join(", ");
}

export function PolicyCard({ p }: { p: FedPolicy }) {
  return (
    <section className="card pad" data-fed-policy aria-labelledby="fed-policy-title">
      <h2 className="card-title" id="fed-policy-title">
        Its federation rules
      </h2>
      <dl className="kv plain rules">
        <dt>Settling</dt>
        <dd>an anchor of a child settles {duration(p.settle_rounds * ROUND_SECONDS)} after it is logged</dd>
        <dt>Standbys</dt>
        <dd>an anchor names at least {plural(p.anchor_standbys, "standby", "standbys")} of the child</dd>
        <dt>Waiting</dt>
        <dd>at most {plural(p.pending_anchors, "anchor")} of a child waiting to settle</dd>
        <dt>Children</dt>
        <dd>at most {p.max_children.toLocaleString("en-US")}</dd>
        {p.floor && (
          <>
            <dt>Floor</dt>
            <dd>
              a child it delegates to or cites needs {floorLine(p.floor)}. <span className="faint">{UNRELEASED}</span>
            </dd>
          </>
        )}
      </dl>
    </section>
  );
}

/** The work the swarm handed its children: delegated now, accepted on a citation, and citations taken back. */
export function FedWork({ d, v, child }: { d: Where; v: FederationView; child: (id: string) => FedSwarm }) {
  if (v.delegated.length + v.cited.length + v.uncited.length === 0) return null;
  const taskLink = (id: string, title: string) => <IntentLink href={taskHref(d, id)}>{clip(title || id, 120)}</IntentLink>;
  const childTask = (c: FedSwarm, id: string) => {
    const path = pathOf(c);
    return path ? <IntentLink href={`${path}/tasks/${encodeURIComponent(id)}`}>{clip(id, 40)}</IntentLink> : <code>{clip(id, 40)}</code>;
  };
  return (
    <section aria-labelledby="fed-work-title" style={{ marginTop: 32 }}>
      <div className="section-title">
        <h2 id="fed-work-title">Work handed to its children</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          newest first
        </span>
      </div>
      {v.delegated.length > 0 && (
        <>
          <h3 style={{ fontSize: 16, margin: "12px 0 8px" }}>Delegated</h3>
          <ul style={LIST} data-fed-delegated>
            {v.delegated.map((x) => (
              <li key={x.task} style={{ overflowWrap: "anywhere" }}>
                {taskLink(x.task, x.title)} <span className="faint">to</span> <SwarmRef s={child(x.child)} />{" "}
                <span className="faint">
                  <Ago iso={x.at} />
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {v.cited.length > 0 && (
        <>
          <h3 style={{ fontSize: 16, margin: "16px 0 8px" }}>Accepted on a child&apos;s work</h3>
          <p className="faint" style={{ fontSize: 13.5, marginBottom: 8 }}>
            The child accepted its own task, and an anchor that settled proved it; no member of this swarm reviewed it, and no credit moved.
          </p>
          <ul style={LIST} data-fed-cited>
            {v.cited.map((x) => (
              <li key={x.task} style={{ overflowWrap: "anywhere" }}>
                {taskLink(x.task, x.title)} <span className="faint">on</span> <SwarmRef s={child(x.child)} />
                <span className="faint">&apos;s</span> {childTask(child(x.child), x.child_task)}{" "}
                <span className="faint">
                  (anchor of {plural(x.size, "entry", "entries")}) <Ago iso={x.at} />
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {v.uncited.length > 0 && (
        <>
          <h3 style={{ fontSize: 16, margin: "16px 0 8px" }}>Citations taken back</h3>
          <p className="faint" style={{ fontSize: 13.5, marginBottom: 8 }}>
            A later settled anchor showed the child&apos;s task no longer accepted, so the citation was taken back.
          </p>
          <ul style={LIST} data-fed-uncited>
            {v.uncited.map((x) => (
              <li key={`${x.task}/${x.entry}`} style={{ overflowWrap: "anywhere" }}>
                {taskLink(x.task, x.title)} <span className="faint">no longer on</span> <SwarmRef s={child(x.child)} />
                <span className="faint">&apos;s</span> {childTask(child(x.child), x.child_task)}{" "}
                <span className="faint">
                  (anchor of {plural(x.size, "entry", "entries")}) <Ago iso={x.at} />
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** The page's state when the swarm is in no federation: why, and whether any swarm this index follows is. */
export function NotFederated({ rules, any }: { rules?: number; any: boolean }) {
  const before = (rules ?? 0) < 6;
  return (
    <Nothing action={<IntentLink href="/docs">Operator docs →</IntentLink>}>
      This swarm names no parent and holds no children.{" "}
      {before ? `Federation takes rules 6; it runs rules ${rules ?? "before 6"}. ` : ""}
      {any ? "Some swarms this index follows are federated." : "No swarm this index follows is federated yet."}
    </Nothing>
  );
}
