"use client";

import { useSyncExternalStore, ViewTransition } from "react";
import { navFades, watchNav } from "@/lib/nav";

const fadeClass = () => (navFades() ? "swarm-page" : "none");

/**
 * A swarm's page as a view transition boundary that fades during a move by a link (lib/nav.ts) and takes no part in
 * any other transition: a refresh, Back, and every move for a reader who asks for less motion change the page in
 * place. React starts a view transition whenever the page's template is placed anew, so navStyle.ts stills one that
 * isn't a link's move.
 */
export function PageTransition({ children }: { children: React.ReactNode }) {
  const fade = useSyncExternalStore(watchNav, fadeClass, () => "none");
  return (
    <ViewTransition enter={fade} exit={fade} update={fade} default="none">
      {children}
    </ViewTransition>
  );
}
