import { ViewTransition } from "react";
import { NavProgress } from "@/components/nav/NavProgress";
import { PAGE } from "@/lib/nav";

/**
 * Each page of a swarm, under its header and tabs: a move from one to another by a link fades the one out and the next
 * in, while the header and tabs stay put, and a move that takes a moment shows a bar meanwhile (NavProgress). A
 * refresh, Back, or a browser without view transitions changes the page in place, as does a reader who asks for less
 * motion.
 */
export default function SwarmPage({ children }: { children: React.ReactNode }) {
  return (
    <>
      <NavProgress />
      <ViewTransition enter={PAGE} exit={PAGE} update={PAGE} default="none">
        {children}
      </ViewTransition>
    </>
  );
}
