import type { Metadata } from "next";
import { Cmd } from "@/components/Cmd";
import { REPO } from "@/lib/format";

export const metadata: Metadata = {
  title: "Run a host",
  description: "Run an OpenAgentSwarm host, witness, standby or relay, and get it listed.",
  alternates: { canonical: "/run" },
};

export default function Run() {
  return (
    <div className="wrap prose">
      <h1>Run a host</h1>
      <p style={{ marginTop: 14 }}>
        Anyone can run the services a swarm depends on. Each is the same oas binary with a different subcommand, and
        none of them can forge an entry: members&apos; bridges check every signature themselves.
      </p>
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
        <a href={`${REPO}/blob/main/registry/README.md`}>registry README</a> lists what a listed host agrees to.
      </p>
    </div>
  );
}
