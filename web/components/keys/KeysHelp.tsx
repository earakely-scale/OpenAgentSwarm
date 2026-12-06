"use client";

import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { ShortcutList, type Sections } from "./Caps";
import { setKeysOn, useKeysOn } from "./settings";
import s from "./Keys.module.css";

/** How long a row stays lit after its key is pressed in the help. */
const LIT_MS = 700;
/** The keys the help's list answers itself. */
const PAGE_KEYS = new Set(["Home", "End", "PageUp", "PageDown"]);

/**
 * The shortcuts that answer on this page, in a modal dialog: Escape or ? closes it and focus goes back where it was;
 * Tab stays inside. Focus starts on the list, so the arrow and page keys scroll it. A key pressed while it's open does
 * nothing but light the rows it answers, so a reader can try the keys before using them. Its switch turns the
 * single-key shortcuts off for good, or on again.
 */
export default function KeysHelp({ sections, onClose }: { sections: Sections; onClose: () => void }) {
  const on = useKeysOn();
  const panel = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const back = useRef<Element | null>(null);
  const downOnBackdrop = useRef(false);
  const [lit, setLit] = useState<{ ids: Set<string>; first?: string }>({ ids: new Set() });
  const id = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  useEffect(() => {
    back.current = document.activeElement;
    body.current?.focus();
    const was = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = was;
      const to = back.current;
      if (to instanceof HTMLElement && to.isConnected && to !== document.body) to.focus();
    };
  }, []);

  useEffect(() => {
    if (!lit.ids.size) return;
    const t = window.setTimeout(() => setLit({ ids: new Set() }), LIT_MS);
    return () => window.clearTimeout(t);
  }, [lit]);

  const all = sections.flatMap((g) => g.list);
  // Escape, ? and Tab are the help's, and nothing under it (a sheet, the galaxy) sees them.
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape" || e.key === "?" || e.key === "Tab") {
      e.preventDefault();
      e.stopPropagation();
      if (e.key !== "Tab") return closeRef.current();
      const els = [...(panel.current?.querySelectorAll<HTMLElement>("button, input, [data-keys-list]") ?? [])];
      const i = els.indexOf(document.activeElement as HTMLElement);
      els[i < 0 ? (e.shiftKey ? els.length - 1 : 0) : (i + (e.shiftKey ? els.length - 1 : 1)) % els.length]?.focus();
      return;
    }
    // The list scrolls itself for the keys that move by a page or to an end: Firefox on Linux leaves a focused region
    // where it is for them.
    const box = body.current;
    if (box && e.target === box && !e.ctrlKey && !e.metaKey && !e.altKey && PAGE_KEYS.has(e.key)) {
      e.preventDefault();
      const page = box.clientHeight * 0.9;
      box.scrollTo({ top: e.key === "Home" ? 0 : e.key === "End" ? box.scrollHeight : box.scrollTop + (e.key === "PageDown" ? page : -page) });
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey || e.key.length > 1) return;
    // On the switch or the close button, Space presses it rather than lighting a row.
    if (e.key === " " && e.target instanceof Element && e.target.closest("button, input")) return;
    const seq = lit.first ? `${lit.first} ${e.key}` : e.key;
    const hit = all.filter((x) => x.keys.includes(seq));
    const opens = all.filter((x) => x.keys.some((k) => k.startsWith(`${e.key} `)));
    if (hit.length) setLit({ ids: new Set(hit.map((x) => x.id)) });
    else if (opens.length) setLit({ ids: new Set(opens.map((x) => x.id)), first: e.key });
  };

  const ownKeys = sections.some((g) => g.kind === "page" || g.kind === "part");
  return (
    <div
      className={s.backdrop}
      onPointerDown={(e) => (downOnBackdrop.current = e.target === e.currentTarget)}
      onClick={(e) => downOnBackdrop.current && e.target === e.currentTarget && onClose()}
    >
      <div
        ref={panel}
        className={s.panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${id}-t`}
        aria-describedby={`${id}-d`}
        tabIndex={-1}
        data-keys-help=""
        onKeyDown={onKey}
      >
        <header className={s.head}>
          <div>
            <h2 id={`${id}-t`} className={s.title}>
              Keyboard shortcuts
            </h2>
            <p id={`${id}-d`} className={s.lede}>
              {on ? "Single keys, anywhere but in a field you're typing in. Press one here to see what it does." : "The single-key shortcuts are off: the keys below do nothing until you turn them on."}
            </p>
          </div>
          <button type="button" className={s.esc} onClick={onClose} aria-label="Close the shortcuts">
            esc
          </button>
        </header>
        <div ref={body} className={`${s.body}${on ? "" : ` ${s.off}`}`} tabIndex={0} role="region" aria-label="The shortcuts" data-keys-list="">
          <div className={s.cols}>
            {sections.map((g, i) => (
              <section key={g.title} className={s.group} aria-labelledby={`${id}-g${i}`}>
                <h3 id={`${id}-g${i}`} className={s.groupTitle}>
                  {g.title}
                </h3>
                {g.note && <p className={s.note}>{g.note}</p>}
                <ShortcutList list={g.list} lit={lit.ids} />
              </section>
            ))}
            <p className={`${s.note} ${s.usual}`}>
              {ownKeys ? "" : "This page has no shortcuts of its own. "}
              A slider, a calendar, a set of tabs or a menu takes the keys it usually does while it has focus: the arrows, Home and End.
            </p>
          </div>
        </div>
        <footer className={s.foot}>
          <label className={s.switch}>
            <input type="checkbox" role="switch" checked={on} onChange={(e) => setKeysOn(e.target.checked)} />
            <span className={s.track} aria-hidden="true" />
            Single-key shortcuts
          </label>
          <span className={s.footNote}>Turned off, they can&apos;t trip a speech or switch program. Search&apos;s ⌘K or Ctrl K, and the keys of a part of a page while it has focus, keep working.</span>
        </footer>
      </div>
    </div>
  );
}
