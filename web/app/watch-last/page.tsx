import type { Metadata } from "next";
import { WatchLast } from "@/components/pwa/WatchLast";
import { pageMeta } from "@/lib/seo";

export const metadata: Metadata = pageMeta({
  title: "Watch the swarm you watched last",
  description: "Opens Watch on the swarm this device watched last, or the directory when it has watched none: the installed app's first shortcut.",
  noindex: true,
});

/** The same page for everyone: which swarm it opens is what this browser saved, read where only the browser can. */
export default function WatchLastPage() {
  return (
    <div className="wrap">
      <WatchLast />
    </div>
  );
}
