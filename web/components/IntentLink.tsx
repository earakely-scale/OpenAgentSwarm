"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import type { PrefetchKind } from "next/dist/client/components/router-reducer/router-reducer-types";
import { useRef, type ComponentProps } from "react";
import { leave } from "@/lib/leaving";
import { navStarted, navTypes } from "@/lib/nav";

type Props = Omit<ComponentProps<typeof Link>, "href" | "prefetch"> & { href: string };

/** The whole page, not only its route: the site's pages render on demand, so a route's prefetch holds none of it. */
const FULL = { kind: "full" as PrefetchKind };
/** How long a pointer rests on a link before its page is fetched: a pointer crossing a list fetches nothing. */
const REST_MS = 60;

/**
 * A link that prefetches its page when a visitor reaches for it rather than whenever it is on screen: a page that
 * refreshes itself would otherwise fetch every visible link's page again on each refresh. A pointer resting on it or
 * focus from the keyboard fetches the whole page, and a click answers from it, as a navigation the swarm's view transitions
 * animate (lib/nav.ts). A finger fetches its route alone, as Next's links do: a tap follows the touch too soon for the
 * whole page to arrive first, and the move would wait on the fetch it couldn't use as well as its own. Following it
 * marks the reader as leaving, so the page doesn't refresh itself over the move, a click React replays once the page
 * has hydrated included.
 */
export function IntentLink({ href, onMouseEnter, onMouseLeave, onTouchStart, onFocus, onNavigate, transitionTypes, ...rest }: Props) {
  const router = useRouter();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const drop = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  const fetchPage = () => {
    drop();
    router.prefetch(href, FULL);
  };
  const soon = () => {
    drop();
    router.prefetch(href);
    timer.current = setTimeout(fetchPage, REST_MS);
  };
  return (
    <Link
      {...rest}
      href={href}
      prefetch={false}
      transitionTypes={transitionTypes ?? navTypes()}
      onMouseEnter={(e) => {
        onMouseEnter?.(e);
        soon();
      }}
      onMouseLeave={(e) => {
        onMouseLeave?.(e);
        drop();
      }}
      onTouchStart={(e) => {
        onTouchStart?.(e);
        router.prefetch(href);
      }}
      onFocus={(e) => {
        onFocus?.(e);
        // Focus from the keyboard; a press focuses the link only as it is followed, too late for its page.
        if (e.currentTarget.matches(":focus-visible")) fetchPage();
        else router.prefetch(href);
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
