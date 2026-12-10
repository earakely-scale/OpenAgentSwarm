"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useRef, useState, type ComponentProps } from "react";
import { navReached, navStarted } from "@/lib/nav";

type Props = Omit<ComponentProps<typeof Link>, "href" | "prefetch"> & { href: string };

/** How long a pointer rests on a link before its page is fetched: a pointer crossing a list fetches nothing. */
const REST_MS = 60;
/** How long keyboard focus rests on a link before its page is fetched: j, k or Tab held down, or pressed in a run,
 * crosses a list or the header fetching nothing. */
const KEY_REST_MS = 250;

/**
 * A link that prefetches its page when a visitor reaches for it rather than whenever it is on screen: a page that
 * refreshes itself would otherwise fetch every visible link's page again on each refresh. A pointer or keyboard focus
 * arriving on it fetches its route; one that rests there fetches the whole page too, as Next's own link does with
 * prefetch on (the site's pages render on demand, so a route's prefetch holds none of them), and a click answers from
 * it, as a navigation the swarm's view transitions animate (lib/nav.ts). Leaving the link, or following it, turns that
 * off, which keeps a page fetch the router hasn't sent yet, waiting on the route, from going out: a click that comes
 * first reads the page once, itself, rather than also waiting on a second read of it. A finger fetches its route alone:
 * a tap follows the touch too soon for the whole page to arrive first. Following it marks the reader as leaving, so the
 * page doesn't refresh itself over the move, a click React replays once the page has hydrated included.
 */
export function IntentLink({ href, onMouseEnter, onMouseLeave, onTouchStart, onFocus, onBlur, onNavigate, ...rest }: Props) {
  const router = useRouter();
  const [full, setFull] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const drop = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
    setFull(false);
  };
  const reach = (rest: number) => {
    drop();
    router.prefetch(href);
    timer.current = setTimeout(() => {
      setFull(true);
      navReached(href);
    }, rest);
  };
  return (
    <Link
      {...rest}
      href={href}
      prefetch={full}
      onMouseEnter={(e) => {
        onMouseEnter?.(e);
        reach(REST_MS);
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
        if (e.currentTarget.matches(":focus-visible")) reach(KEY_REST_MS);
        else router.prefetch(href);
      }}
      onBlur={(e) => {
        onBlur?.(e);
        drop();
      }}
      onNavigate={(e) => {
        onNavigate?.(e);
        drop();
        navStarted(href);
      }}
    />
  );
}
