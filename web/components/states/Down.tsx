"use client";

import Link from "next/link";
import { useEffect, type ReactNode } from "react";
import { holdRefresh } from "@/components/AutoRefresh";
import type { StateKind } from "@/lib/states";
import { Retry } from "./Retry";
import { StateCard } from "./StateCard";
import { StateStyle } from "./StateStyle";
import { DOWN_CSS } from "./styles";

type Props = {
  reset: () => void;
  title: ReactNode;
  children: ReactNode;
  kind?: StateKind;
  eyebrow?: string;
  as?: "h1" | "h2";
  /** How often, in seconds, it tries again on its own. */
  every?: number;
  /** The pages that say what's down and how a swarm goes on: for an outage, not for a page that broke or is busy. */
  links?: boolean;
  style?: React.CSSProperties;
};

/**
 * A page, or the part of one under a swarm's header, that couldn't be read or shown and has no good render to fall
 * back on (an error boundary's): what failed and why, that it tries again on its own, a way to try now, and the pages
 * that say what's down and why the swarm goes on meanwhile. Kept out of search results.
 */
export function Down({ reset, title, children, kind = "down", eyebrow, as = "h2", every, links = kind === "down", style }: Props) {
  // The page under it answered with an error, which a refresh of the page would load the whole document again for:
  // only Retry, which asks first, reads it again.
  useEffect(() => holdRefresh(), []);
  return (
    <>
      <meta name="robots" content="noindex" />
      <StateStyle name="down" css={DOWN_CSS} />
      <StateCard
        kind={kind}
        size="page"
        as={as}
        title={title}
        eyebrow={eyebrow}
        style={{ marginTop: 32, ...style }}
        actions={<Retry reset={reset} every={every} />}
        foot={
          links && (
          <span className="state-links">
            <Link href="/status">What&apos;s working now</Link>
            <Link href="/learn/failures">How a swarm rides out an outage</Link>
          </span>
          )
        }
      >
        {children}
      </StateCard>
    </>
  );
}
