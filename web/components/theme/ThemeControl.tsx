"use client";

import { useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { setStill, useKeptStill } from "@/lib/still";
import { applyTheme, choose, keptChoice, startTheme, THEME_KEY, type Choice } from "@/lib/theme";
import "../a11y/still.css";
import s from "./Theme.module.css";

const CHOICES: { value: Choice; label: string }[] = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

function onKept(cb: () => void) {
  const on = (e: StorageEvent) => (e.key === null || e.key === THEME_KEY) && cb();
  addEventListener("storage", on);
  addEventListener("oas:theme", cb);
  return () => {
    removeEventListener("storage", on);
    removeEventListener("oas:theme", cb);
  };
}

function Icon({ of }: { of: Choice }) {
  if (of === "light")
    return (
      <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">
        <circle cx="10" cy="10" r="3.6" fill="none" stroke="currentColor" strokeWidth="1.7" />
        <path
          d="M10 1.8v2.1M10 16.1v2.1M1.8 10h2.1M16.1 10h2.1M4.2 4.2l1.5 1.5M14.3 14.3l1.5 1.5M4.2 15.8l1.5-1.5M14.3 5.7l1.5-1.5"
          stroke="currentColor"
          strokeWidth="1.7"
          strokeLinecap="round"
        />
      </svg>
    );
  if (of === "dark")
    return (
      <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">
        <path d="M16.4 12.6A7 7 0 0 1 7.4 3.6a7 7 0 1 0 9 9Z" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinejoin="round" />
      </svg>
    );
  return (
    <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">
      <rect x="2.2" y="3.2" width="15.6" height="10.6" rx="2" fill="none" stroke="currentColor" strokeWidth="1.7" />
      <path d="M7 17h6M10 13.8V17" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
    </svg>
  );
}

function Check() {
  return (
    <svg className={s.check} viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path d="M3 8.5l3.2 3L13 4.8" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * The header's theme menu: follow the system's scheme, or keep light or dark, and hold the site still (lib/still.ts),
 * which a system's reduced motion already does. Its button shows the scheme the page is
 * in, from <html data-theme> in CSS, so it's right at the first paint; the menu marks the kept choice, which only the
 * browser knows. A page that fails or isn't found comes as an empty shell its client renders, where the head's script
 * never runs (a script React inserts doesn't): there the control starts the scheme itself, before the first paint.
 */
export function ThemeControl() {
  const kept = useSyncExternalStore(onKept, keptChoice, () => "system" as Choice);
  const still = useKeptStill();
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const id = useId();

  useLayoutEffect(() => {
    if (!document.documentElement.dataset.theme) startTheme(applyTheme);
  }, []);

  const items = () => [...(menu.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])];
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus();
  };

  useEffect(() => {
    if (!open) return;
    items()
      .find((el) => el.getAttribute("aria-checked") === "true")
      ?.focus();
    const away = (e: PointerEvent) => {
      if (!menu.current?.contains(e.target as Node) && !button.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [open]);

  const pick = (c: Choice) => {
    choose(c);
    close(true);
  };

  const onMenuKey = (e: KeyboardEvent) => {
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    const go = (i: number) => list[(i + list.length) % list.length]?.focus();
    if (e.key === "ArrowDown") go(at + 1);
    else if (e.key === "ArrowUp") go(at - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(list.length - 1);
    else if (e.key === "Escape") close(true);
    // Tab goes on from the button, the menu closing under it.
    else if (e.key === "Tab") return close(true);
    else return;
    e.preventDefault();
  };

  const onButtonKey = (e: KeyboardEvent) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    setOpen(true);
  };

  const label = CHOICES.find((c) => c.value === kept)!.label;
  return (
    <div className={s.theme}>
      <button
        ref={button}
        type="button"
        className={s.button}
        aria-label={`Theme: ${label}`}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={onButtonKey}
      >
        <span className={s.sun}>
          <Icon of="light" />
        </span>
        <span className={s.moon}>
          <Icon of="dark" />
        </span>
      </button>
      {open && (
        <div ref={menu} id={id} role="menu" aria-label="Theme" className={s.menu} onKeyDown={onMenuKey}>
          {CHOICES.map((c) => (
            <button key={c.value} type="button" role="menuitemradio" aria-checked={kept === c.value} tabIndex={-1} className={s.item} onClick={() => pick(c.value)}>
              <Icon of={c.value} />
              <span>{c.label}</span>
              <Check />
            </button>
          ))}
          <div role="group" aria-label="Motion" className={s.group}>
            <button
              type="button"
              role="menuitemcheckbox"
              aria-checked={still}
              aria-labelledby={`${id}-still-name`}
              aria-describedby={`${id}-still`}
              tabIndex={-1}
              className={s.item}
              onClick={() => {
                setStill(!still);
                close(true);
              }}
            >
              <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">
                <path d="M7 4.5v11M13 4.5v11" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
              </svg>
              <span>
                <span id={`${id}-still-name`}>Hold still</span>
                <small id={`${id}-still`} className={s.sub}>
                  no motion, no updating
                </small>
              </span>
              <Check />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
