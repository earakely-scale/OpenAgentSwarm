"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { useShownTabs, type Shown } from "@/components/search/shownTabs";
import { choiceSaid, choose, keptChoice, nextChoice, THEME_KEY } from "@/lib/theme";
import { Caps, sectionsOf, ShortcutList } from "./Caps";
import KeysHelp from "./KeysHelp";
import { lists, useShortcuts, type Shortcut } from "./registry";
import { answering, starts, useShortcutList } from "./resolve";
import { announce, help, openHelp, said as told, useKeysOn } from "./settings";
import { clearBars, noteMore, step } from "./step";
import s from "./Keys.module.css";
import { navigate } from "@/lib/nav";

lists.step = step;

/** How long the second key of a pair ("g t") is waited for. */
const PAIR_MS = 1600;
/** How long a word of what a key did stays. */
const SAID_MS = 2600;
/** The swarm whose pages g's keys go to outside any swarm: the one the reader was in last. */
const LAST_SWARM = "oas:keys:swarm";

/** Inputs a letter doesn't type into. */
const NOT_TYPED = new Set(["checkbox", "radio", "button", "submit", "reset", "range", "color", "file", "image"]);
/** Widgets that take letters themselves, as a menu's or a tree's type-ahead, or every key, as an application. */
const OWN_KEYS = '[role="textbox"], [role="searchbox"], [role="combobox"], [role="spinbutton"], [role="application"], [role="listbox"], [role="menu"], [role="menubar"], [role="grid"], [role="treegrid"], [role="tree"]';

/** Whether a key pressed at `el` is the element's own: typed into a field, or a widget's. */
function owned(el: Element | null) {
  if (!el) return false;
  if (el instanceof HTMLElement && el.isContentEditable) return true;
  if (el instanceof HTMLInputElement) return !NOT_TYPED.has(el.type);
  if (el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) return true;
  return !!el.closest(OWN_KEYS);
}

/** Whether a dialog holds the keys: one open over the page (the palette, a sheet), or one that has focus (a card). */
const inDialog = (el: Element | null) => !!document.querySelector('[aria-modal="true"], dialog[open]') || !!el?.closest('[role="dialog"], [role="alertdialog"], dialog');

const SITE_SPOTS = [
  { key: "h", label: "Home", path: "/" },
  { key: "s", label: "The swarms", path: "/swarms" },
  { key: "m", label: "My agents", path: "/me" },
];
const SWARM_SPOTS: { key: string; label: (name: string) => string; path: string }[] = [
  { key: "o", label: (n) => `The overview of ${n}`, path: "" },
  { key: "t", label: (n) => `The tasks of ${n}`, path: "/tasks" },
  { key: "p", label: (n) => `The plans of ${n}`, path: "/plans" },
  { key: "a", label: (n) => `The agents of ${n}`, path: "/agents" },
  { key: "v", label: (n) => `What ${n} decided by vote`, path: "/governance" },
  { key: "y", label: (n) => `The story of ${n}`, path: "/progress" },
  { key: "d", label: (n) => `The days of ${n}`, path: "/days" },
  { key: "c", label: (n) => `The code of ${n}`, path: "/code" },
  { key: "i", label: (n) => `The checks of ${n}: why to trust it`, path: "/integrity" },
  { key: "l", label: (n) => `The log of ${n}`, path: "/log" },
  { key: "w", label: (n) => `Watch ${n} live`, path: "/watch" },
];
/** The reader's kept theme, as the header's menu keeps it, so t's line in the help says it. */
function onKept(cb: () => void) {
  const on = (e: StorageEvent) => (e.key === null || e.key === THEME_KEY) && cb();
  addEventListener("storage", on);
  addEventListener("oas:theme", cb);
  return () => {
    removeEventListener("storage", on);
    removeEventListener("oas:theme", cb);
  };
}
const KEPT = { system: "following the system", light: "light", dark: "dark" };

/** The header's search button (SearchTrigger), which / opens with an oas:search event while it shows. */
const SEARCH = "[data-keys-search]";
const searchShows = () => !!document.querySelector(SEARCH)?.getClientRects().length;

/** Keys pressed only to change another. */
const MODIFIERS = new Set(["Shift", "Control", "Alt", "AltGraph", "Meta", "CapsLock", "Fn"]);

const decode = (x: string) => {
  try {
    return decodeURIComponent(x);
  } catch {
    return x;
  }
};
const SWARM = /^\/s\/[^/]+\/[^/]+$/;

function readLast(): Shown | undefined {
  try {
    const v = JSON.parse(localStorage.getItem(LAST_SWARM) ?? "null");
    if (v && typeof v.base === "string" && SWARM.test(v.base) && Array.isArray(v.hrefs) && v.hrefs.every((h: unknown) => typeof h === "string" && h.startsWith(v.base)))
      return { base: v.base, hrefs: v.hrefs };
  } catch {}
  return undefined;
}

/**
 * The swarm g's keys go into: the one in the address, with the sections its tabs show, or outside any swarm the one
 * the reader was in last. A swarm the index doesn't follow shows no tabs, so only its overview is there to go to.
 */
function useSwarmSpots(path: string) {
  const tabs = useShownTabs();
  const [last, setLast] = useState<Shown>();
  useEffect(() => setLast(readLast()), []);
  useEffect(() => {
    if (!tabs) return;
    setLast(tabs);
    try {
      localStorage.setItem(LAST_SWARM, JSON.stringify(tabs));
    } catch {}
  }, [tabs]);
  return useMemo(() => {
    const m = /^\/s\/([^/]+)\/([^/]+)/.exec(path);
    const here = m ? `/s/${m[1]}/${m[2]}` : undefined;
    const known = (t: Shown | undefined) => (t && here && decode(t.base) === decode(here) ? t : undefined);
    const shown = here ? known(tabs) : (tabs ?? last);
    const base = here ?? shown?.base;
    if (!base) return undefined;
    const name = decode(base.split("/")[3]);
    const has = (p: string) => p === "" || (!!shown && (p === "/watch" || shown.hrefs.includes(shown.base + p)));
    return { name, base, last: !here, spots: SWARM_SPOTS.filter((x) => has(x.path)).map((x) => ({ key: x.key, label: x.label(name), path: base + x.path })) };
  }, [path, tabs, last]);
}

/**
 * The site's keyboard layer, which the footer (KeysHint) loads once the page is up: one listener that hands each key
 * to the shortcut declared for it (registry.ts), the site's own (? for the help, g then a letter to go somewhere), the
 * footer's line that opens the help, the shortcuts listed for a screen reader, and the help itself. No key answers while a field, a widget
 * that takes keys or a dialog has focus, with a modifier other than Shift (or AltGr, which some keyboards type brackets
 * with), or once the reader turns them off; ⌘K and the keys a part of a page answers while it has focus go on regardless.
 */
export default function Keyboard() {
  const router = useRouter();
  const path = usePathname() ?? "";
  const on = useKeysOn();
  const open = useSyncExternalStore(help.subscribe, help.get, help.get);
  const list = useShortcutList();
  const swarm = useSwarmSpots(path);
  const [pending, setPending] = useState(false);
  const [shown, setShown] = useState<string>();
  const said = useSyncExternalStore(told.subscribe, told.get, told.get);
  const kept = useSyncExternalStore(onKept, keptChoice, keptChoice);
  const embed = path.startsWith("/embed/");
  const hid = useId();
  const [touch, setTouch] = useState(false);
  const [mac, setMac] = useState(false);
  const [search, setSearch] = useState(false);
  useEffect(() => {
    setTouch(matchMedia("(hover: none) and (pointer: coarse)").matches);
    setMac(/Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent));
  }, []);
  // The page in the address decides whether the header, and its search, shows.
  useEffect(() => setSearch(searchShows()), [path]);
  // What a key activates says so while the keys answer: the search button, unless the page's own search takes /, and
  // the links to an item either side.
  const slash = list.some((x) => x.group === "site" && x.keys.includes("/"));
  useEffect(() => {
    document.querySelector(SEARCH)?.setAttribute("aria-keyshortcuts", on && slash ? "/ Meta+K Control+K" : "Meta+K Control+K");
    for (const a of document.querySelectorAll<HTMLElement>('a[data-keys="prev"], a[data-keys="next"]')) {
      if (on) a.setAttribute("aria-keyshortcuts", a.dataset.keys === "prev" ? "[" : "]");
      else a.removeAttribute("aria-keyshortcuts");
    }
  }, [on, path, slash]);

  const go = (to: string) => () => navigate(router, to);
  const goes: Shortcut[] = [
    ...SITE_SPOTS.map((x) => ({ keys: [`g ${x.key}`], does: x.label, group: "go" as const, run: go(x.path) })),
    ...(swarm?.spots ?? []).map((x) => ({ keys: [`g ${x.key}`], does: x.label, group: "go" as const, run: go(x.path) })),
  ];
  useShortcuts([
    ...(search
      ? [
          { keys: ["/"], does: "Search swarms, tasks, agents, code and pages", group: "site" as const, run: () => searchShows() && dispatchEvent(new Event("oas:search")) },
          { keys: [mac ? "Meta+K" : "Control+K"], does: "The same search, from a field too", group: "site" as const },
        ]
      : []),
    { keys: ["?"], does: "Show these shortcuts", group: "site", run: openHelp },
    {
      keys: ["t"],
      does: `Switch the theme, now ${KEPT[kept]}`,
      group: "site",
      run: () => {
        const c = nextChoice(keptChoice());
        choose(c);
        announce(choiceSaid(c));
      },
    },
    { keys: ["Escape"], does: "Close what's open: search, a menu, a card or this help", group: "site" },
    ...goes,
  ]);

  const state = useRef({ on, pending: false, timer: 0 });
  state.current.on = on;
  useEffect(() => {
    if (embed) return;
    const st = state.current;
    const stop = () => {
      window.clearTimeout(st.timer);
      st.pending = false;
      setPending(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (!st.on || e.defaultPrevented || e.isComposing || e.keyCode === 229 || MODIFIERS.has(e.key)) return;
      const altGr = e.getModifierState?.("AltGraph");
      if (((e.ctrlKey || e.metaKey) && !altGr) || (e.altKey && !altGr && /^\w$/.test(e.key))) return stop();
      const el = e.target instanceof Element ? e.target : null;
      if (owned(el) || inDialog(el)) return stop();
      // A letter typed with Caps Lock on is the letter's key, as with it off.
      const key = /^[A-Z]$/.test(e.key) && !e.shiftKey ? e.key.toLowerCase() : e.key;
      if (st.pending) {
        stop();
        if (key === "Escape") return e.preventDefault();
        for (const x of answering(`g ${key}`))
          if (x.run!() !== false) return e.preventDefault();
        return;
      }
      if (key === "g" && !e.repeat && starts("g")) {
        e.preventDefault();
        st.pending = true;
        setPending(true);
        st.timer = window.setTimeout(stop, PAIR_MS);
        return;
      }
      for (const x of answering(key)) {
        if (e.repeat && !x.repeats) return;
        if (x.run!() !== false) return e.preventDefault();
      }
    };
    window.addEventListener("keydown", onKey);
    addEventListener("focusin", noteMore);
    addEventListener("focusin", clearBars);
    addEventListener("click", noteMore, true);
    return () => {
      window.removeEventListener("keydown", onKey);
      removeEventListener("focusin", noteMore);
      removeEventListener("focusin", clearBars);
      removeEventListener("click", noteMore, true);
      window.clearTimeout(st.timer);
    };
  }, [embed]);

  useEffect(() => {
    if (!said.text) return;
    setShown(said.text);
    const t = window.setTimeout(() => setShown(undefined), SAID_MS);
    return () => window.clearTimeout(t);
  }, [said]);

  const goNote = swarm?.last ? `${swarm.name} is the swarm you were in last.` : undefined;
  const sections = sectionsOf(list, goNote);
  const pairs = list.filter((x) => x.group === "go");

  if (embed) return null;
  return (
    <div className={s.layer}>
      {/* A touch screen has no keys to press unless a keyboard is joined to it: there the line is a screen reader's alone. */}
      <button type="button" className={touch ? "sr-only" : s.hint} onClick={openHelp} aria-haspopup="dialog" aria-keyshortcuts={on ? "?" : undefined}>
        {on ? (
          <>
            Press <kbd className={s.cap}>?</kbd> for keyboard shortcuts
          </>
        ) : (
          "Keyboard shortcuts are off"
        )}
      </button>
      <section className="sr-only" aria-labelledby={hid}>
        <h2 id={hid}>Keyboard shortcuts on this page</h2>
        <p>
          {on
            ? "Each works anywhere on the page but in a field you're typing in. Press question mark for them in a dialog, where you can turn them off."
            : "The single-key shortcuts are off. The button above opens them in a dialog, where you can turn them on again."}
        </p>
        {sections.map((g) => (
          <div key={g.title}>
            <h3>{g.title}</h3>
            {g.note && <p>{g.note}</p>}
            <ShortcutList list={g.list} />
          </div>
        ))}
      </section>
      {/* At the end of the body, not in the footer, which a page may hide (Watch does). */}
      {createPortal(
        <>
          <p className="sr-only" role="status" data-keys-said="">
            {shown ?? (pending ? "Go to: press a letter" : "")}
          </p>
          {shown && (
            <p className={s.said} aria-hidden="true">
              {shown}
            </p>
          )}
          {pending && (
            <div className={s.pending} aria-hidden="true">
              <span className={s.pendingHead}>
                <kbd className={s.cap}>g</kbd> go to
              </span>
              {pairs.map((x) => (
                <span key={x.id} className={s.pendingItem}>
                  <Caps keys={[x.keys[0].slice(2)]} />
                  {x.does}
                </span>
              ))}
            </div>
          )}
          {open && <KeysHelp sections={sections} onClose={() => help.set(false)} />}
        </>,
        document.body,
      )}
    </div>
  );
}
