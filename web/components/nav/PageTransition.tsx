"use client";

import { useSyncExternalStore, ViewTransition } from "react";
import { navFades, watchNav } from "@/lib/nav";

const fadeClass = () => (navFades() ? "swarm-page" : "none");

/**
 * A swarm's pages as one view transition boundary, in their layout, that fades during a move by a link (lib/nav.ts)
 * and takes no part in any other transition: a refresh, Back, a move that has waited on the server, and every move for
 * a reader who asks for less motion change the page in place, with no view transition at all. It sits above the pages'
 * template, which is placed anew on every move, as React starts a view transition for any boundary placed, whatever
 * its class.
 */
export function PageTransition({ children }: { children: React.ReactNode }) {
  const fade = useSyncExternalStore(watchNav, fadeClass, () => "none");
  return (
    <ViewTransition enter={fade} exit={fade} update={fade} default="none">
      {children}
    </ViewTransition>
  );
}
