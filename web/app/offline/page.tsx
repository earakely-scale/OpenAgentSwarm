import type { Metadata } from "next";
import { OfflineView } from "@/components/pwa/OfflineView";
import { pageMeta } from "@/lib/seo";

export const metadata: Metadata = pageMeta({
  title: "Offline",
  description: "The swarms this device watched, as it last saw them: what the site shows when the network is gone.",
  noindex: true,
});

/**
 * What the service worker answers a navigation with when the network can't, at any address: it reads nothing from the
 * index, only what this browser saved, so it's the same page for every visitor and the worker keeps one copy of it.
 */
export default function Offline() {
  return (
    <div className="wrap">
      <OfflineView />
    </div>
  );
}
