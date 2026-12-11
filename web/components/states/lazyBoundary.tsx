"use client";

import { usePathname } from "next/navigation";
import { lazy, Suspense, type ComponentType, type ReactNode } from "react";
import { itemPage } from "@/components/SwarmName";

type Props = { error: Error & { digest?: string }; reset: () => void };

/**
 * An error boundary whose body loads only once a page needs it: an error.tsx is part of every page under it, and its
 * states, their styles and their tries would otherwise come with each page's first load. For the moment the body
 * loads, `fallback` holds the page's heading in its place, so the page is never without one.
 */
export function lazyBoundary(load: () => Promise<ComponentType<Props>>, fallback: ReactNode = <Reading />) {
  const Body = lazy(() => load().then((c) => ({ default: c })));
  return function Boundary(props: Props) {
    return (
      <Suspense fallback={fallback}>
        <Body {...props} />
      </Suspense>
    );
  };
}

/** What a boundary under a swarm's header shows while its body loads: the page's heading, where the page is about one
 * item and so has no other, else a line under the swarm's. */
function Reading() {
  const H = itemPage(usePathname() ?? "") ? "h1" : "p";
  return (
    <div role="status" style={{ marginTop: 40 }}>
      <H className="faint" style={{ fontSize: 16, fontWeight: 400 }}>
        Reading why this page isn&apos;t here…
      </H>
    </div>
  );
}
