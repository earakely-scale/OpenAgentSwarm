"use client";

import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";

/** How long a mouse rests on a word before its sentence shows, and how long the sentence waits for the mouse to reach it. */
const REST_MS = 150;
const GRACE_MS = 200;
const GUTTER = 12;

/**
 * A word of the glossary, quietly underlined, its sentence shown on hover, focus and tap, with a link to its entry, in a
 * status region so a screen reader says it as it shows. The sentence isn't in the page until then, so the page's text
 * reads as written. Term places it.
 */
export function TermTip({ entry, children }: { entry: { id: string; word: string; says: string; href: string }; children: ReactNode }) {
  const id = useId();
  const word = useRef<HTMLButtonElement>(null);
  const tip = useRef<HTMLSpanElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const quiet = useRef(false);
  /** Shown while a mouse rests on it or it has keyboard focus, or pinned by a tap, a click or Enter until dismissed: only
   * a pinned sentence's link takes Tab, so tabbing through a paragraph stops once at each word. */
  const [open, setOpen] = useState<false | "rest" | "pinned">(false);
  const [at, setAt] = useState<CSSProperties>({ visibility: "hidden" });

  const later = (f: () => void, ms: number) => {
    clearTimeout(timer.current);
    timer.current = setTimeout(f, ms);
  };
  const close = () => {
    clearTimeout(timer.current);
    setOpen(false);
  };
  useEffect(() => () => clearTimeout(timer.current), []);

  useLayoutEffect(() => {
    if (!open) return setAt({ visibility: "hidden" });
    const place = () => {
      const w = word.current!.getBoundingClientRect();
      const box = tip.current!.getBoundingClientRect();
      const left = Math.max(GUTTER, Math.min(w.left + w.width / 2 - box.width / 2, innerWidth - GUTTER - box.width));
      const below = w.bottom + 8 + box.height <= innerHeight - GUTTER || w.top - 8 - box.height < GUTTER;
      setAt({ left, top: below ? w.bottom + 8 : w.top - 8 - box.height });
    };
    place();
    addEventListener("resize", place);
    return () => removeEventListener("resize", place);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => {
      if (!word.current?.parentElement?.contains(e.target as Node)) close();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      close();
      // Focus in the sentence's link goes back to the word, which then stays closed.
      if (word.current?.parentElement?.contains(document.activeElement) && document.activeElement !== word.current) {
        quiet.current = true;
        word.current.focus();
        quiet.current = false;
      }
    };
    addEventListener("scroll", close, { passive: true, capture: true });
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", key, true);
    return () => {
      removeEventListener("scroll", close, { capture: true });
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", key, true);
    };
  }, [open]);

  return (
    <span
      className="gloss-term"
      data-term={entry.id}
      onPointerEnter={(e) => {
        if (e.pointerType !== "mouse") return;
        if (open) clearTimeout(timer.current);
        else later(() => setOpen("rest"), REST_MS);
      }}
      // A mouse leaving lets go of a sentence it showed, not of one keyboard focus holds.
      onPointerLeave={(e) => e.pointerType === "mouse" && open !== "pinned" && document.activeElement !== word.current && later(close, GRACE_MS)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null) && open !== "pinned") close();
      }}
    >
      <button
        ref={word}
        type="button"
        className="gloss-word"
        aria-expanded={!!open}
        aria-controls={`${id}t`}
        onFocus={(e) => {
          if (quiet.current || !e.currentTarget.matches(":focus-visible")) return;
          // A close the mouse set going as it left the word, as another word's sentence came up under it, is let go.
          clearTimeout(timer.current);
          setOpen((o) => o || "rest");
        }}
        onClick={() => {
          clearTimeout(timer.current);
          setOpen((o) => (o === "pinned" ? false : "pinned"));
        }}
      >
        {children}
      </button>
      <span id={`${id}t`} role="status">
        {open && (
          <span ref={tip} className="gloss-tip" style={at}>
            <b>{entry.word}</b> {entry.says}{" "}
            <IntentLink href={entry.href} className="gloss-more" onClick={close} tabIndex={open === "pinned" ? undefined : -1}>
              In the glossary
            </IntentLink>
          </span>
        )}
      </span>
    </span>
  );
}
