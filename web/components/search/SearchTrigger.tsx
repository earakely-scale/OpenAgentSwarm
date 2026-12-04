"use client";

import { usePathname } from "next/navigation";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ComponentType } from "react";
import { createPortal } from "react-dom";
import { useKeysOn, useShortcuts } from "@/components/keys/registry";
import pill from "@/components/pwa/Pill.module.css";
import s from "./Search.module.css";

type Palette = ComponentType<{ onClose: (went?: boolean) => void }>;

const load = () => import("./CommandPalette");
/** Fetches the palette ahead of a click, but not offline, where the fetch can only fail. */
const preload = () => {
  if (navigator.onLine) load().catch(() => {});
};
const Nothing: Palette = () => null;
/** How long the note that search needs a connection stays. */
const NOTE_MS = 5000;

/**
 * The header's search button, and ⌘K / Ctrl-K or / anywhere the header shows: each opens the command palette, loaded
 * on first use and drawn at the end of the body, above everything the page draws. Where the header is hidden (Watch,
 * an embed) the keys are left to the browser; a page with a search box of its own takes / for it.
 */
export function SearchTrigger() {
  const [open, setOpen] = useState(false);
  const [key, setKey] = useState("");
  const [note, setNote] = useState(false);
  const [tries, setTries] = useState(0);
  const [shown, setShown] = useState(true);
  const trigger = useRef<HTMLButtonElement>(null);
  const back = useRef<HTMLElement | null>(null);
  const isOpen = useRef(false);
  const path = usePathname();
  const on = useKeysOn();

  const show = useCallback(() => {
    if (!navigator.onLine) return setNote(true);
    setNote(false);
    back.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    isOpen.current = true;
    setOpen(true);
  }, []);
  /** Closes the palette; focus goes back where it was, or to this button if that is gone, unless the palette went to another page. */
  const close = useCallback((went?: boolean) => {
    isOpen.current = false;
    setOpen(false);
    if (!went) (back.current?.isConnected ? back.current : trigger.current)?.focus();
  }, []);

  // Offline the palette isn't fetched at all. One that still can't load (the site not answering, or a deploy took its
  // file away) closes and says why, and the next open tries again with a new lazy component: React keeps one's failure.
  const Palette = useMemo(
    () =>
      lazy<Palette>(() =>
        load().catch(() => {
          close();
          setNote(true);
          setTries((n) => n + 1);
          return { default: Nothing };
        }),
      ),
    [tries, close],
  );

  useEffect(() => {
    if (!note) return;
    const t = window.setTimeout(() => setNote(false), NOTE_MS);
    return () => window.clearTimeout(t);
  }, [note]);

  useEffect(() => setShown(!!trigger.current?.getClientRects().length), [path]);
  useShortcuts(
    shown
      ? [
          { keys: ["/"], does: "Search swarms, tasks, agents, code and pages", group: "site", run: () => (trigger.current?.getClientRects().length ? show() : false) },
          { keys: [key === "⌘K" ? "Meta+K" : "Control+K"], does: "The same search, from a field too", group: "site" },
        ]
      : [],
  );

  useEffect(() => {
    setKey(/Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent) ? "⌘K" : "Ctrl K");
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        if (!isOpen.current && !trigger.current?.getClientRects().length) return;
        e.preventDefault();
        if (isOpen.current) close();
        else show();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [show, close]);

  return (
    <>
      <button
        ref={trigger}
        type="button"
        className={s.trigger}
        onClick={show}
        onPointerEnter={preload}
        onFocus={preload}
        aria-keyshortcuts={on ? "/ Meta+K Control+K" : "Meta+K Control+K"}
        aria-haspopup="dialog"
      >
        <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true">
          <circle cx="8.5" cy="8.5" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.8" />
          <path d="M13 13l4 4" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
        <span className={s.label} aria-hidden="true">
          Search
        </span>
        <span className="sr-only">Search swarms, tasks, agents, files and messages</span>
        <kbd className={s.kbd} aria-hidden="true">
          {key}
        </kbd>
      </button>
      {open &&
        createPortal(
          <Suspense fallback={null}>
            <Palette onClose={close} />
          </Suspense>,
          document.body,
        )}
      {note &&
        createPortal(
          <p className={`${pill.pill} ${pill.text}`} role="status">
            Search needs a connection to the site. Try again once it&apos;s back.
          </p>,
          document.body,
        )}
    </>
  );
}
