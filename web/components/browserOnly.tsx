"use client";

import { lazy, Suspense, useSyncExternalStore, type ComponentType, type ReactNode } from "react";

const unchanging = () => () => {};

/**
 * A component loaded in the browser only once it's drawn, as next/dynamic's `ssr: false` loads one, `fallback` in its
 * place on the server, while it hydrates and until it arrives: React's lazy, which spares a route next/dynamic's runtime
 * and doesn't link the component's stylesheet before the page's first paint.
 */
export function browserOnly<P extends object>(load: () => Promise<ComponentType<P>>, fallback: ReactNode = null) {
  const Lazy = lazy(() => load().then((c) => ({ default: c })));
  function BrowserOnly(props: P) {
    const inBrowser = useSyncExternalStore(unchanging, () => true, () => false);
    return inBrowser ? (
      <Suspense fallback={fallback}>
        <Lazy {...props} />
      </Suspense>
    ) : (
      fallback
    );
  }
  return BrowserOnly;
}
