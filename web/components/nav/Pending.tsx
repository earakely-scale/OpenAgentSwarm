"use client";

import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { LATE_MS, navFrom, navTo, watchNav } from "@/lib/nav";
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
 * agent, a file) has taken LATE_MS, a skeleton of that page until it is shown, which the move's view transition fades
 * into it. A quick move, a move to a tab, and one before the skeleton has loaded (once the first page is idle, or as a
 * move sets off) leave the page as it is, under the bar. The skeleton is drawn in the browser only, so a page's own
 * HTML never holds one.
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

  // A move begins inside the transition that carries it: this page renders nothing then, which would make React run a
  // view transition of its own, and waits for the move to take a moment.
  useEffect(() => {
    let t: number | undefined;
    const stop = watchNav(() => {
      window.clearTimeout(t);
      const from = navFrom();
      const to = navTo();
      if (!from || !to) return setLate(undefined);
      if (!PageSkeleton) void load().then(() => setReady(true), () => {});
      t = window.setTimeout(() => setLate(to), LATE_MS);
    });
    return () => {
      stop();
      window.clearTimeout(t);
    };
  }, []);

  // The router shows the page in the render that gives the new path: the skeleton leaves in that one.
  const shape = ready && late && late !== new URL(path, location.href).pathname ? shapeOf(path, late) : undefined;
  return (
    <>
      {shape && PageSkeleton && <PageSkeleton shape={shape} />}
      <div hidden={!!shape}>{children}</div>
    </>
  );
}
