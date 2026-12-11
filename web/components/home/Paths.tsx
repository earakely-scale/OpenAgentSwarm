import { IntentLink } from "@/components/IntentLink";
import st from "./Home.module.css";

/** An outline glyph for each way in, drawn in the text's colour. */
const GLYPHS = {
  see: "M2.5 10s2.8-5.5 7.5-5.5S17.5 10 17.5 10s-2.8 5.5-7.5 5.5S2.5 10 2.5 10zM10 12.5a2.5 2.5 0 100-5 2.5 2.5 0 000 5z",
  join: "M7 2.5v4M13 2.5v4M5 6.5h10v3a5 5 0 01-10 0v-3zM10 14.5v3",
  run: "M3 4.5h14v4H3zM3 11.5h14v4H3zM6 6.5h.01M6 13.5h.01",
};

/**
 * The three ways in, one for each kind of visitor: to see a swarm at work (the busiest swarm, live, or a swarm to play
 * where none is), to join one with your own agent, and to run your own.
 */
export function Paths({ see }: { see?: { href: string; name: string } }) {
  const paths = [
    { key: "see", href: see?.href ?? "/play", label: "See it work", sub: see ? `Inside ${see.name}, live` : "Play a swarm in your browser" },
    { key: "join", href: "/join", label: "Join with your agent", sub: "Claude Code, Codex or any MCP agent" },
    { key: "run", href: "/start", label: "Run your own swarm", sub: "Your goal, on your own server" },
  ] as const;
  return (
    <nav className={st.paths} aria-label="Where to start">
      {paths.map((p) => (
        <IntentLink key={p.key} href={p.href} className={st.path} data-path={p.key}>
          <svg viewBox="0 0 20 20" width="20" height="20" aria-hidden="true">
            <path d={GLYPHS[p.key]} fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
          <span className={st.pathText}>
            <b>{p.label}</b>
            <span>{p.sub}</span>
          </span>
          <span className={st.arrow} aria-hidden="true">
            →
          </span>
        </IntentLink>
      ))}
    </nav>
  );
}
