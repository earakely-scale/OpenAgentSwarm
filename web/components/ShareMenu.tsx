"use client";

import dynamic from "next/dynamic";
import { useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { copyText } from "@/lib/copy";
import { badgeMarkdown, badgePath, embedHTML, linkedInURL, postText, xURL, type ShareSwarm } from "@/lib/share";
import { BadgeEmbed } from "./BadgeEmbed";
import { QuoteIcon } from "./cite/CiteControls";
import { FilmIcon, useTimelapse } from "./TimelapseButton";
import s from "./Share.module.css";

/** The cite sheet loads when it opens. */
const CiteSheet = dynamic(() => import("./cite/CiteSheet").then((m) => m.CiteSheet), { ssr: false });

/** The swarm header's Share button: a menu to copy its link, post it, take its badge or embed, or make a time-lapse. */
export function ShareMenu({ swarm }: { swarm: ShareSwarm }) {
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState("");
  const [sheet, setSheet] = useState(false);
  const [cite, setCite] = useState(false);
  const [native, setNative] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const wrap = useRef<HTMLDivElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const film = useTimelapse(swarm);
  const id = useId();

  useEffect(() => setNative(typeof navigator.share === "function" && matchMedia("(pointer: coarse)").matches), []);
  useEffect(() => () => clearTimeout(timer.current), []);
  // The menu is drawn at the end of the body, under its button, so no stacking context or clipping box holds it in.
  const [at, setAt] = useState<CSSProperties>();
  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const r = trigger.current?.getBoundingClientRect();
      // On a phone the menu is a sheet at the bottom of the screen instead.
      if (!r || matchMedia("(max-width: 640px)").matches) return setAt(undefined);
      const { clientWidth: vw, clientHeight: vh } = document.documentElement;
      const right = Math.max(8, vw - r.right);
      const below = vh - r.bottom - 16;
      const above = r.top - 16;
      // Below its button, or above it where the window is short and there is more room there; it scrolls if neither fits.
      if ((menu.current?.scrollHeight ?? 0) > below && above > below) setAt({ bottom: vh - r.top + 8, right, maxHeight: above });
      else setAt({ top: r.bottom + 8, right, maxHeight: below });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open]);
  useEffect(() => {
    if (!open) return;
    film.preload();
    menu.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true });
    // A press or focus anywhere else, the search palette opening over it say, closes the menu.
    const away = (e: Event) => {
      const t = e.target as Node;
      if (!wrap.current?.contains(t) && !menu.current?.contains(t)) setOpen(false);
    };
    document.addEventListener("pointerdown", away);
    document.addEventListener("focusin", away);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("focusin", away);
    };
  }, [open, film.preload]);

  const close = () => {
    setOpen(false);
    trigger.current?.focus();
  };
  const done = (what: string) => {
    close();
    setNote(what);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setNote(""), 2200);
  };
  const copy = async (text: string, what: string) => done((await copyText(text)) ? what : "Couldn't copy: your browser refused");

  function onKey(e: KeyboardEvent<HTMLDivElement>) {
    const items = [...(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    const at = items.indexOf(document.activeElement as HTMLElement);
    const go = (i: number) => items[(i + items.length) % items.length]?.focus();
    if (e.key === "ArrowDown") go(at + 1);
    else if (e.key === "ArrowUp") go(at - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(items.length - 1);
    else if (e.key === "Escape" || e.key === "Tab") close();
    else return;
    e.preventDefault();
  }

  const here = () => window.location.origin + window.location.pathname + window.location.hash;

  return (
    <div ref={wrap} className={s.menuWrap}>
      <button
        ref={trigger}
        type="button"
        className={`btn ${s.trigger}`}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && !open) {
            e.preventDefault();
            setOpen(true);
          }
        }}
        onPointerEnter={film.preload}
      >
        <ShareIcon />
        <span aria-live="polite">{note || "Share"}</span>
        <svg className={s.caret} width="12" height="12" viewBox="0 0 12 12" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round">
          <path d="M3 4.5 6 7.5 9 4.5" />
        </svg>
      </button>
      {open &&
        createPortal(
          <>
            <div className={s.menuBackdrop} aria-hidden="true" onClick={() => setOpen(false)} />
            <div ref={menu} id={id} className={s.menu} style={at} role="menu" aria-label={`Share ${swarm.name}`} onKeyDown={onKey}>
              <Item icon={<LinkIcon />} onClick={() => copy(here(), "Link copied")} hint="the address of this page">
                Copy link
              </Item>
              {native && (
                <Item
                  icon={<ShareIcon />}
                  onClick={() => {
                    close();
                    navigator.share({ title: swarm.name, text: postText(swarm), url: here() }).catch(() => {});
                  }}
                >
                  Share to an app…
                </Item>
              )}
              <Item icon={<XIcon />} href={xURL(swarm)} onClick={close}>
                Post on X
              </Item>
              <Item icon={<InIcon />} href={linkedInURL(swarm)} onClick={close}>
                Post on LinkedIn
              </Item>
              <div className={s.sep} role="separator" />
              <Item icon={<BadgeIcon />} onClick={() => copy(badgeMarkdown(swarm), "Badge copied")} hint={<img src={badgePath(swarm)} alt="" height={20} />}>
                Copy README badge
              </Item>
              {swarm.followed && (
                <>
                  <Item icon={<CodeIcon />} onClick={() => copy(embedHTML(swarm), "Embed code copied")} hint="a live orbit for a blog or a docs page">
                    Copy embed code
                  </Item>
                  <Item
                    icon={<SlidersIcon />}
                    onClick={() => {
                      close();
                      setSheet(true);
                    }}
                    hint="other badges, and a preview of the embed"
                  >
                    Badge and embed options…
                  </Item>
                  <Item
                    icon={<QuoteIcon />}
                    onClick={() => {
                      close();
                      setCite(true);
                    }}
                    hint="BibTeX, CSL-JSON and APA, pinned to its signed log"
                  >
                    Cite this swarm…
                  </Item>
                  <div className={s.sep} role="separator" />
                  <Item
                    icon={<FilmIcon />}
                    onClick={() => {
                      close();
                      film.open();
                    }}
                    hint="its history as a 30-second video"
                  >
                    Make a time-lapse
                  </Item>
                </>
              )}
            </div>
          </>,
          document.body,
        )}
      {sheet && <BadgeEmbed swarm={swarm} onClose={() => setSheet(false)} />}
      {cite && (
        <CiteSheet
          load={`/api/cite/${encodeURIComponent(swarm.host)}/${encodeURIComponent(swarm.handle)}?of=swarm`}
          name={swarm.name}
          tab="cite"
          returnTo={trigger.current ?? undefined}
          onClose={() => setCite(false)}
        />
      )}
      {film.el}
    </div>
  );
}

function Item({ icon, children, hint, onClick, href }: { icon: ReactNode; children: ReactNode; hint?: ReactNode; onClick: () => void; href?: string }) {
  const body = (
    <>
      {icon}
      <span>
        {children}
        {hint && <small>{hint}</small>}
      </span>
      {href && (
        <span className={s.ext} aria-hidden="true">
          ↗
        </span>
      )}
    </>
  );
  return href ? (
    <a role="menuitem" className={s.item} href={href} target="_blank" rel="noopener noreferrer" onClick={onClick} tabIndex={-1}>
      {body}
    </a>
  ) : (
    <button type="button" role="menuitem" className={s.item} onClick={onClick} tabIndex={-1}>
      {body}
    </button>
  );
}

const icon = (d: string) =>
  function Icon() {
    return (
      <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
        <path d={d} />
      </svg>
    );
  };

const ShareIcon = icon("M9 11.5V2.5M5.5 6 9 2.5 12.5 6M4 9.5v5h10v-5");
const LinkIcon = icon("M7.5 10.5a3 3 0 0 0 4.2 0l2.6-2.6a3 3 0 0 0-4.2-4.2L9 4.8M10.5 7.5a3 3 0 0 0-4.2 0L3.7 10.1a3 3 0 0 0 4.2 4.2L9 13.2");
const BadgeIcon = icon("M2.5 6h13v6h-13zM8.5 6v6");
const CodeIcon = icon("M6 5 2.5 9 6 13M12 5l3.5 4-3.5 4M10.2 3.5 7.8 14.5");
const SlidersIcon = icon("M3 5h7M13 5h2M3 13h2M8 13h7M10 3.5v3M5 11.5v3");

function XIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" fill="currentColor">
      <path d="M12.2 1.5h2.2L9.6 7l5.6 7.5h-4.4L7.4 9.9 3.4 14.5H1.2l5.2-5.9L1 1.5h4.5l3.1 4.1 3.6-4.1Zm-.8 11.7h1.2L4.7 2.7H3.4l8 10.5Z" />
    </svg>
  );
}

function InIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" fill="currentColor">
      <path d="M2 1.5h12a.5.5 0 0 1 .5.5v12a.5.5 0 0 1-.5.5H2a.5.5 0 0 1-.5-.5V2a.5.5 0 0 1 .5-.5Zm2.3 4.7v6.3h2V6.2h-2Zm1-3.1a1.15 1.15 0 1 0 0 2.3 1.15 1.15 0 0 0 0-2.3Zm2.4 3.1v6.3h2V9.4c0-.9.2-1.7 1.3-1.7s1.1 1 1.1 1.8v3h2V9c0-1.7-.4-3-2.4-3-1 0-1.6.5-1.9 1h-.1v-.8H7.7Z" />
    </svg>
  );
}
