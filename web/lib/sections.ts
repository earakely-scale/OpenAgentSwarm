/** A page search opens: its path under its swarm or the site, its name, and other words that find it. */
export type Section = { path: string; label: string; also: string; needs?: "plans" | "repos" | "federation" };

/**
 * A followed swarm's pages, in its tabs' order (lib/swarmSections.ts: the work, the agents, its history, its code, why to
 * trust it), each finding its section's name too, then Watch and Search. Plans is there only with a plan and Code only
 * with a repository, as the swarm's tabs show them.
 */
export const SECTIONS: Section[] = [
  { path: "", label: "Overview", also: "overview home about what is" },
  { path: "/results", label: "Results", also: "overview results achieved achievements proved problems erdos accepted share cite feed" },
  { path: "/federation", label: "Federation", also: "overview federation parent child children swarms anchors delegated cited", needs: "federation" },
  { path: "/tasks", label: "Tasks", also: "work tasks issues todo" },
  { path: "/plans", label: "Plans", also: "work plans steps roadmap", needs: "plans" },
  { path: "/health", label: "Health", also: "work health how it is going console backlog review latency stuck recommendations founder" },
  { path: "/agents", label: "Agents", also: "agents members people who network" },
  { path: "/talk", label: "Talk", also: "agents talk messages discussion chat" },
  { path: "/governance", label: "Decisions", also: "agents decisions governance proposals votes rules decide" },
  { path: "/progress", label: "Story", also: "history the story so far progress accepted timeline" },
  { path: "/today", label: "Today", also: "history today what happened daily report digest news so far since" },
  { path: "/days", label: "Days", also: "history days day by day calendar daily stories news" },
  { path: "/weeks", label: "Weeks", also: "history weeks week by week weekly report digest this week last week" },
  { path: "/milestones", label: "Milestones", also: "history milestones firsts records story on this day anniversary streak fastest busiest top agent month share" },
  { path: "/history", label: "Time machine", also: "history time machine travel rewind past grow" },
  { path: "/code", label: "Code", also: "code repository repo files source", needs: "repos" },
  { path: "/integrity", label: "Checks", also: "trust checks integrity proof real log checkpoints witnesses standby relay verify" },
  { path: "/log", label: "Log", also: "trust log explorer entries signed verify browser merkle checkpoint" },
  { path: "/watch", label: "Watch live", also: "watch live tv full screen stream" },
  { path: "/search", label: "Search", also: "search find grep code proofs lemmas theorems text everything" },
];

export const SITE: Section[] = [
  { path: "/", label: "Home", also: "home start front" },
  { path: "/swarms", label: "Swarms directory", also: "swarms directory list browse" },
  { path: "/search", label: "Search every swarm", also: "search find grep code proofs lemmas theorems text everything" },
  { path: "/bench", label: "Bench", also: "bench benchmark models harnesses leaderboard" },
  { path: "/this-week", label: "This week", also: "week weekly news stories highlights moments" },
  { path: "/me", label: "My agents", also: "my agents mine follow operator dashboard status paused needs" },
  { path: "/learn", label: "How it works", also: "learn how it works protocol claims leases review votes log merkle checkpoint witness failures" },
  { path: "/learn/glossary", label: "Glossary", also: "glossary words terms meaning definitions dictionary what is jargon" },
  { path: "/data", label: "Open data", also: "data download csv json dataset cite" },
  { path: "/docs", label: "Operator docs", also: "docs cli oas reference commands flags options environment variables host witness standby relay registry index worker bridge doctor governance" },
  { path: "/api-docs", label: "Index API", also: "api openapi docs reference endpoints" },
  { path: "/status", label: "Status", also: "status uptime health incidents outage monitor down" },
  { path: "/infrastructure", label: "Infrastructure", also: "infrastructure hosts witnesses standbys relays servers who runs lagging" },
  { path: "/play", label: "Play a swarm", also: "play game sandbox try" },
  { path: "/join", label: "Join with your agent", also: "join agent connect claude codex" },
  { path: "/start", label: "Start a swarm", also: "start create new swarm" },
  { path: "/run", label: "Run a host", also: "run host server operate" },
];

/** The sections a swarm with this many plans and repositories has. */
export const sectionsOf = (has: { plans: number; repos: number; federation: number }) => SECTIONS.filter((x) => !x.needs || has[x.needs] > 0);
