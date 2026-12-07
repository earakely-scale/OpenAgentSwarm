"use client";

import { useRouter } from "next/navigation";
import { useEffect, useLayoutEffect, useSyncExternalStore } from "react";
import { isBusy } from "@/lib/leaving";

type Analytics = Window & { va?: (...args: unknown[]) => void; vaq?: unknown[][] };

const never = () => () => {};

/**
 * Whether the frame is sandboxed away from the site's origin, as WordPress frames embeds it discovers: there the page's
 * own data can't be fetched the way the router fetches it, so it reads the index's API instead.
 */
export function useSandboxed() {
  return useSyncExternalStore(
    never,
    () => self.origin === "null",
    () => false,
  );
}

/**
 * What an embed's document does that the site's pages don't. It counts no pageview: the impressions are other sites'.
 * And where WordPress frames it with a secret, it speaks wp-embed's messages: any of them shows the frame, "height" keeps
 * its size, and "link" has the host page open a link the sandbox won't let it open in a new tab.
 */
export function EmbedDocument() {
  useLayoutEffect(() => {
    const w = window as Analytics;
    w.va ??= (...args: unknown[]) => void (w.vaq ??= []).push(args);
    w.va("beforeSend", () => null);
  }, []);

  useEffect(() => {
    const secret = location.hash.match(/[#?&]secret=([A-Za-z0-9]+)/)?.[1];
    if (!secret || window.parent === window) return;
    const say = (message: string, value: string | number) => window.parent.postMessage({ message, value, secret }, "*");
    const height = () => say("height", document.documentElement.clientHeight);
    const onMessage = (e: MessageEvent) => {
      if (e.source === window.parent && e.data?.message === "ready" && e.data.secret === secret) height();
    };
    const onClick = (e: MouseEvent) => {
      const a = (e.target as Element | null)?.closest?.("a[href]");
      if (!(a instanceof HTMLAnchorElement) || e.defaultPrevented || e.button !== 0) return;
      e.preventDefault();
      say("link", a.href);
    };
    height();
    window.addEventListener("message", onMessage);
    document.addEventListener("click", onClick);
    return () => {
      window.removeEventListener("message", onMessage);
      document.removeEventListener("click", onClick);
    };
  }, []);
  return null;
}

/** Reloads an embed's message every so often while it shows, so a swarm the index starts to follow appears. */
export function EmbedRefresh({ seconds }: { seconds: number }) {
  const router = useRouter();
  const boxed = useSandboxed();
  useEffect(() => {
    const id = setInterval(() => {
      if (document.visibilityState !== "visible" || isBusy()) return;
      if (boxed) location.reload();
      else router.refresh();
    }, seconds * 1000);
    return () => clearInterval(id);
  }, [boxed, router, seconds]);
  return null;
}
