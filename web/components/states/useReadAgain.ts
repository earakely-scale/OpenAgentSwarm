"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";
import { isBusy } from "@/lib/leaving";
import { readAgain } from "@/lib/readAgain";
import { heldStill } from "@/lib/still";

/**
 * Has the page read again every `seconds` while the part that calls it is mounted, as a part that couldn't be read says
 * the page does. Where an AutoRefresh is mounted it does the reading, which a page that follows its swarm's events
 * would otherwise do only rarely; elsewhere the part does, once the reader is still on the page and not holding the
 * site still.
 */
export function useReadAgain(seconds = 30) {
  const router = useRouter();
  useEffect(() => {
    readAgain.unread++;
    const since = Date.now();
    const id = setInterval(() => {
      if (readAgain.scheduling || document.visibilityState !== "visible" || isBusy() || heldStill()) return;
      if (Date.now() - Math.max(readAgain.at, since) < seconds * 1000) return;
      readAgain.at = Date.now();
      router.refresh();
    }, 2500);
    return () => {
      readAgain.unread--;
      clearInterval(id);
    };
  }, [router, seconds]);
}
