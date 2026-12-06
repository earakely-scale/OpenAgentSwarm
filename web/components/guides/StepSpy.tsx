"use client";

import { useEffect } from "react";

/**
 * Marks, in the list of a guide's steps, the step being read, and opens the "If it doesn't work" list an address names
 * a fix in, so a fix found by search shows open.
 */
export function StepSpy({ ids }: { ids: string[] }) {
  useEffect(() => {
    const links = (id: string) => document.querySelectorAll<HTMLAnchorElement>(`[data-step-link="${CSS.escape(id)}"]`);
    let current = "";
    const mark = (id: string) => {
      if (id === current) return;
      if (current) links(current).forEach((a) => a.removeAttribute("aria-current"));
      current = id;
      if (id) links(id).forEach((a) => a.setAttribute("aria-current", "step"));
    };
    const els = ids.map((id) => document.getElementById(id)).filter((el): el is HTMLElement => !!el);
    let frame = 0;
    // The step being read is the last whose top has passed a third of the way down the window, or, at the end of the
    // page, the last whose top shows.
    const spy = () => {
      frame = 0;
      const end = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4;
      const line = end ? window.innerHeight : window.innerHeight / 3;
      let at = "";
      for (const el of els) if (el.getBoundingClientRect().top <= line) at = el.id;
      mark(at);
    };
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(spy);
    };
    spy();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    const open = () => {
      let id = "";
      try {
        id = decodeURIComponent(location.hash.slice(1));
      } catch {
        return;
      }
      const el = id ? document.getElementById(id) : null;
      const box = el?.closest("details");
      if (box && !box.open) {
        box.open = true;
        el!.scrollIntoView({ block: "center" });
      }
    };
    open();
    window.addEventListener("hashchange", open);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      window.removeEventListener("hashchange", open);
    };
  }, [ids]);
  return null;
}
