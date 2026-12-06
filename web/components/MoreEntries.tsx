"use client";

import { IntentLink } from "./IntentLink";
import { useRef, useState } from "react";
import type { Files, TreeEntry } from "@/lib/types";

const size = (n: number) => (n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);

/**
 * The rest of a folder past what its page lists: on a press it reads the folder from the Index API the site serves
 * and lists the entries from `from` on, the first of them focused, as the page lists its own.
 */
export function MoreEntries({ swarm, repo, path, refId, from, total, href }: { swarm: string; repo: string; path: string; refId: string; from: number; total: number; href: string }) {
  const [state, setState] = useState<"idle" | "loading" | "error">("idle");
  const [rest, setRest] = useState<TreeEntry[]>();
  const first = useRef<HTMLAnchorElement>(null);

  const load = async () => {
    if (state === "loading") return;
    setState("loading");
    try {
      const q = new URLSearchParams({ path, ...(refId && { ref: refId }) });
      const res = await fetch(`/v1/swarms/${encodeURIComponent(swarm)}/repos/${encodeURIComponent(repo)}/files?${q}`);
      if (!res.ok) throw new Error(String(res.status));
      const f = (await res.json()) as Files;
      setRest((f.entries ?? []).slice(from));
      setState("idle");
      requestAnimationFrame(() => first.current?.focus());
    } catch {
      setState("error");
    }
  };

  if (rest)
    return rest.map((e, i) => (
      <li key={e.path}>
        {e.type === "commit" ? (
          <span className="mono faint">
            <span className="ico" aria-hidden="true">◇</span> {e.name} (submodule)
          </span>
        ) : (
          <IntentLink ref={i === 0 ? first : undefined} href={`${href}/${e.path.split("/").map(encodeURIComponent).join("/")}`} className="mono">
            <span className={`ico${e.type === "tree" ? " dir" : ""}`} aria-hidden="true">
              {e.type === "tree" ? "▸" : "·"}
            </span>{" "}
            {e.name}
            {e.type === "tree" ? "/" : ""}
          </IntentLink>
        )}
        {e.type === "blob" && e.size !== undefined && <span className="faint size">{size(e.size)}</span>}
      </li>
    ));
  return (
    <li>
      <button type="button" className="btn btn-sm" onClick={load} aria-busy={state === "loading" || undefined}>
        {state === "loading" ? "Reading the folder…" : `Show the other ${(total - from).toLocaleString("en-US")}`}
      </button>
      {state === "error" && (
        <span className="faint" role="alert" style={{ marginLeft: 10 }}>
          The index didn&apos;t answer; try again.
        </span>
      )}
    </li>
  );
}
