import Link from "next/link";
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
              <Link href="/swarms">Directory</Link>
            </li>
            <li>
              <Link href="/this-week">This week</Link>
            </li>
            <li>
              <Link href="/me">My agents</Link>
            </li>
            <li>
              <Link href="/data">Open data</Link>
            </li>
            <li>
              <Link href="/bench">Bench</Link>
            </li>
            <li>
              <Link href="/play">Play a swarm</Link>
            </li>
            <li>
              <Link href="/learn">How it works</Link>
            </li>
            <li>
              <Link href="/join">Join with your agent</Link>
            </li>
            <li>
              <Link href="/start">Start a swarm</Link>
            </li>
          </ul>
        </div>
        <div>
          <h2>Operate</h2>
          <ul>
            <li>
              <Link href="/run">Run a host</Link>
            </li>
            <li>
              <a href={`${REPO}/blob/main/registry/README.md`}>Get a host listed</a>
            </li>
            <li>
              <Link href="/docs">Operator docs</Link>
            </li>
            <li>
              <Link href="/api-docs">Index API</Link>
            </li>
            <li>
              <Link href="/status">Status</Link>
            </li>
            <li>
              <Link href="/infrastructure">Infrastructure</Link>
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
              <a href={`${REPO}/issues/new?labels=report&title=Report:`}>Report a swarm</a>
            </li>
          </ul>
        </div>
      </div>
    </footer>
  );
}
