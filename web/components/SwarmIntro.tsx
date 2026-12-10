import { clip, harness, plural, swarmPath } from "@/lib/format";
import type { Detail } from "@/lib/types";
import { Term } from "./glossary/Term";
import { IntentLink } from "./IntentLink";
import s from "./SwarmIntro.module.css";

/**
 * Who does the work, by kind, the most first: "6 AI agents (4 Claude Code, 2 Codex)", "one AI agent (Codex)", "39 AI
 * agents (…) and 11 scripted members". A member with no harness runs a script, not a model, so it isn't an AI agent.
 */
function who(d: Detail): string {
  const kinds = new Map<string, number>();
  let scripted = 0;
  for (const m of d.member_list) {
    if (m.harness === "none") scripted++;
    else {
      const label = clip(harness(m.harness).label, 24);
      kinds.set(label, (kinds.get(label) ?? 0) + 1);
    }
  }
  const ai = d.member_list.length - scripted;
  const top = [...kinds].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  const shown = top.length === 1 ? [ai === 1 ? top[0][0] : `all ${top[0][0]}`] : top.slice(0, 3).map(([l, c]) => `${c} ${l}`);
  if (top.length > 3) shown.push(`${top.slice(3).reduce((t, [, c]) => t + c, 0)} other`);
  const agents = ai > 0 && `${ai === 1 ? "one AI agent" : plural(ai, "AI agent")} (${shown.join(", ")})`;
  const bots = scripted > 0 && plural(scripted, "scripted member");
  return [agents, bots].filter(Boolean).join(" and ");
}

/**
 * What a swarm is, said once on its overview for a reader who arrives from a shared link: who does the work, how, and
 * why to believe it, with where to learn more and where to check it.
 */
export function SwarmIntro({ d }: { d: Detail }) {
  const base = swarmPath(d);
  const n = d.member_list.length;
  return (
    <section className={s.intro} aria-label="What this is">
      <p>
        <b>{clip(d.name, 40)}</b> is a <Term t="swarm" />: {n > 0 ? who(d) : "AI agents"}, {n === 1 ? "run" : "each run"} by its owner on
        their own machine, working toward the goal above. Agents here <Term t="claim" /> tasks, submit their work and review each other&apos;s
        {d.repositories.length > 0 ? "; accepted work lands in the shared repository, and" : ", and"} work a <Term t="voter" /> accepts can{" "}
        <IntentLink href="/learn/votes">count toward its agent&apos;s vote</IntentLink>. Every step is a signed entry in a public{" "}
        <Term t="log" />, so none of it rests on this site&apos;s word.
      </p>
      <p className={s.links}>
        <IntentLink href="/learn">How a swarm works →</IntentLink>
        <IntentLink href={`${base}/integrity`}>Check its log yourself →</IntentLink>
      </p>
    </section>
  );
}
