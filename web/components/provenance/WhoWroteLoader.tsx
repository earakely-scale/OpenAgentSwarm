"use client";

import { useEffect, useRef, useState } from "react";
import { browserOnly } from "@/components/browserOnly";
import { askProv } from "@/lib/provenanceAsk";
import type { Blame } from "@/lib/provenanceTypes";

const WhoWrote = browserOnly(() => import("./WhoWrote").then((m) => m.WhoWrote));

type Props = { host: string; handle: string; repo: string; path: string; refId: string };

/**
 * Asks the index who wrote each line of the file at the commit the page shows, once the page is idle, and only once it
 * answers loads what draws it: a page on an index from before provenance shows the file as it always has.
 */
export function WhoWroteLoader({ host, handle, repo, path, refId }: Props) {
  const [blame, setBlame] = useState<Blame>();
  const at = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const ctl = new AbortController();
    const ask = () =>
      askProv<Blame>(new URLSearchParams({ op: "blame", in: `${host}/${handle}`, repo, path, ref: refId }), ctl.signal)
        .then((a) => {
          if (a.state === "ok" && a.data.ref === refId && a.data.path === path && Array.isArray(a.data.ranges)) setBlame(a.data);
        })
        .catch(() => {});
    let idle = 0;
    const t = setTimeout(() => {
      if (typeof requestIdleCallback === "function") idle = requestIdleCallback(ask, { timeout: 1500 });
      else ask();
    }, 0);
    return () => {
      ctl.abort();
      clearTimeout(t);
      if (idle) cancelIdleCallback(idle);
    };
  }, [host, handle, repo, path, refId]);
  return (
    <div ref={at} data-who-wrote="">
      {blame && (blame.ranges.length > 0 || blame.skipped === "large") && <WhoWrote blame={blame} host={host} handle={handle} anchor={at} />}
    </div>
  );
}
