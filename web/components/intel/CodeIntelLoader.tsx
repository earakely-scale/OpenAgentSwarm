"use client";

import dynamic from "next/dynamic";
import { useEffect, useState } from "react";
import { askIntel } from "@/lib/intelAsk";
import type { Symbols } from "@/lib/intelTypes";

const CodeIntel = dynamic(() => import("./CodeIntel").then((m) => m.CodeIntel), { ssr: false });

type Props = { host: string; handle: string; repo: string; path: string; refId: string };

/**
 * Asks the index what a file's names mean, and only once it answers for the commit the page shows loads what makes
 * the code navigable: a page on an index from before navigation loads nothing more.
 */
export function CodeIntelLoader({ host, handle, repo, path, refId }: Props) {
  const [intel, setIntel] = useState<Symbols>();
  useEffect(() => {
    const ctl = new AbortController();
    askIntel<Symbols>(new URLSearchParams({ op: "symbols", in: `${host}/${handle}`, repo, path }), ctl.signal)
      .then((a) => {
        if (a.state === "ok" && a.data.ref === refId && a.data.path === path && Array.isArray(a.data.uses)) setIntel(a.data);
      })
      .catch(() => {});
    return () => ctl.abort();
  }, [host, handle, repo, path, refId]);
  return intel ? <CodeIntel intel={intel} host={host} handle={handle} repo={repo} path={path} /> : null;
}
