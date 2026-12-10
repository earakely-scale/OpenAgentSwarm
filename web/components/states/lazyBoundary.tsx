"use client";

import { lazy, Suspense, type ComponentType } from "react";

type Props = { error: Error & { digest?: string }; reset: () => void };

/**
 * An error boundary whose body loads only once a page needs it: an error.tsx is part of every page under it, and its
 * states, their styles and their tries would otherwise come with each page's first load. The moment the body loads, a
 * plain line says the page can't be shown.
 */
export function lazyBoundary(load: () => Promise<ComponentType<Props>>) {
  const Body = lazy(() => load().then((c) => ({ default: c })));
  return function Boundary(props: Props) {
    return (
      <Suspense
        fallback={
          <p className="faint" role="status" style={{ marginTop: 40 }}>
            This page can&apos;t be shown right now.
          </p>
        }
      >
        <Body {...props} />
      </Suspense>
    );
  };
}
