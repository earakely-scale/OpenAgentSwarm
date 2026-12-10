"use client";

import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { navFrom, navLate, navTo, watchNav } from "./track";
import { shapeOf } from "./shapes";

/** The skeleton, once loaded: held as itself rather than through React's lazy, whose first render suspends even on a
 * module that's in, and so would reveal the skeleton late and animate it in. */
let PageSkeleton: typeof import("./PageSkeleton").default | undefined;
const load = () =>
  import("./PageSkeleton").then((m) => {
    PageSkeleton = m.default;
  });

/**
 * A swarm's page, and in its place, once a move by a link to a page that renders when it's first read (a task, an
 * agent, a file) has waited on the server for track.ts's LATE_MS, a skeleton of that page until the page is shown in
 * its place. A quick move, one whose page its reach has fetched, a move to a tab, and one before the skeleton has
 * loaded (once the first page is idle, or as a move sets off) leave the page as it is, under the bar. The skeleton is
 * drawn in the browser only, so a page's own HTML never holds one.
 */
export function Pending({ children }: { children: React.ReactNode }) {
  const path = usePathname();
  const [ready, setReady] = useState(() => PageSkeleton !== undefined);
  /** Where the move that has taken LATE_MS goes, until it ends. */
  const [late, setLate] = useState<string>();

  useEffect(() => {
    if (PageSkeleton) return;
    let on = true;
    const get = () => void load().then(() => on && setReady(true), () => {});
    const idle = "requestIdleCallback" in window;
    const t = idle ? requestIdleCallback(get) : window.setTimeout(get, 1000);
    return () => {
      on = false;
      if (idle) cancelIdleCallback(t);
      else window.clearTimeout(t);
    };
  }, []);

  // A move is watched without a render as it begins, inside the transition that carries it: this renders only once
  // the move has waited LATE_MS.
  useEffect(
    () =>
      watchNav(() => {
        const to = navTo();
        if (!navFrom() || !to) return setLate(undefined);
        if (!PageSkeleton) void load().then(() => setReady(true), () => {});
        if (navLate()) setLate(to);
      }),
    [],
  );

  // The router shows the page in the render that gives the new path: the skeleton leaves in that one.
  const shape = ready && late && late !== new URL(path, location.href).pathname ? shapeOf(path, late) : undefined;
  return (
    <>
      {shape && PageSkeleton && <PageSkeleton shape={shape} />}
      <div hidden={!!shape}>{children}</div>
    </>
  );
}
