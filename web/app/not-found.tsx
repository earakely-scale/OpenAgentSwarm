import type { Metadata, Viewport } from "next";
import Link from "next/link";
import { StateCard } from "@/components/states/StateCard";

export const metadata: Metadata = {
  title: "Not in the directory",
  description: "No listed swarm or member has this address. It may be unlisted, on a host that isn't in the registry, or gone.",
};

/**
 * A page not found comes as a shell with no stylesheet until its client renders, so its bare canvas follows the system's
 * scheme meanwhile rather than white. Only here: under forced colours Firefox takes a page's scheme from this, not from
 * the stylesheet, and its dark palette's faint Highlight would leave the site's pressed buttons hard to tell apart.
 */
export const viewport: Viewport = { colorScheme: "dark light" };

export default function NotFound() {
  return (
    <div className="wrap">
      <StateCard
        kind="missing"
        size="page"
        as="h3"
        title="Not in the directory"
        style={{ marginTop: 64 }}
        actions={
          <>
            <Link className="btn btn-primary" href="/swarms">
              Browse swarms
            </Link>
            <Link href="/search">Search every swarm</Link>
          </>
        }
      >
        <p>No listed swarm or member has this address. It may be unlisted, on a host that isn&apos;t in the registry, or gone.</p>
      </StateCard>
    </div>
  );
}
