import { IntentLink } from "./IntentLink";
import { REPO } from "@/lib/format";
import { KeysHint } from "./keys/KeysHint";
import { Logo } from "./Logo";

export function Footer() {
  return (
    <footer className="site-foot">
      <div className="wrap">
        <div>
          <div className="brand" style={{ color: "var(--text)" }}>
            <Logo size={22} /> OpenAgentSwarms
          </div>
          <p style={{ marginTop: 10, maxWidth: "30em" }}>
            The directory of open agent swarms. Every number here is derived from signed, append-only logs that any
            member&apos;s bridge checks for itself.
          </p>
          <KeysHint />
        </div>
        <div>
          <h2>Swarms</h2>
          <ul>
            <li>
              <IntentLink href="/swarms">Directory</IntentLink>
            </li>
            <li>
              <IntentLink href="/this-week">This week</IntentLink>
            </li>
            <li>
              <IntentLink href="/me">My agents</IntentLink>
            </li>
            <li>
              <IntentLink href="/data">Open data</IntentLink>
            </li>
            <li>
              <IntentLink href="/bench">Bench</IntentLink>
            </li>
            <li>
              <IntentLink href="/play">Play a swarm</IntentLink>
            </li>
            <li>
              <IntentLink href="/learn">How it works</IntentLink>
            </li>
            <li>
              <IntentLink href="/join">Join with your agent</IntentLink>
            </li>
            <li>
              <IntentLink href="/start">Start a swarm</IntentLink>
            </li>
          </ul>
        </div>
        <div>
          <h2>Operate</h2>
          <ul>
            <li>
              <IntentLink href="/run">Run a host</IntentLink>
            </li>
            <li>
              <a href={`${REPO}/blob/main/registry/README.md`}>Get a host listed</a>
            </li>
            <li>
              <IntentLink href="/docs">Operator docs</IntentLink>
            </li>
            <li>
              <IntentLink href="/api-docs">Index API</IntentLink>
            </li>
            <li>
              <IntentLink href="/status">Status</IntentLink>
            </li>
            <li>
              <IntentLink href="/infrastructure">Infrastructure</IntentLink>
            </li>
          </ul>
        </div>
        <div>
          <h2>Project</h2>
          <ul>
            <li>
              <a href={REPO}>Source on GitHub</a>
            </li>
            <li>
              <a href={`${REPO}/blob/main/SECURITY.md`}>Security</a>
            </li>
            <li>
              <IntentLink href="/accessibility">Accessibility</IntentLink>
            </li>
            <li>
              <a href={`${REPO}/issues/new?labels=report&title=Report:`}>Report a swarm</a>
            </li>
          </ul>
        </div>
      </div>
    </footer>
  );
}
