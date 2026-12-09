"use client";

import { useEffect, useState } from "react";
import { browserOnly } from "@/components/browserOnly";
import { askIntel } from "@/lib/intelAsk";
import type { Symbols } from "@/lib/intelTypes";

const CodeIntel = browserOnly(() => import("./CodeIntel").then((m) => m.CodeIntel));

type Props = { host: string; handle: string; repo: string; path: string; refId: string; atHead: boolean };

/** How many times a page at the head asks again while the index is still on another head: a minute or two in all. */
const CATCH_UP = 4;

/**
 * Asks the index what a file's names mean, and only once it answers for the commit the page shows loads what makes
 * the code navigable: a page on an index from before navigation loads nothing more. A page at the head asks for its
 * head's names (/api/intel answers that it's building while the index is on another) and asks again until they come.
 */
export function CodeIntelLoader({ host, handle, repo, path, refId, atHead }: Props) {
  const [intel, setIntel] = useState<Symbols>();
  useEffect(() => {
    const ctl = new AbortController();
    const q = new URLSearchParams({ op: "symbols", in: `${host}/${handle}`, repo, path, ...(atHead ? { ref: refId } : {}) });
    (async () => {
      for (let i = 0; i < (atHead ? CATCH_UP : 1); i++) {
        const a = await askIntel<Symbols>(q, ctl.signal);
        if (a.state === "ok" && a.data.ref === refId && a.data.path === path && Array.isArray(a.data.uses)) return setIntel(a.data);
        if (a.state !== "building") return;
      }
    })().catch(() => {});
    return () => ctl.abort();
  }, [host, handle, repo, path, refId, atHead]);
  return intel ? <CodeIntel intel={intel} host={host} handle={handle} repo={repo} path={path} /> : null;
}
