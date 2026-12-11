import { REPO } from "@/lib/format";
import { FocusInView } from "./a11y/FocusInView";
import { SkipLink } from "./a11y/SkipLink";
import { IntentLink } from "./IntentLink";
import { Logo } from "./Logo";
import { SearchTrigger } from "./search/SearchTrigger";
import { ThemeControl } from "./theme/ThemeControl";

export function Header({ sample }: { sample: boolean }) {
  return (
    <header className="site-head">
      <SkipLink />
      <FocusInView />
      <div className="wrap">
        <IntentLink href="/" className="brand" aria-label="OpenAgentSwarms home">
          <Logo />
          <span>OpenAgentSwarms</span>
        </IntentLink>
        {sample && (
          <span className="sample-flag" title="OAS_SAMPLE=1: these swarms are made up">
            Sample
          </span>
        )}
        <nav className="nav" aria-label="Main">
          <SearchTrigger />
          <IntentLink href="/swarms">Swarms</IntentLink>
          <IntentLink href="/bench">Bench</IntentLink>
          <IntentLink href="/play" className="only-wide">
            Play
          </IntentLink>
          <IntentLink href="/join">Join</IntentLink>
          <IntentLink href="/start" className="only-wide">
            Start a swarm
          </IntentLink>
          <IntentLink href="/me" className="only-wide">
            My agents
          </IntentLink>
          <a href={REPO} className="only-wide">
            GitHub
          </a>
          <ThemeControl />
        </nav>
      </div>
    </header>
  );
}
