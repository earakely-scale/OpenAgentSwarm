"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { plural } from "@/lib/format";
import { lifeAnchor, lifeHash, stepOf, type LifeProps } from "@/lib/life";
import s from "./Life.module.css";

const LifePlayer = dynamic(() => import("./LifePlayer").then((m) => m.LifePlayer), {
  ssr: false,
  loading: () => (
    <div className={s.player} role="status">
      <p className={s.wait}>Opening the file&apos;s life…</p>
    </div>
  ),
});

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

  // While the player is open the card holds it in place of the file's code.
  useEffect(() => {
    const section = button.current?.closest("section");
    section?.classList.toggle(s.living, !!open);
    return () => section?.classList.remove(s.living);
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
      <button
        ref={button}
        type="button"
        className={s.toggle}
        aria-expanded={!!open}
        aria-controls={open ? id : undefined}
        onClick={toggle}
      >
        <svg viewBox="0 0 16 16" aria-hidden="true" className={s.toggleIcon}>
          <path d="M2 13.5h12M3.5 11V8M6.5 11V5.5M9.5 11V7M12.5 11V3" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" fill="none" />
        </svg>
        Its life
        <span className={s.toggleCount}>{plural(steps.length, "change")}</span>
      </button>
      {open && slot && createPortal(<LifePlayer key={`${open.at}:${open.play}`} {...props} id={id} start={open.at} autoplay={open.play} focus={open.focus} onClose={close} />, slot)}
    </>
  );
}
