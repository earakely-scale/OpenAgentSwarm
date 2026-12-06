"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import type { PrefetchKind } from "next/dist/client/components/router-reducer/router-reducer-types";
import { useRef, type ComponentProps } from "react";
import { leave } from "@/lib/leaving";
import { NAV, navStarted } from "@/lib/nav";

type Props = Omit<ComponentProps<typeof Link>, "href" | "prefetch"> & { href: string };

/** The whole page, not only its route: the site's pages render on demand, so a route's prefetch holds none of it. */
const FULL = { kind: "full" as PrefetchKind };
/** How long a pointer rests on a link, or a finger on one without moving, before its page is fetched: a pointer
 * crossing a list, or a finger starting a scroll, fetches nothing. */
const REST_MS = 60;
const TAP_MS = 120;
/** How far a finger may move, in CSS pixels, and still be tapping rather than scrolling. */
const SLOP_PX = 10;
/** A reader who asks for less motion gets no transition at all, not one that runs in no time. */
const still = typeof window === "undefined" ? undefined : window.matchMedia("(prefers-reduced-motion: reduce)");

/**
 * A link that prefetches its whole page when a visitor reaches for it (a pointer resting on it, a finger on it that
 * doesn't scroll, keyboard focus) rather than whenever it is on screen: a page that refreshes itself would otherwise
 * fetch every visible link's page again on each refresh. A click then answers from what was fetched, as a navigation
 * the swarm's view transitions animate (NAV). Following it marks the reader as leaving, so the page doesn't refresh
 * itself over the move, a click React replays once the page has hydrated included.
 */
export function IntentLink({ href, onMouseEnter, onMouseLeave, onTouchStart, onTouchMove, onTouchEnd, onFocus, onNavigate, transitionTypes, ...rest }: Props) {
  const router = useRouter();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const start = useRef({ x: 0, y: 0 });
  const drop = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  const fetchPage = () => {
    drop();
    router.prefetch(href, FULL);
  };
  const soon = (ms: number) => {
    drop();
    router.prefetch(href);
    timer.current = setTimeout(fetchPage, ms);
  };
  return (
    <Link
      {...rest}
      href={href}
      prefetch={false}
      transitionTypes={transitionTypes ?? (still?.matches ? undefined : NAV)}
      onMouseEnter={(e) => {
        onMouseEnter?.(e);
        soon(REST_MS);
      }}
      onMouseLeave={(e) => {
        onMouseLeave?.(e);
        drop();
      }}
      onTouchStart={(e) => {
        onTouchStart?.(e);
        start.current = { x: e.touches[0].clientX, y: e.touches[0].clientY };
        soon(TAP_MS);
      }}
      onTouchMove={(e) => {
        onTouchMove?.(e);
        const t = e.touches[0];
        if (Math.hypot(t.clientX - start.current.x, t.clientY - start.current.y) > SLOP_PX) drop();
      }}
      onTouchEnd={(e) => {
        onTouchEnd?.(e);
        if (timer.current !== undefined) fetchPage();
      }}
      onFocus={(e) => {
        onFocus?.(e);
        fetchPage();
      }}
      onNavigate={(e) => {
        onNavigate?.(e);
        drop();
        leave();
        navStarted(href);
      }}
    />
  );
}
