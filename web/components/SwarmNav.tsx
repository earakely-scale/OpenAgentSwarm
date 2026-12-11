"use client";

import { usePathname } from "next/navigation";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { IntentLink } from "./IntentLink";
import { TabSearch } from "./nav/TabSearch";
import { useLiveCounts, type LiveCounts } from "./live/liveCounts";
import { useShowTabs } from "./search/shownTabs";
import { isAt } from "@/lib/swarmSections";
import st from "./SwarmNav.module.css";
import { NameBreak } from "@/components/a11y/NameBreak";

/** A tab and its count; `live` names the count a live page moves with what it streams. A section's tab names the
 * pages it holds, the first its own. */
export type Tab = { href: string; label: string; count?: number; live?: keyof Omit<LiveCounts, "swarm" | "entries">; pages?: string[] };

/** Where the search box shows beside the tabs; globals.css hides it below. */
const WIDE = "(min-width: 901px)";

/**
 * The tabs, by index, that go under a More button for the rest to fit in `room` beside it, given each tab's width:
 * those past the first that fit, but never the current one, which takes the place of as many before it as it needs.
 * None when every tab fits without the button.
 */
function overflowing(widths: number[], room: number, more: number, gap: number, current: number): number[] {
  const width = (ids: number[]) => ids.reduce((w, i) => w + widths[i], 0) + gap * Math.max(0, ids.length - 1);
  const all = widths.map((_, i) => i);
  if (width(all) <= room) return [];
  const budget = room - more - gap;
  const shown: number[] = [];
  for (const i of all) {
    if (width([...shown, i]) > budget) break;
    shown.push(i);
  }
  if (current >= 0 && !shown.includes(current)) {
    while (shown.length && width([...shown, current]) > budget) shown.pop();
    shown.push(current);
  }
  return all.filter((i) => !shown.includes(i));
}

/**
 * The swarm's sections; the one this page is in is marked. Where the search box shows, the tabs that don't fit beside
 * it go under More, so every section and the search stay in reach; on a narrow screen the tabs scroll instead, the
 * current one scrolled into view, with a fade where more hide. `swarm` and `entries` name the read of the index the
 * counts come from.
 */
export function SwarmNav({ base, tabs, swarm, entries }: { base: string; tabs: Tab[]; swarm: string; entries: number }) {
  const path = decodeURIComponent(usePathname() ?? "");
  const pagesOf = (t: Tab) => t.pages ?? [t.href];
  const here = (t: Tab) => pagesOf(t).some((h) => isAt(path, decodeURIComponent(h), decodeURIComponent(base)));
  /** The tab of the page open now, or of the section it is in. */
  const currentOf = (t: Tab) => (!here(t) ? undefined : isAt(path, decodeURIComponent(t.href), decodeURIComponent(base)) ? "page" : "true");
  const nav = useRef<HTMLElement>(null);
  const row = useRef<HTMLDivElement>(null);
  const more = useRef<HTMLDivElement>(null);
  const moreBtn = useRef<HTMLButtonElement>(null);
  const menuId = useId();
  const [edges, setEdges] = useState("");
  const [wide, setWide] = useState(false);
  /** The tabs under More, by index, and whether every tab shows for a moment to be measured: the menu keeps its links
   * meanwhile, so one with focus keeps it. */
  const [over, setOver] = useState<number[]>([]);
  const [measuring, setMeasuring] = useState(true);
  const [open, setOpen] = useState(false);
  useShowTabs(base, tabs.flatMap(pagesOf));
  const live = useLiveCounts(swarm, entries);
  const count = (t: Tab) => (t.count === undefined ? undefined : t.count + (live && t.live ? live[t.live] : 0));
  const current = tabs.findIndex(here);
  const text = tabs.map((t) => `${t.label} ${count(t) ?? ""}`).join("\n");

  useLayoutEffect(() => {
    const mq = window.matchMedia(WIDE);
    const on = () => setWide(mq.matches);
    on();
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);

  // What decides the fit changed: every tab shows and is measured again, before the browser paints.
  useLayoutEffect(() => setMeasuring(true), [wide, text, current]);
  useLayoutEffect(() => {
    if (!wide || !measuring) return;
    const widths = [...row.current!.children].map((a) => a.getBoundingClientRect().width);
    const gap = parseFloat(getComputedStyle(row.current!).columnGap) || 0;
    setOver(overflowing(widths, nav.current!.clientWidth - 1, more.current!.getBoundingClientRect().width, gap, current));
    setMeasuring(false);
  }, [wide, measuring, current]);
  useEffect(() => {
    if (!wide) return;
    const el = nav.current!;
    let width = el.clientWidth;
    // The window and the search box change the room; a font that loads late changes what the tabs need.
    const ro = new ResizeObserver(() => {
      if (el.clientWidth === width) return;
      width = el.clientWidth;
      setMeasuring(true);
    });
    ro.observe(el);
    const fonts = () => setMeasuring(true);
    document.fonts.addEventListener("loadingdone", fonts);
    return () => {
      ro.disconnect();
      document.fonts.removeEventListener("loadingdone", fonts);
    };
  }, [wide]);

  useEffect(() => setOpen(false), [path]);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => {
      if (!more.current?.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setOpen(false);
      moreBtn.current?.focus();
    };
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", key);
    };
  }, [open]);

  useEffect(() => {
    const el = row.current!;
    const update = () => {
      const left = el.scrollLeft > 4;
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 4;
      setEdges(`${left ? " more-left" : ""}${right ? " more-right" : ""}`);
    };
    const on = el.querySelector<HTMLElement>("a[aria-current]");
    if (on && (on.offsetLeft < el.scrollLeft || on.offsetLeft + on.offsetWidth > el.scrollLeft + el.clientWidth)) {
      el.scrollLeft = on.offsetLeft - (el.clientWidth - on.offsetWidth) / 2;
    }
    update();
    el.addEventListener("scroll", update, { passive: true });
    // Counts change on refresh, a Code tab appears, tabs go under More, a font loads: re-measure.
    const ro = new ResizeObserver(update);
    ro.observe(el);
    for (const c of el.children) ro.observe(c);
    return () => {
      el.removeEventListener("scroll", update);
      ro.disconnect();
    };
  }, [path, tabs.length]);

  const under = new Set(wide ? over : []);
  return (
    <div className={`swarm-tabs-bar ${st.bar}`}>
      <nav ref={nav} className={st.nav} aria-label="Swarm sections" data-swarm-nav="">
        <div ref={row} className={`tabs swarm-tabs ${st.tabs}${edges}`}>
          {tabs.map((t, i) => (
            <IntentLink
              key={t.href}
              href={t.href}
              className={under.has(i) && !measuring ? st.over : undefined}
              aria-current={currentOf(t)}
            >
              {t.label}
              {count(t) !== undefined && (
                <>
                  <NameBreak />
                  <span>{count(t)}</span>
                </>
              )}
            </IntentLink>
          ))}
        </div>
        {wide && (measuring || under.size > 0) && (
          <div
            ref={more}
            className={st.more}
            onBlur={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOpen(false);
            }}
          >
            <button ref={moreBtn} type="button" className={st.moreBtn} aria-expanded={open} aria-controls={menuId} onClick={() => setOpen((x) => !x)}>
              More
              <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
                <path d="M2 3.5l3 3 3-3" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </button>
            <ul id={menuId} className={st.menu} hidden={!open}>
              {tabs.map((t, i) =>
                under.has(i) ? (
                  <li key={t.href}>
                    <IntentLink href={t.href} onClick={() => setOpen(false)}>
                      {t.label}
                      {count(t) !== undefined && (
                        <span>
                          <NameBreak />
                          {count(t)}
                        </span>
                      )}
                    </IntentLink>
                  </li>
                ) : null,
              )}
            </ul>
          </div>
        )}
      </nav>
      <TabSearch action={`${base}/tasks`} />
    </div>
  );
}
