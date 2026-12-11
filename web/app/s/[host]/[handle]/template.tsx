import { NavProgress } from "@/components/nav/NavProgress";
import { Pending } from "@/components/nav/Pending";
import { SlowMove } from "@/components/states/SlowMove";
import { StateStyle } from "@/components/states/StateStyle";
import { SLOW_MOVE_CSS } from "@/components/states/styles";

/**
 * Each page of a swarm, under its header and tabs: a move from one to another by a link fades the one out and the next
 * in (PageTransition, in the layout, so that a move is an update of one boundary), while the header and tabs stay put,
 * and a move that takes a moment shows a bar meanwhile (NavProgress); one that waits on the server shows, to a page
 * that renders when it's first read, a skeleton of it (Pending), then its page as it arrives, unfaded; one that waits
 * past SLOW_MS says which page is on its way and why (SlowMove). A refresh, Back, or a browser without view transitions
 * changes the page in place, as does a reader who asks for less motion. SlowMove's styles are written here, on the
 * server, so its script carries none and no stylesheet waits on it before the page paints.
 */
export default function SwarmPage({ children }: { children: React.ReactNode }) {
  return (
    <>
      <NavProgress />
      <StateStyle name="slow-move" css={SLOW_MOVE_CSS} />
      <SlowMove />
      <Pending>{children}</Pending>
    </>
  );
}
