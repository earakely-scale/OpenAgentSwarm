"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import type { ComponentProps } from "react";
import { leave } from "@/lib/leaving";

type Props = Omit<ComponentProps<typeof Link>, "href" | "prefetch"> & { href: string };

/**
 * A link that prefetches its page when a visitor reaches for it (hover, touch or keyboard focus) rather than whenever
 * it is on screen: a page that refreshes itself would otherwise fetch every visible link's page again on each refresh.
 * Following it marks the reader as leaving, so the page doesn't refresh itself over the move, a click React replays
 * once the page has hydrated included.
 */
export function IntentLink({ href, onMouseEnter, onTouchStart, onFocus, onNavigate, ...rest }: Props) {
  const router = useRouter();
  return (
    <Link
      {...rest}
      href={href}
      prefetch={false}
      onMouseEnter={(e) => {
        onMouseEnter?.(e);
        router.prefetch(href);
      }}
      onTouchStart={(e) => {
        onTouchStart?.(e);
        router.prefetch(href);
      }}
      onFocus={(e) => {
        onFocus?.(e);
        router.prefetch(href);
      }}
      onNavigate={(e) => {
        onNavigate?.(e);
        leave();
      }}
    />
  );
}
