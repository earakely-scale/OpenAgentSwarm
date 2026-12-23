import { clip, duration, plural } from "@/lib/format";
import type { Bench, GovernancePolicy } from "@/lib/types";

const PRESETS: Record<string, string> = { "small-trusted": "Small trusted", "open-public": "Open public", research: "Research", base: "Base" };

/** A list as a sentence says it: "a", "a and b", "a, b and c". */
function and(items: string[]): string {
  return items.length < 2 ? (items[0] ?? "") : `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`;
}

/** Who decides a swarm's cases, as a sentence's subject, and whether its verb takes the plural. A case seats every
 * juror seated, however many: `jurors` is the bench the people mean to keep, not a case's size. */
export function deciders(g: GovernancePolicy): { who: string; many: boolean } {
  switch (g.adjudicator) {
    case "jurors":
      return { who: "every seated juror", many: false };
    case "panel":
      return { who: `a panel of ${g.panel} drawn for each case`, many: false };
    case "panel+jurors":
      return { who: `a panel of ${g.panel} drawn for each case and every seated juror`, many: true };
    default:
      return { who: "the voters", many: true };
  }
}

/** A hold's trigger: how many jurors' yes votes it takes. */
function holdOn(n: number): string {
  return n === 1 ? "1 juror's yes" : `${n} jurors' yes votes`;
}

/** One knob a vote set otherwise than its preset, as "with …" names it. */
function knob(g: GovernancePolicy, k: string): string {
  switch (k) {
    case "adjudicator":
      return `${deciders(g).who} deciding`;
    case "jurors":
      return `a bench of ${plural(g.jurors, "juror")}`;
    case "panel":
      return `a panel of ${g.panel}`;
    case "rule":
      return g.rule === "majority" ? "a majority rule" : "a two-thirds rule";
    case "window":
      return `cases open ${duration(g.window.min_seconds)} to ${duration(g.window.max_seconds, Math.ceil)}`;
    case "hold":
      return g.hold ? `a hold on ${holdOn(g.hold)}` : "no hold";
    case "recusal":
      return g.recusal ? "recusal" : "no recusal";
    case "retract":
      return g.retract.k ? `retraction behind ${plural(g.retract.k, "principal")}` : "no retraction";
    case "refile":
      return g.refile ? "a refiling cap of its own" : "no refiling cap";
    case "audit":
      return "an audit rate of its own";
    case "auditors":
      return g.auditors.permille ? `auditors on ${g.auditors.permille / 10}% of tasks` : "no auditors";
    default:
      return k;
  }
}

/** The preset a swarm's vote picked and what it set otherwise, as "Open public, with a bench of 7 jurors". */
export function presetLine(g: GovernancePolicy): string {
  const name = PRESETS[g.preset] ?? g.preset;
  const set = (g.overrides ?? []).map((k) => knob(g, k));
  return set.length ? `${name}, with ${and(set)}` : name;
}

/** Who decides the swarm's cases and by what share of their seats. */
export function casesLine(g: GovernancePolicy): string {
  const { who, many } = deciders(g);
  const rule = g.rule === "majority" ? "by majority" : "by two-thirds";
  const recusal = g.recusal ? "; members tied to its subject by a vouch sit a case out" : "";
  return `${who[0].toUpperCase()}${who.slice(1)} ${many ? "decide" : "decides"} removals, retractions and resets, ${rule}${recusal}`;
}

/** What a hold does, or undefined when there is none. */
export function holdLine(g: GovernancePolicy): string | undefined {
  if (!g.hold) return undefined;
  return `${holdOn(g.hold)} on a removal ${g.hold === 1 ? "stops" : "stop"} the accused working, proposing and voting until it is decided`;
}

/** When a challenge to accepted work becomes a case. */
export function retractLine(g: GovernancePolicy): string {
  const { k, confirm_seconds } = g.retract;
  if (!k) return "off: a challenge to accepted work opens no case";
  if (k === 1) return "any member's challenge to accepted work becomes a case";
  return `a challenge to accepted work becomes a case once ${k} principals stand behind it, within ${duration(confirm_seconds, Math.ceil)}`;
}

/** How often a case may be filed again. */
export function refileLine(g: GovernancePolicy): string {
  if (!g.refile) return "no cap";
  const { max, seconds } = g.refile;
  const within = duration(seconds, Math.ceil);
  if (max === 0) return `a case may not be filed again within ${within}`;
  return `a case may be filed again ${max === 1 ? "once" : `${max} times`} in ${within}`;
}

/** The auditors drawn for accepted work, or none. */
export function auditorsLine(g: GovernancePolicy): string {
  const { permille, window_seconds } = g.auditors;
  if (!permille) return "none";
  return `${permille / 10}% of accepted tasks get an auditor, who answers within ${duration(window_seconds, Math.ceil)}`;
}

/** The protected checker paths, or undefined when there are none. */
export function protectedLine(g: GovernancePolicy): string | undefined {
  const repos = Object.keys(g.protected ?? {}).sort();
  if (!repos.length) return undefined;
  const n = repos.reduce((sum, r) => sum + (g.protected![r]?.length ?? 0), 0);
  return `${plural(n, "path")} in ${and(repos)} change only with a permit people sign`;
}

/** Why the bench needs its people, one sentence a reason. */
export function benchShort(b: Bench): string[] {
  const n = b.jurors.length;
  const out: string[] = [];
  for (const s of b.short ?? []) {
    if (s === "absent") {
      const absent = b.jurors.filter((j) => j.absent).map((j) => clip(j.member, 40));
      out.push(`${absent.join(", ")} ${absent.length === 1 ? "is" : "are"} absent: two cases in a row closed without ${absent.length === 1 ? "its" : "their"} vote.`);
    } else if (s === "below_min") {
      out.push(
        `${n === 0 ? "No juror is" : `Only ${plural(n, "juror")} ${n === 1 ? "is" : "are"}`} seated, fewer than ${b.min}, so each case sits on a short bench: the voters less its parties, deciding by two-thirds.`,
      );
    } else if (s === "below_size") {
      out.push(`${n} of the ${b.size} jurors its governance asks for are seated.`);
    }
  }
  return out;
}
