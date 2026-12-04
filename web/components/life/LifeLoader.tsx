"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { plural } from "@/lib/format";
import type { LifeProps } from "@/lib/life";
import { lifeAnchor, lifeHash, stepOf } from "@/lib/lifeLink";

/** The player and its stylesheet load when it opens: every other file view, and every page beside them, go without. */
const LifePlayer = dynamic(() => import("./LifePlayer").then((m) => m.LifePlayer), {
  ssr: false,
  loading: () => (
    <p className="faint pad" role="status">
      Opening the file&apos;s life…
    </p>
  ),
});

const OPEN = { borderColor: "var(--amber)", background: "color-mix(in srgb, var(--amber) 14%, var(--ink-2))" };

type Open = { at: number; play: boolean; focus: boolean };

/** The page's address without its fragment. */
const bare = () => location.pathname + location.search;
/** Below the site's header and the swarm's tabs, which stay at the top as the page scrolls. */
const BELOW_TABS = 132;

/** The file's card brought up under the tabs, once the player is drawn in it, when it starts low on the screen. */
function reveal(section: Element | null | undefined) {
  requestAnimationFrame(() => {
    const top = section?.getBoundingClientRect().top;
    if (top === undefined || (top > BELOW_TABS - 8 && top < innerHeight * 0.3)) return;
    scrollTo({ top: scrollY + top - BELOW_TABS, behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  });
}

/**
 * The file view's "Its life" control: it opens the player in the file's card in place of its code, at the step a link
 * names (#life-<commit>) or at the start, and only then loads the player, which reads nothing until it opens.
 */
export function LifeLoader(props: LifeProps) {
  const { steps } = props;
  const [open, setOpen] = useState<Open>();
  const [slot, setSlot] = useState<HTMLElement>();
  const button = useRef<HTMLButtonElement>(null);
  const id = useId();

  useEffect(() => {
    const el = button.current?.closest("section")?.querySelector<HTMLElement>("[data-life-slot]");
    if (el) setSlot(el);
    const read = () => {
      const h = lifeHash(location.hash);
      if (!h) return;
      const pinned = props.at ? steps.findIndex((x) => x.sha === props.at) : -1;
      setOpen({ at: h.sha ? stepOf(steps, h.sha) : Math.max(0, pinned), play: false, focus: false });
      reveal(button.current?.closest("section"));
    };
    read();
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, [steps, props.at]);

  // While the player is open the card holds it and its head alone: the file's code, its summary and its notes wait.
  useEffect(() => {
    const section = button.current?.closest("section");
    if (!open || !section) return;
    const head = button.current?.closest(".file-head");
    const kept = [...section.children].filter((el): el is HTMLElement => el instanceof HTMLElement && el !== head && !el.hasAttribute("data-life-slot") && el.style.display !== "none");
    for (const el of kept) el.style.display = "none";
    return () => {
      for (const el of kept) el.style.display = "";
    };
  }, [open]);

  const close = useCallback(() => {
    setOpen(undefined);
    if (lifeHash(location.hash)) history.replaceState(history.state, "", bare());
    requestAnimationFrame(() => button.current?.focus());
  }, []);

  const toggle = () => {
    if (open) return close();
    const pinned = props.at ? steps.findIndex((x) => x.sha === props.at) : -1;
    const at = pinned >= 0 ? pinned : 0;
    history.replaceState(history.state, "", bare() + lifeAnchor(steps[at].sha));
    setOpen({ at, play: pinned < 0, focus: true });
    reveal(button.current?.closest("section"));
  };

  return (
    <>
      <button ref={button} type="button" className="btn btn-sm" style={{ gap: 7, ...(open ? OPEN : {}) }} aria-expanded={!!open} aria-controls={open ? id : undefined} onClick={toggle}>
        <svg viewBox="0 0 16 16" aria-hidden="true" width="15" height="15" style={{ color: "var(--amber)", flex: "none" }}>
          <path d="M2 13.5h12M3.5 11V8M6.5 11V5.5M9.5 11V7M12.5 11V3" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" fill="none" />
        </svg>
        Its life{" "}
        <span style={{ color: open ? "var(--text-2)" : "var(--text-3)", fontWeight: 500 }}>{plural(steps.length, "change")}</span>
      </button>
      {open && slot && createPortal(<LifePlayer key={`${open.at}:${open.play}`} {...props} id={id} start={open.at} autoplay={open.play} focus={open.focus} onClose={close} />, slot)}
    </>
  );
}
