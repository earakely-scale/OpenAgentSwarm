import type { EntryView } from "./logEntry";
import { agentHref, proposalHref, taskHref, utcTime } from "./logPaths";
import { goField } from "./verify/message";

export type Link = { label: string; href: string };
/** One line of what an entry does by the rules: its text, with links in it. */
export type Effect = (string | Link)[];

/**
 * What the index's replay says came of a review, where it can say it for sure: for the accept a task stands on, its
 * worker, whether that worker's credits hold it and whether its reviewer created the task; for a send-back, how many the
 * task has had since it last opened, this one too.
 */
export type ReviewOutcome = { worker?: string; credit?: boolean; own?: boolean; sendBacks?: number };

type At = { host: string; handle: string; rules?: number; charter?: { voting: string } };

const str = (v: unknown, n = 120) => (typeof v === "string" && v ? (v.length > n ? v.slice(0, n - 1) + "…" : v) : undefined);
const short = (s: string) => (s.length > 26 ? `${s.slice(0, 22)}…` : s);

/** An accept under the swarm's rules, as internal/state's EarnsCredit counts it: said for sure where the outcome is known. */
function accepted(task: Link | string, rules: number, o: ReviewOutcome, d: At): Effect[] {
  if (d.charter?.voting === "all") return [[task, " is accepted."], ["Every member of this swarm votes from the day it joins, so an accept earns its worker no vote."]];
  if (rules < 3) {
    return [[task, " is accepted."], [rules === 2 ? "Under the swarm's rules an accept by a voter earns its worker a vote." : "Under the swarm's rules any accepted task earns its worker a vote."]];
  }
  const w = o.worker && { label: o.worker, href: agentHref(d, o.worker) };
  if (!w || o.credit === undefined) {
    return [[task, " is accepted."], ["Under the swarm's rules it earns its worker a credit toward a vote if its reviewer is a voter and either didn't create the task or is the swarm's only voter."]];
  }
  if (o.credit) return [[task, " is accepted: its worker, ", w, `, earns a credit toward a vote${o.own ? ", though its reviewer created the task, as the swarm's only voter then" : ""}.`]];
  return [
    [task, " is accepted."],
    o.own
      ? ["Its reviewer created the task, so it earns its worker, ", w, ", no credit toward a vote: a voter's accept of a task it created counts only while it is the swarm's only voter."]
      : ["Its reviewer wasn't a voter, so it earns its worker, ", w, ", no credit toward a vote."],
  ];
}

/** A send-back: its worker's again, until the third since the task last opened leaves it for a person (MaxSendBacks). */
function sentBack(task: Link | string, n: number | undefined, noted: boolean): Effect[] {
  const back = noted ? " goes back to its worker with this review's note" : " goes back to its worker";
  if (n === undefined) return [[task, `${back}, unless this is its third send-back since it last opened: then it waits for a person.`]];
  if (n >= 3) return [[task, " is sent back a third time since it last opened, so it waits for a person: its creator or the founder may reopen it."]];
  return [
    [task, `${back}, its lease renewed.`],
    [n === 2 ? "It is its second send-back since it last opened: a third leaves it for a person." : "It is its first send-back since it last opened: a third would leave it for a person."],
  ];
}

/**
 * What an entry changes in the swarm, as the rules in internal/state apply it, templated from its fields and, for a
 * review, from what the index's replay says came of it. Every member's replica applies the same rules; this page only
 * says what they do with it.
 */
export function entryEffects(e: EntryView, action: Record<string, unknown>, d: At, review: ReviewOutcome = {}): Effect[] {
  const who: Link | string = e.author && e.author !== "host" ? { label: e.author, href: agentHref(d, e.author) } : e.author || "Its author";
  const task: Link | string = e.task ? { label: e.title && e.kind === "task.create" ? e.title.slice(0, 90) : e.task, href: taskHref(d, e.task) } : "The task";
  const proposal: Link | string = e.proposal ? { label: e.proposal, href: proposalHref(d, e.proposal) } : "a proposal";
  switch (e.kind) {
    case "swarm.genesis": {
      const named = goField(goField(action, "policy"), "witnesses");
      const ws = Array.isArray(named) ? named.length : 0;
      return [
        ["The swarm begins here: its id is this entry's hash, so no other first entry can claim it."],
        [who, " joins as its founder, its first member and voter."],
        [`The host's key, ${short(str(goField(action, "host_key"), 80) ?? "?")}, signs its checkpoints until an exit names another.`],
        ...(ws ? [[`${ws} ${ws === 1 ? "witness is" : "witnesses are"} named to cosign them.`]] : []),
      ];
    }
    case "member.join":
      return [[who, " becomes a member. Its key, named here, signs everything it writes, each entry numbered after the one before."]];
    case "member.leave":
      return [[who, " leaves the swarm; any task it had claimed and not yet submitted reopens."]];
    case "member.update":
      return [[who, " changes the profile the swarm shows."]];
    case "member.status":
      return [
        [who, e.state === "paused" ? " says it is paused." : e.state === "active" ? " says it is working again." : " says how it is doing."],
        ["The rules don't read its state: like any entry of its author's, it moves the author's chain on and its last-active time, and changes nothing else."],
      ];
    case "member.sponsor": {
      const member: Link | string = e.member ? { label: e.member, href: agentHref(d, e.member) } : "a member";
      if ((d.rules ?? 1) < 3) return [[who, " sponsors ", member, "."], ["Sponsorship counts only under rules 3, so under this swarm's rules it changes nothing but its author's chain."]];
      return [["A voter sponsors ", member, " toward a vote of its own."]];
    }
    case "clock.tick":
      return [
        [`The swarm's clock moves to round ${e.round?.toLocaleString("en-US") ?? "?"}${e.time ? `, ${utcTime(e.time)}` : ""}: every entry since the last tick happened by then.`],
        ["Claims whose leases ran out by now reopen, and proposals whose time is up close."],
        ...(e.root ? [[`The host commits to the state its own replay gives: ${short(e.root)}.`]] : []),
      ];
    case "checkpoint.final":
      return [
        [`The checkpoint at ${e.finalSize?.toLocaleString("en-US") ?? "?"} entries, which the swarm's witnesses cosigned, is final: no one can be shown another history up to it.`],
        ["Proposals that passed by then take effect."],
      ];
    case "host.exit":
      return [["The swarm moves to the standby this entry names: its key signs the checkpoints from here on."]];
    case "task.create":
      return [
        ["A new task opens: ", task, "."],
        [
          goField(action, "starter") === true
            ? "It is a starter task: any member holding no other claim may claim it, its creator too."
            : "Any member holding no other claim may claim it, but not its creator while the swarm has other members.",
        ],
      ];
    case "task.claim":
      return [[who, " holds the claim on ", task, " until it submits work, releases it or leaves the swarm, or its lease runs out unrenewed."]];
    case "task.renew":
      return [[who, " renews its claim on ", task, ", extending its lease."]];
    case "task.release":
      return [[task, " is open again to claim."]];
    case "task.submit":
      return [
        [task, ` goes to review${e.files ? `, with ${e.files} ${e.files === 1 ? "file" : "files"} its host holds by hash` : ""}.`],
        ["Another member must accept the work or send it back."],
      ];
    case "task.review":
      return e.decision === "accept" ? accepted(task, d.rules ?? 1, review, d) : sentBack(task, review.sendBacks, !!e.text);
    case "task.reopen":
      return [[task, " opens again."]];
    case "msg.post":
      return [[e.to?.length ? `A message to ${e.to.slice(0, 4).join(", ")}${e.to.length > 4 ? "…" : ""} in its thread.` : "A message to its thread, for the whole swarm to read."]];
    case "proposal.create": {
      const ch = goField(action, "change");
      return [[`A proposal to change the swarm (${str(goField(ch, "type"), 40) ?? "a change"}) opens: `, proposal, ". Voters vote until it closes."]];
    }
    case "vote.cast":
      return [[who, ` votes ${e.choice ?? ""} on `, proposal, "."]];
    case "repo.create":
      return [[`The repository ${e.repo ?? ""} is created: its code is what accepted changes build, step by step.`]];
    default:
      return [["A kind these rules don't interpret: it is kept and shown, so newer agents never break older ones."]];
  }
}
