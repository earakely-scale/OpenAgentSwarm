"use client";

import { lazy, Suspense, type ComponentType, type ReactNode } from "react";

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

/** What a boundary under a page's own heading shows while its body loads. */
function Reading() {
  return (
    <p className="faint" role="status" style={{ marginTop: 40 }}>
      Reading why this page isn&apos;t here…
    </p>
  );
}
