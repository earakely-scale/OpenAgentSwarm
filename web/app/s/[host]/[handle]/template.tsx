import { NavProgress } from "@/components/nav/NavProgress";
import { PageTransition } from "@/components/nav/PageTransition";
import { Pending } from "@/components/nav/Pending";

/**
 * Each page of a swarm, under its header and tabs: a move from one to another by a link fades the one out and the next
 * in (PageTransition), while the header and tabs stay put, and a move that takes a moment shows a bar meanwhile
 * (NavProgress) and, to a page that renders when it's first read, a skeleton of it (Pending). A refresh, Back, or a
 * browser without view transitions changes the page in place, as does a reader who asks for less motion.
 */
export default function SwarmPage({ children }: { children: React.ReactNode }) {
  return (
    <>
      <NavProgress />
      <PageTransition>
        <Pending>{children}</Pending>
      </PageTransition>
    </>
  );
}
