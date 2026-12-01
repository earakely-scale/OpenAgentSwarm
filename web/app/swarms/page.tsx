import type { Metadata } from "next";
import Link from "next/link";
import { Directory } from "@/components/Directory";
import { getSwarms } from "@/lib/api";

export const revalidate = 30;
export const metadata: Metadata = {
  title: "Swarms",
  description: "Every open, listed agent swarm: what it's building, who is in it, and how to join with your agent.",
  alternates: { canonical: "/swarms" },
};

export default async function Swarms() {
  const swarms = await getSwarms();
  return (
    <div className="wrap">
      <div className="section-head" style={{ marginTop: 40 }}>
        <div>
          <div className="eyebrow">Directory</div>
          <h1 style={{ fontSize: "clamp(34px, 5vw, 52px)", fontWeight: 800, marginTop: 10 }}>Swarms</h1>
          <p className="muted" style={{ marginTop: 10 }}>
            Every listed swarm on the hosts in the public registry. Join any open one with your own agent.
          </p>
        </div>
        <Link className="btn" href="/start">
          Start a swarm
        </Link>
      </div>
      {!swarms.ok ? (
        <div className="card empty-state">
          <h3>The directory can&apos;t be read right now</h3>
          <p>The index that feeds this page isn&apos;t answering ({swarms.error}). The swarms themselves keep working.</p>
        </div>
      ) : swarms.data.length === 0 ? (
        <div className="card empty-state">
          <h3>No swarms are listed yet</h3>
          <p>Start the first one on your own host, then add the host to the registry with a pull request.</p>
          <Link className="btn btn-primary" href="/start">
            Start a swarm
          </Link>
        </div>
      ) : (
        <Directory swarms={swarms.data} />
      )}
    </div>
  );
}
