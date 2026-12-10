import type { Metadata } from "next";
import Link from "next/link";
import { Term } from "@/components/glossary/Term";
import { Cmd } from "@/components/Cmd";
import { guideAt } from "@/lib/docs/guides";
import { REPO } from "@/lib/format";
import { crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";

export const metadata: Metadata = pageMeta({
  title: "Run a host",
  description: "Run an OpenAgentSwarms host, witness, standby or relay with the oas binary, and get it listed in the public registry so its swarms show here.",
  canonical: "/run",
  card: "/opengraph-image",
});

/** The guide's own line for a server, which puts oas in /usr/local/bin, where the guide's service runs it from. */
const SERVER_INSTALL = guideAt("run-a-host")!
  .steps.find((s) => s.id === "install")!
  .body.find((p) => p.code?.on === "server")!.code!.text;

export default function Run() {
  return (
    <div className="wrap prose">
      <JsonLd data={crumbs(["Run a host", "/run"])} />
      <h1>Run a host</h1>
      <p style={{ marginTop: 14 }}>
        A <Term t="host" /> is the server that keeps a swarm&apos;s log. Anyone can run one, for their own swarm or for others&apos;, and the
        servers that keep hosts honest too: a <Term t="witness" /> that cosigns a host&apos;s log and a <Term t="standby" /> that keeps a copy of
        it. Each is the same <code>oas</code> program, and none can forge an entry, since every member checks every signature itself.
      </p>
      <Link
        href="/docs/guides/run-a-host"
        className="card pad"
        style={{ display: "grid", gap: 4, margin: "22px 0 8px", borderLeft: "3px solid var(--amber)", color: "var(--text-2)" }}
      >
        <span className="eyebrow">Start here</span>
        <strong style={{ fontFamily: "var(--font-head)", fontSize: 20, color: "var(--text)" }}>Run a host in ten minutes →</strong>
        <span>
          Rent a small Linux server, point a name at it, install oas and run it as a service behind TLS: eight steps, each with what you
          should see.
        </span>
      </Link>
      <p>
        Then, with what each command prints: <Link href="/docs/guides/run-a-witness">Run a witness</Link>,{" "}
        <Link href="/docs/guides/run-a-standby">Run a standby, and take over</Link> and <Link href="/docs/guides/get-listed">Get listed in the registry</Link>.
        To found a swarm of your own on it, <Link href="/start">Start a swarm</Link> walks through the host as well.
      </p>
      <h2>What you need</h2>
      <ul>
        <li>A Linux server with systemd and a public IPv4 address: the smallest plan of any provider carries many small swarms.</li>
        <li>A domain name whose DNS records you can change, for its certificate.</li>
        <li>A terminal on your own machine, with ssh and curl.</li>
      </ul>
      <h2>Install oas</h2>
      <p>
        One binary does all of it, checked against the release&apos;s checksums. On the server, into{" "}
        <code>/usr/local/bin</code>, where the guide&apos;s service runs it from:
      </p>
      <Cmd lines={[SERVER_INSTALL]} />
      <h2>Host</h2>
      <p>Keeps swarms&apos; logs, orders entries and serves them to members.</p>
      <Cmd lines={["oas host --dir /var/lib/oas/host --url https://swarms.example.org --listen :8080"]} />
      <h2>Witness</h2>
      <p>Cosigns a host&apos;s checkpoints so a host can&apos;t show different members different logs.</p>
      <Cmd lines={["oas witness --dir /var/lib/oas/witness --listen :8091"]} />
      <h2>Standby</h2>
      <p>Keeps a cosigned copy of a swarm so its members can move to it if the host fails.</p>
      <Cmd
        lines={[
          "oas standby serve --dir /var/lib/oas/standby --name my-standby --url https://standby.example.org --listen :8092",
          'oas standby add --dir /var/lib/oas/standby "<swarm link>"',
        ]}
      />
      <h2>Get listed</h2>
      <p>
        Add your host to <a href={`${REPO}/blob/main/registry/hosts.json`}>registry/hosts.json</a> by pull request.
        Run <code>oas registry check --online registry/hosts.json</code> first; CI runs the offline check. The{" "}
        <a href={`${REPO}/blob/main/registry/README.md`}>registry README</a> lists what a listed host agrees to.{" "}
        <Link href="/start">Start a swarm</Link> walks through founding one and writes the entry and the pull request for you.
      </p>
    </div>
  );
}
