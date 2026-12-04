"use client";

import dynamic from "next/dynamic";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { plural } from "@/lib/format";
import type { LifeProps } from "@/lib/life";
import { lifeHash, stepOf } from "@/lib/lifeLink";

/** The player and its stylesheet load when it opens: every other file view, and every page beside them, go without. */
const LifePlayer = dynamic(() => import("./LifePlayer").then((m) => m.LifePlayer), {
  ssr: false,
  loading: () => (
    <p className="faint pad" role="status">
      Opening the file&apos;s life…
    </p>
  ),
});

type Open = { at: number; play: boolean; focus: boolean };

/**
 * The file view's "Its life" control: it opens the player in the file's card, at the step a link names
 * (#life-<commit>) or the one a pinned page shows, paused, or at the start of a head's page, playing; and only then
 * loads the player, which reads nothing until it opens.
 */
export function LifeLoader(props: LifeProps) {
  const { steps, cut, at } = props;
  const [open, setOpen] = useState<Open>();
  const [slot, setSlot] = useState<HTMLElement>();
  const button = useRef<HTMLButtonElement>(null);
  const id = useId();

  useEffect(() => {
    setSlot(button.current?.closest("section")?.querySelector<HTMLElement>("[data-life-slot]") ?? undefined);
    const read = () => {
      const h = lifeHash(location.hash);
      if (h) setOpen({ at: h.sha ? stepOf(steps, h.sha) : (at ?? 0), play: false, focus: false });
    };
    read();
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, [steps, at]);

  const close = useCallback(() => {
    setOpen(undefined);
    requestAnimationFrame(() => button.current?.focus());
  }, []);

  return (
    <>
      <button
        ref={button}
        type="button"
        className="btn btn-sm"
        style={open ? { gap: 7, borderColor: "var(--amber)", background: "color-mix(in srgb, var(--amber) 14%, var(--ink-2))" } : { gap: 7 }}
        aria-expanded={!!open}
        aria-controls={open ? id : undefined}
        onClick={() => (open ? close() : setOpen({ at: at ?? 0, play: at === undefined, focus: true }))}
      >
        <svg viewBox="0 0 16 16" aria-hidden="true" width="15" height="15" style={{ color: "var(--amber)", flex: "none" }}>
          <path d="M2 13.5h12M3.5 11V8M6.5 11V5.5M9.5 11V7M12.5 11V3" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" fill="none" />
        </svg>
        Its life{" "}
        <span style={{ color: open ? "var(--text-2)" : "var(--text-3)", fontWeight: 500 }}>{cut ? `latest ${steps.length} changes` : plural(steps.length, "change")}</span>
      </button>
      {open && slot && createPortal(<LifePlayer key={`${open.at}:${open.play}`} {...props} id={id} start={open.at} autoplay={open.play} focus={open.focus} onClose={close} />, slot)}
    </>
  );
}
