"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { IntentLink } from "@/components/IntentLink";
import { useShortcuts } from "@/components/keys/registry";
import { Sheet } from "@/components/Sheet";
import { declPath } from "@/lib/declPaths";
import { fileHref } from "@/lib/findPaths";
import { plural } from "@/lib/format";
import { inSlices, lineAt, takeOver, wrapRange, type TakenOver } from "@/lib/intelDom";
import { askIntel } from "@/lib/intelAsk";
import { byKeyboard, noteKeyJump, takeKeyJump } from "@/lib/intelJump";
import type { IntelSymbol, RefHit, References, Resolution, Symbols } from "@/lib/intelTypes";
import { DocText, FullName, Kind, MarkedLine, Signature, Where } from "./parts";
import s from "./CodeIntel.module.css";

type Props = { intel: Symbols; host: string; handle: string; repo: string; path: string };

/** A name the code shows linked: a use (its entry of uses) or a declaration's own name (its entry of symbols). */
type Placed = { el: HTMLElement; line: number; col: number; use?: number; sym?: number };

type RefsState = { sym: IntelSymbol; state: "loading" | "ok" | "missing" | "error"; data?: References; more?: boolean };

/** The code's own keys, which answer while one of its names has focus (its handler below), listed in the help. */
const IN_CODE = "In the code, on a linked name";
const CODE_KEYS = [
  { keys: ["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"], does: "Move between the code's linked names", where: IN_CODE },
  { keys: ["Home", "End"], does: "The first or the last linked name", where: IN_CODE },
  { keys: ["Enter"], does: "Go to what the name means, or list a declaration's uses", where: IN_CODE },
  { keys: ["r"], does: "List the uses of what the name means", where: IN_CODE },
  { keys: ["Escape"], does: "Close the name's card", where: IN_CODE },
];

/** What the outline draws at first; the rest come with a button, or a filter. */
const OUTLINE_SHOWN = 400;

/** A dotted name's last part, where a declaration's own name links: double_eq of Box.double_eq. */
const lastPartAt = (name: string) => (name.includes("«") ? 0 : name.lastIndexOf(".") + 1);

/**
 * Where a jump to a line lands among the linked names: the one at its column, else the declaration's own name there,
 * else the line's first, else the first after it; the file's first for a jump to no line.
 */
function landing(list: Placed[], line?: number, col?: number) {
  if (line === undefined) return list[0];
  return (
    list.find((q) => q.line === line && q.col === col) ??
    list.find((q) => q.line === line && q.sym !== undefined) ??
    list.find((q) => q.line >= line) ??
    list[0]
  );
}

/**
 * A file's code made navigable: its names linked to where they are declared, a card on hover or focus with each
 * one's signature and doc comment, its outline with the declaration being read marked, and a declaration's uses
 * across the repository, from what the index's code navigation answered for the file (CodeIntelLoader).
 */
export function CodeIntel({ intel, host, handle, repo, path }: Props) {
  const router = useRouter();
  const [current, setCurrent] = useState(-1);
  const [card, setCard] = useState<{ p: Placed; pinned: boolean }>();
  const [refs, setRefs] = useState<RefsState>();
  const [wide, setWide] = useState<boolean>();
  const [sheet, setSheet] = useState<"outline" | "refs">();
  const placed = useRef<Placed[]>([]);
  const byEl = useRef(new Map<HTMLElement, Placed>());
  const taken = useRef<TakenOver>(undefined);
  const cardRef = useRef<HTMLDivElement>(null);
  const timers = useRef<{ show?: ReturnType<typeof setTimeout>; hide?: ReturnType<typeof setTimeout> }>({});
  const touch = useRef(false);
  const refsHead = useRef<HTMLHeadingElement>(null);
  /** The name the references were asked from, where focus goes back when they close. */
  const opener = useRef<HTMLElement>(undefined);
  const cardId = useId();
  const keysId = useId();
  useShortcuts(CODE_KEYS);

  useEffect(() => {
    const mq = matchMedia("(min-width: 1000px)");
    const on = () => setWide(mq.matches);
    on();
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);

  const hrefOf = useCallback(
    (sym: IntelSymbol) => (sym.path === path ? `#L${sym.head}` : fileHref({ host, handle }, repo, sym.path, sym.kind === "module" ? undefined : sym.head)),
    [host, handle, repo, path],
  );

  /** What a name means, the likeliest first: a namespace's own file before the others that open it. */
  const targetsOf = useCallback(
    (r: Resolution) => {
      const list = [...(r.symbols ?? []).map((i) => intel.symbols[i]), ...(r.elsewhere ?? []).map((i) => intel.elsewhere[i])].filter(Boolean);
      if (r.how === "namespace") {
        const own = (x: IntelSymbol) => x.path === `${x.full.replaceAll(".", "/")}.lean`;
        list.sort((a, b) => Number(own(b)) - Number(own(a)));
      }
      return list;
    },
    [intel],
  );

  /** The innermost declaration or namespace each line is in, for the outline's mark. */
  const owner = useMemo(() => {
    const out = new Int32Array(intel.lines + 2).fill(-1);
    intel.symbols.forEach((sym, i) => {
      for (let l = sym.line; l <= Math.min(sym.end, intel.lines); l++) {
        const o = out[l];
        if (o < 0 || (intel.symbols[o].depth ?? 0) <= (sym.depth ?? 0)) out[l] = i;
      }
    });
    return out;
  }, [intel]);

  const hide = useCallback(() => {
    clearTimeout(timers.current.show);
    setCard(undefined);
  }, []);

  /** The keyboard's place moved to the name a jump landed on: the code's one Tab stop, focused. */
  const land = useCallback((line?: number, col?: number) => {
    const list = placed.current;
    const p = landing(list, line, col);
    if (!p) return;
    for (const q of list) if (q.el.tabIndex === 0 && q !== p) q.el.tabIndex = -1;
    p.el.tabIndex = 0;
    p.el.focus({ preventScroll: true });
  }, []);

  /** Where a name means goes: this file's line by its hash, another file by the router, the keyboard's place with it. */
  const goTo = useCallback(
    (sym: IntelSymbol, key: boolean, hashDone: boolean) => {
      const href = hrefOf(sym);
      hide();
      const line = sym.kind === "module" ? undefined : sym.head;
      if (href.startsWith("#")) {
        if (!hashDone) location.hash = href;
        if (key) requestAnimationFrame(() => land(line));
        return;
      }
      if (key) noteKeyJump(host, handle, repo, sym.path, line);
      router.push(href);
    },
    [hrefOf, hide, land, host, handle, repo, router],
  );

  const show = useCallback((p: Placed, pinned: boolean) => {
    clearTimeout(timers.current.hide);
    setCard((c) => ({ p, pinned: pinned || (c?.p === p && c.pinned) }));
  }, []);

  // The name a card is for is marked open, and described by the card.
  const cardNow = useRef(card);
  useEffect(() => {
    cardNow.current = card;
    if (!card) return;
    const el = card.p.el;
    el.setAttribute("data-open", "");
    el.setAttribute("aria-describedby", cardId);
    return () => {
      el.removeAttribute("data-open");
      el.removeAttribute("aria-describedby");
    };
  }, [card, cardId]);

  const openRefs = useCallback(
    (sym: IntelSymbol, focus: boolean, from?: HTMLElement) => {
      opener.current = from ?? cardNow.current?.p.el;
      // Focus leaves the card for its name before the card goes, so the sheet a phone opens next gives it back there.
      if (cardRef.current?.contains(document.activeElement)) opener.current?.focus({ preventScroll: true });
      hide();
      setRefs({ sym, state: "loading" });
      if (!matchMedia("(min-width: 1000px)").matches) setSheet("refs");
      const q = new URLSearchParams({ op: "references", in: `${host}/${handle}`, repo, name: sym.full, path: sym.path, limit: "500" });
      askIntel<References>(q)
        .then((a) =>
          setRefs((cur) =>
            cur?.sym !== sym ? cur : a.state === "ok" ? { sym, state: "ok", data: a.data } : { sym, state: a.state === "missing" ? "missing" : "error" },
          ),
        )
        .catch(() => setRefs((cur) => (cur?.sym === sym ? { sym, state: "error" } : cur)));
      if (focus) requestAnimationFrame(() => refsHead.current?.focus());
    },
    [host, handle, repo, hide],
  );

  /** Back to the name the references were asked from, made the code's Tab stop again. */
  const backToOpener = useCallback(() => {
    const el = opener.current;
    if (!el?.isConnected) return;
    for (const q of placed.current) if (q.el.tabIndex === 0 && q.el !== el) q.el.tabIndex = -1;
    el.tabIndex = 0;
    el.focus({ preventScroll: true });
  }, []);

  const moreRefs = useCallback(() => {
    if (!refs?.data?.cursor) return;
    const { sym, data } = refs;
    setRefs({ ...refs, more: true });
    const q = new URLSearchParams({ op: "references", in: `${host}/${handle}`, repo, name: sym.full, path: sym.path, limit: "500", cursor: data.cursor! });
    askIntel<References>(q)
      .then((a) =>
        setRefs((cur) => (cur?.sym !== sym ? cur : a.state === "ok" ? { sym, state: "ok", data: { ...a.data, hits: [...data.hits, ...a.data.hits] } } : { ...cur, more: false })),
      )
      .catch(() => setRefs((cur) => (cur?.sym === sym ? { ...cur, more: false } : cur)));
  }, [refs, host, handle, repo]);

  // The code: a copy shown in the original's place, its names linked a slice at a time.
  useLayoutEffect(() => {
    const root = document.querySelector<HTMLElement>("[data-intel-code]");
    const t = root ? takeOver(root) : undefined;
    if (!t) return;
    taken.current = t;
    const list: Placed[] = [];
    const map = byEl.current;
    type Job = { line: number; col: number; run: () => void };
    const jobs: Job[] = [];
    intel.uses.forEach(([line, col, len, r], i) => {
      jobs.push({
        line,
        col,
        run: () => {
          const res = intel.resolved[r];
          const el = t.lines[line - 1];
          const to = res && targetsOf(res);
          if (!el || !to?.length) return;
          const a = wrapRange(el, col, len, res.name, () => {
            const a = document.createElement("a");
            a.className = `${s.use}${res.sure ? "" : ` ${s.maybe}`}`;
            a.href = hrefOf(to[0]);
            a.tabIndex = -1;
            a.dataset.ci = String(i);
            a.setAttribute("aria-keyshortcuts", "R");
            return a;
          });
          if (a) list.push({ el: a, line, col, use: i });
        },
      });
    });
    intel.symbols.forEach((sym, i) => {
      if (!sym.col || !sym.name || sym.kind === "namespace") return;
      const skip = lastPartAt(sym.name);
      const own = sym.name.slice(skip);
      const col = sym.col + skip;
      jobs.push({
        line: sym.head,
        col,
        run: () => {
          const el = t.lines[sym.head - 1];
          const b = el && wrapRange(el, col, own.length, own, () => {
            const b = document.createElement("button");
            b.type = "button";
            b.className = s.defName;
            b.tabIndex = -1;
            b.dataset.cs = String(i);
            b.setAttribute("aria-label", `${own}: its references`);
            b.setAttribute("aria-keyshortcuts", "R");
            return b;
          });
          if (b) list.push({ el: b, line: sym.head, col, sym: i });
        },
      });
    });
    jobs.sort((a, b) => a.line - b.line || a.col - b.col);
    const stop = inSlices(
      jobs,
      (j) => j.run(),
      () => {
        list.sort((a, b) => a.line - b.line || a.col - b.col);
        for (const p of list) map.set(p.el, p);
        placed.current = list;
        const jump = takeKeyJump(host, handle, repo, path);
        const stop = jump ? landing(list, jump.line, jump.col) : list[0];
        if (!stop) return;
        stop.el.tabIndex = 0;
        if (jump) stop.el.focus({ preventScroll: true });
      },
    );
    return () => {
      stop();
      map.clear();
      placed.current = [];
      taken.current = undefined;
      t.restore();
    };
  }, [intel, targetsOf, hrefOf, host, handle, repo, path]);

  // What the code's names do: hover and focus show their card, a click goes or asks, arrows move between them.
  useEffect(() => {
    const t = taken.current;
    if (!t) return;
    const pre = t.pre;
    const at = (e: Event) => {
      const el = (e.target as Element | null)?.closest?.("[data-ci],[data-cs]") as HTMLElement | null;
      return el ? byEl.current.get(el) : undefined;
    };
    const resOf = (p: Placed) => (p.use !== undefined ? intel.resolved[intel.uses[p.use][3]] : undefined);
    const makeStop = (p: Placed) => {
      for (const q of placed.current) if (q.el.tabIndex === 0 && q !== p) q.el.tabIndex = -1;
      p.el.tabIndex = 0;
    };
    const onDown = (e: PointerEvent) => {
      touch.current = e.pointerType === "touch";
    };
    const onOver = (e: PointerEvent) => {
      const p = at(e);
      if (!p || e.pointerType === "touch") return;
      clearTimeout(timers.current.hide);
      clearTimeout(timers.current.show);
      timers.current.show = setTimeout(() => show(p, false), cardRef.current ? 80 : 320);
    };
    const onOut = (e: PointerEvent) => {
      const p = at(e);
      if (!p || p.el.contains(e.relatedTarget as Node | null)) return;
      clearTimeout(timers.current.show);
      timers.current.hide = setTimeout(() => {
        const c = cardNow.current;
        if (c && !c.pinned && document.activeElement !== c.p.el) hide();
      }, 220);
    };
    const onFocusIn = (e: FocusEvent) => {
      const p = at(e);
      if (!p) return;
      makeStop(p);
      if (!touch.current) show(p, false);
    };
    const onFocusOut = (e: FocusEvent) => {
      const p = at(e);
      if (!p || cardRef.current?.contains(e.relatedTarget as Node | null)) return;
      const c = cardNow.current;
      if (c && c.p === p && !c.pinned) hide();
    };
    const onClick = (e: MouseEvent) => {
      const p = at(e);
      if (!p || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      if (p.sym !== undefined) {
        e.preventDefault();
        openRefs(intel.symbols[p.sym], byKeyboard(e), p.el);
        return;
      }
      const res = resOf(p);
      const to = res ? targetsOf(res) : [];
      if (!to.length) return;
      const c = cardNow.current;
      if ((touch.current || to.length > 1) && !(c?.p === p && c.pinned)) {
        e.preventDefault();
        show(p, true);
        if (to.length > 1) requestAnimationFrame(() => cardRef.current?.querySelector<HTMLElement>("a")?.focus());
        return;
      }
      const hash = hrefOf(to[0]).startsWith("#");
      if (!hash) e.preventDefault();
      goTo(to[0], byKeyboard(e), hash);
    };
    const onKey = (e: KeyboardEvent) => {
      const p = at(e);
      if (!p || e.metaKey || e.ctrlKey || e.altKey) return;
      const list = placed.current;
      const i = list.indexOf(p);
      let next: Placed | undefined;
      switch (e.key) {
        case "ArrowRight":
          next = list[i + 1];
          break;
        case "ArrowLeft":
          next = list[i - 1];
          break;
        case "ArrowDown":
        case "ArrowUp": {
          const down = e.key === "ArrowDown";
          let j = i;
          while (list[j] && list[j].line === p.line) j += down ? 1 : -1;
          const line = list[j]?.line;
          if (line === undefined) break;
          next = list
            .filter((q) => q.line === line)
            .reduce((best, q) => (Math.abs(q.col - p.col) < Math.abs(best.col - p.col) ? q : best));
          break;
        }
        case "Home":
          next = list[0];
          break;
        case "End":
          next = list[list.length - 1];
          break;
        case "r":
        case "R": {
          e.preventDefault();
          const res = resOf(p);
          const sym = p.sym !== undefined ? intel.symbols[p.sym] : res && targetsOf(res).find((x) => x.kind !== "namespace" && x.kind !== "module");
          if (sym) openRefs(sym, true, p.el);
          return;
        }
        case "Escape":
          hide();
          return;
        default:
          return;
      }
      e.preventDefault();
      if (!next) return;
      makeStop(next);
      next.el.focus({ preventScroll: true });
      next.el.scrollIntoView({ block: "nearest", inline: "nearest" });
    };
    pre.addEventListener("pointerdown", onDown);
    pre.addEventListener("pointerover", onOver);
    pre.addEventListener("pointerout", onOut);
    pre.addEventListener("focusin", onFocusIn);
    pre.addEventListener("focusout", onFocusOut);
    pre.addEventListener("click", onClick);
    pre.addEventListener("keydown", onKey);
    return () => {
      pre.removeEventListener("pointerdown", onDown);
      pre.removeEventListener("pointerover", onOver);
      pre.removeEventListener("pointerout", onOut);
      pre.removeEventListener("focusin", onFocusIn);
      pre.removeEventListener("focusout", onFocusOut);
      pre.removeEventListener("click", onClick);
      pre.removeEventListener("keydown", onKey);
    };
  }, [intel, show, hide, openRefs, targetsOf, goTo]);

  // The declaration being read: the one the line a link marked is in while it shows, else the innermost one a little
  // above the screen's middle.
  useEffect(() => {
    let frame = 0;
    const read = () => {
      frame = 0;
      const lines = taken.current?.lines;
      if (!lines) return;
      const marked = taken.current?.pre.querySelector<HTMLElement>("[data-line-target]");
      const r = marked?.getBoundingClientRect();
      const at = r && r.bottom > 0 && r.top < innerHeight ? Number(marked!.id.slice(1)) : lineAt(lines, innerHeight * 0.45);
      setCurrent(owner[at] ?? -1);
    };
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(read);
    };
    read();
    addEventListener("scroll", onScroll, { passive: true });
    addEventListener("resize", onScroll);
    return () => {
      cancelAnimationFrame(frame);
      removeEventListener("scroll", onScroll);
      removeEventListener("resize", onScroll);
    };
  }, [intel, owner]);

  // The card stays by its name: placed below it, or above where the screen has no room, and gone once it scrolls off.
  const [pos, setPos] = useState<{ top: number; left: number }>();
  useLayoutEffect(() => {
    if (!card) return;
    const place = () => {
      const r = card.p.el.getBoundingClientRect();
      const c = cardRef.current;
      if (!c) return;
      if (r.bottom < 0 || r.top > innerHeight) {
        hide();
        return;
      }
      const h = c.offsetHeight;
      const w = c.offsetWidth;
      const gutter = 16;
      const below = r.bottom + 6;
      const top = below + h > innerHeight - gutter && r.top - 6 - h > gutter ? r.top - 6 - h : below;
      const left = Math.max(gutter, Math.min(r.left - 12, innerWidth - w - gutter));
      setPos({ top, left });
    };
    place();
    addEventListener("scroll", place, { passive: true });
    addEventListener("resize", place);
    return () => {
      removeEventListener("scroll", place);
      removeEventListener("resize", place);
    };
  }, [card, hide]);

  // Escape closes any card, one the pointer opened too (WCAG 1.4.13), and gives focus back to its name if it was in
  // the card; a click away closes a pinned one.
  useEffect(() => {
    if (!card) return;
    const away = (e: PointerEvent) => {
      if (!cardRef.current?.contains(e.target as Node) && !card.p.el.contains(e.target as Node)) hide();
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const inside = cardRef.current?.contains(document.activeElement);
      hide();
      if (inside) card.p.el.focus();
    };
    if (card.pinned) document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [card, hide]);

  // The code, a group a screen reader names on the way in, says how its keys work to whoever can't see a card's hint.
  useEffect(() => {
    const pre = taken.current?.pre;
    if (!pre) return;
    pre.setAttribute("role", "group");
    pre.setAttribute("aria-label", "The code, its names linked");
    pre.setAttribute("aria-describedby", keysId);
    return () => {
      pre.removeAttribute("role");
      pre.removeAttribute("aria-label");
      pre.removeAttribute("aria-describedby");
    };
  }, [intel, keysId]);

  if (wide === undefined) return null;

  const cardView = card && (
    <IntelCard
      ref={cardRef}
      id={cardId}
      intel={intel}
      p={card.p}
      path={path}
      pinned={card.pinned}
      style={pos ? { top: pos.top, left: pos.left } : { visibility: "hidden", top: 0, left: 0 }}
      targetsOf={targetsOf}
      hrefOf={hrefOf}
      pageOf={(sym) => declPath({ host, handle }, repo, sym.full)}
      onEnter={() => clearTimeout(timers.current.hide)}
      onLeave={() => {
        if (!card.pinned) timers.current.hide = setTimeout(hide, 220);
      }}
      onGo={(sym, key) => goTo(sym, key, false)}
      onRefs={(sym) => openRefs(sym, true)}
      onTabOut={() => {
        hide();
        card.p.el.focus();
      }}
    />
  );
  const refsView = refs && (
    <RefsPanel
      refs={refs}
      path={path}
      inSheet={!wide}
      headRef={refsHead}
      fileOf={(p, line) => fileHref({ host, handle }, repo, p, line)}
      onAway={(h) => noteKeyJump(host, handle, repo, h.path, h.line, h.col)}
      onClose={() => {
        setRefs(undefined);
        if (sheet === "refs") setSheet(undefined);
        requestAnimationFrame(backToOpener);
      }}
      onMore={moreRefs}
      onPick={() => setSheet(undefined)}
    />
  );
  const outlineView = <Outline intel={intel} current={current} inSheet={!wide} onPick={() => setSheet(undefined)} />;

  return (
    <>
      {wide ? (
        <>
          {refsView && <section className={`card ${s.refs}`}>{refsView}</section>}
          <nav className={`card ${s.panel}`} aria-label="Outline">
            {outlineView}
          </nav>
        </>
      ) : (
        <>
          {createPortal(
            <button type="button" className={s.fab} aria-haspopup="dialog" aria-expanded={sheet === "outline"} onClick={() => setSheet("outline")}>
              <svg className={s.fabIcon} viewBox="0 0 16 16" aria-hidden="true">
                <path d="M2 3h12M5 8h9M5 13h9" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" fill="none" />
              </svg>
              Outline <span className={s.fabCount}>{intel.symbols.length}</span>
            </button>,
            document.body,
          )}
          {sheet && (
            <Sheet
              title={sheet === "refs" && refs ? `References to ${refs.sym.name || refs.sym.full}` : "Outline"}
              onClose={() => setSheet(undefined)}
              returnTo={sheet === "refs" ? opener.current : undefined}
            >
              <div className={s.sheetBody}>
                {sheet === "refs" && refsView ? (
                  <>
                    {refsView}
                    <button type="button" className={`btn btn-sm ${s.more}`} onClick={() => setSheet("outline")}>
                      The file&apos;s outline
                    </button>
                  </>
                ) : (
                  <>
                    {refs && (
                      <button type="button" className={`btn btn-sm ${s.toRefs}`} onClick={() => setSheet("refs")}>
                        References to {refs.sym.name || refs.sym.full}
                      </button>
                    )}
                    <nav aria-label="Outline">{outlineView}</nav>
                  </>
                )}
              </div>
            </Sheet>
          )}
        </>
      )}
      {cardView && createPortal(cardView, document.body)}
      <p id={keysId} className={s.sr}>
        Arrow keys move between the code&apos;s linked names; Enter goes to what one means, or lists a declaration&apos;s uses; R lists the uses
        of what it means; Escape closes its card.
      </p>
    </>
  );
}

/** The file's namespaces and declarations, nested, the one being read marked, each a link to its line. */
function Outline({ intel, current, inSheet, onPick }: { intel: Symbols; current: number; inSheet: boolean; onPick: () => void }) {
  const [filter, setFilter] = useState("");
  const [all, setAll] = useState(false);
  const list = useRef<HTMLOListElement>(null);
  // The first OUTLINE_SHOWN, and past them the few around the one being read, so it is always marked.
  const near = current >= OUTLINE_SHOWN ? Math.floor(current / 40) * 40 : -1;
  const [shown, found] = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const items = intel.symbols.map((sym, i) => ({ sym, i, gap: false })).filter((x) => !f || x.sym.full.toLowerCase().includes(f));
    if (f) return [items.slice(0, OUTLINE_SHOWN), items.length];
    if (all || items.length <= OUTLINE_SHOWN) return [items, items.length];
    const head = items.slice(0, OUTLINE_SHOWN);
    if (near < 0) return [head, items.length];
    const from = Math.max(OUTLINE_SHOWN, near - 20);
    return [[...head, ...items.slice(from, near + 60).map((x, k) => (k === 0 && from > OUTLINE_SHOWN ? { ...x, gap: true } : x))], items.length];
  }, [intel, filter, all, near]);

  // The marked one kept in view inside the list, never by scrolling the page.
  useEffect(() => {
    const ol = list.current;
    const el = ol?.querySelector<HTMLElement>("[aria-current]");
    if (!ol || !el || ol.scrollHeight <= ol.clientHeight) return;
    const top = el.offsetTop - ol.offsetTop;
    if (top < ol.scrollTop + 8 || top + el.offsetHeight > ol.scrollTop + ol.clientHeight - 8) ol.scrollTop = top - ol.clientHeight / 3;
  }, [current]);

  const onKey = (e: ReactKeyboardEvent<HTMLOListElement>) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "Home" && e.key !== "End") return;
    const links = [...(list.current?.querySelectorAll<HTMLAnchorElement>("a") ?? [])];
    const i = links.indexOf(document.activeElement as HTMLAnchorElement);
    const j = e.key === "Home" ? 0 : e.key === "End" ? links.length - 1 : i + (e.key === "ArrowDown" ? 1 : -1);
    if (!links[j]) return;
    e.preventDefault();
    links[j].focus();
  };

  if (!intel.symbols.length) {
    return (
      <>
        <div className={s.head}>
          <h2 className={s.title}>Outline</h2>
        </div>
        <p className={s.empty}>This file declares nothing.</p>
      </>
    );
  }
  return (
    <>
      {!inSheet && (
        <div className={s.head}>
          <h2 className={s.title}>Outline</h2>
          <span className={s.count}>{intel.symbols.length.toLocaleString("en-US")}</span>
          {intel.uses.length > 0 && <span className={s.hint}>{plural(intel.uses.length, "name")} linked</span>}
        </div>
      )}
      {intel.symbols.length > 12 && (
        <input
          className={s.filter}
          type="search"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder={`Filter ${plural(intel.symbols.length, "declaration")}`}
          aria-label="Filter the outline"
          spellCheck={false}
        />
      )}
      <ol className={s.list} ref={list} onKeyDown={onKey}>
        {shown.map(({ sym, i, gap }) => (
          <li key={i} className={gap ? s.gap : undefined}>
            <a
              href={`#L${sym.head}`}
              className={s.item}
              style={{ "--d": filter ? 0 : Math.min(sym.depth ?? 0, 6) } as React.CSSProperties}
              aria-current={i === current ? "location" : undefined}
              onClick={onPick}
            >
              <span aria-hidden="true" />
              <Kind kind={sym.kind} />
              <span className={s.itemName}>{sym.name || "(anonymous)"}</span>
              <span className={s.itemLine}>
                <span className={s.sr}> line </span>
                {sym.head.toLocaleString("en-US")}
              </span>
            </a>
          </li>
        ))}
      </ol>
      {!filter && !all && intel.symbols.length > OUTLINE_SHOWN && (
        <button type="button" className={s.showAll} onClick={() => setAll(true)}>
          Show all {intel.symbols.length.toLocaleString("en-US")} →
        </button>
      )}
      {filter && !shown.length && (
        <p className={s.empty} aria-hidden="true">
          No declaration&apos;s name holds that.
        </p>
      )}
      {intel.symbols.length > 12 && (
        <p className={s.sr} role="status">
          {filter.trim() ? (found ? `${plural(found, "declaration")} match${found === 1 ? "es" : ""}` : "No declaration's name holds that.") : ""}
        </p>
      )}
    </>
  );
}

/** A declaration's uses across the repository, by file, this file first; in a sheet, under the sheet's own title. */
function RefsPanel({
  refs,
  path,
  inSheet,
  headRef,
  fileOf,
  onAway,
  onClose,
  onMore,
  onPick,
}: {
  refs: RefsState;
  path: string;
  inSheet: boolean;
  headRef: React.RefObject<HTMLHeadingElement | null>;
  fileOf: (path: string, line?: number) => string;
  /** A use in another file the keyboard opens. */
  onAway: (h: RefHit) => void;
  onClose: () => void;
  onMore: () => void;
  onPick: () => void;
}) {
  const d = refs.data;
  const groups = useMemo(() => {
    const m = new Map<string, NonNullable<typeof d>["hits"]>();
    for (const h of d?.hits ?? []) {
      const g = m.get(h.path);
      if (g) g.push(h);
      else m.set(h.path, [h]);
    }
    return [...m.entries()].sort((a, b) => Number(b[0] === path) - Number(a[0] === path));
  }, [d, path]);
  return (
    <>
      {!inSheet && (
        <div className={s.head}>
          <h2 className={s.title} ref={headRef} tabIndex={-1}>
            References
          </h2>
          <span className={s.refsName}>{refs.sym.name || refs.sym.full}</span>
          <button type="button" className={s.close} onClick={onClose} aria-label="Close the references">
            ×
          </button>
        </div>
      )}
      <p className={s.summary} role="status">
        {refs.state === "loading" && "Finding every use…"}
        {refs.state === "missing" && "The index no longer holds this declaration."}
        {refs.state === "error" && "The index couldn't list its uses right now."}
        {d && <RefsSummary d={d} />}
      </p>
      {groups.length > 0 && (
        <div className={s.groups}>
          {groups.map(([p, hits]) => (
            <div className={s.group} key={p}>
              <div className={s.groupHead}>
                {p === path ? (
                  <span className={s.groupPath} title={p}>
                    <bdi>{p}</bdi>
                  </span>
                ) : (
                  <IntentLink href={fileOf(p)} className={s.groupPath} title={p}>
                    <bdi>{p}</bdi>
                  </IntentLink>
                )}
                {p === path && <span className={s.here}>this file</span>}
                <span className={s.groupCount}>{hits.length}</span>
              </div>
              <ol className={s.rows}>
                {hits.map((h) => {
                  const row = (
                    <>
                      <span className={s.rowLine}>
                        <span className={s.sr}>line </span>
                        {h.line.toLocaleString("en-US")}
                      </span>
                      <span className={s.rowText}>
                        <MarkedLine text={h.text} col={h.col} len={h.len} />
                      </span>
                      {(h.in || !h.sure) && (
                        <span className={s.rowIn}>
                          {!h.sure && <span className={s.maybeTag}>may be it · </span>}
                          {h.in && <>in {h.in.split(".").pop()}</>}
                        </span>
                      )}
                    </>
                  );
                  // This file's lines are a hash away, which the file view marks as the browser moves to them.
                  return (
                    <li key={`${h.line}:${h.col}`}>
                      {h.path === path ? (
                        <a href={`#L${h.line}`} className={s.row} onClick={onPick}>
                          {row}
                        </a>
                      ) : (
                        <IntentLink
                          href={fileOf(h.path, h.line)}
                          className={s.row}
                          onClick={(e) => {
                            if (byKeyboard(e.nativeEvent)) onAway(h);
                            onPick();
                          }}
                        >
                          {row}
                        </IntentLink>
                      )}
                    </li>
                  );
                })}
              </ol>
            </div>
          ))}
        </div>
      )}
      {d?.cursor && (
        <button type="button" className={`btn btn-sm ${s.more}`} onClick={onMore} disabled={refs.more}>
          {refs.more ? "Loading…" : "Show more"}
        </button>
      )}
    </>
  );
}

/** How many uses surely mean the declaration and how many may, each with the files it is in. */
function RefsSummary({ d }: { d: References }) {
  const maybe = (
    <>
      {plural(d.maybe, "place")} in {plural(d.maybe_files, "file")}
    </>
  );
  return (
    <>
      {d.total + d.maybe === 0 ? (
        "Nothing in the repository uses it."
      ) : d.total === 0 ? (
        <>No use surely means it; {maybe} may.</>
      ) : (
        <>
          <b>{plural(d.total, "use")}</b> in <b>{plural(d.files, "file")}</b>
          {d.maybe > 0 && <>, and {maybe} that may mean it</>}
        </>
      )}
      {d.truncated && <> · the first {d.hits.length.toLocaleString("en-US")} listed</>}
    </>
  );
}

type CardProps = {
  ref: React.RefObject<HTMLDivElement | null>;
  id: string;
  intel: Symbols;
  p: Placed;
  path: string;
  pinned: boolean;
  style: React.CSSProperties;
  targetsOf: (r: Resolution) => IntelSymbol[];
  hrefOf: (sym: IntelSymbol) => string;
  /** A declaration's own page, where it is cited. */
  pageOf: (sym: IntelSymbol) => string;
  onEnter: () => void;
  onLeave: () => void;
  onGo: (sym: IntelSymbol, key: boolean) => void;
  onRefs: (sym: IntelSymbol) => void;
  /** Tab past a pinned card's last control, or Shift+Tab before its first: it closes, its name focused. */
  onTabOut: () => void;
};

/** What a name means: its declaration's kind, full name, place, signature and doc comment, or each it may mean. */
function IntelCard({ ref, id, intel, p, path, pinned, style, targetsOf, hrefOf, pageOf, onEnter, onLeave, onGo, onRefs, onTabOut }: CardProps) {
  const own = p.sym !== undefined ? intel.symbols[p.sym] : undefined;
  const res = p.use !== undefined ? intel.resolved[intel.uses[p.use][3]] : undefined;
  const to = own ? [own] : res ? targetsOf(res) : [];
  const sym = to[0];
  if (!sym) return null;
  const many = to.length > 1 && res?.how !== "namespace";
  const refsOK = sym.kind !== "namespace" && sym.kind !== "module";
  const go = (e: React.MouseEvent, x: IntelSymbol) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    onGo(x, byKeyboard(e.nativeEvent));
  };
  return (
    <div
      ref={ref}
      className={s.card}
      style={style}
      role={pinned ? "dialog" : undefined}
      aria-label={pinned ? `What ${res?.name ?? sym.name} means` : undefined}
      onPointerEnter={onEnter}
      onPointerLeave={onLeave}
      onKeyDown={(e) => {
        // A pinned card sits at the end of the page: Tab off either end of it goes back to its name, not on to the
        // address bar and the top of the page.
        if (!pinned || e.key !== "Tab") return;
        const all = [...e.currentTarget.querySelectorAll<HTMLElement>("a[href], button")].filter((el) => el.tabIndex >= 0);
        if (document.activeElement !== (e.shiftKey ? all[0] : all[all.length - 1])) return;
        e.preventDefault();
        onTabOut();
      }}
    >
      <div id={id} role="tooltip">
      {many ? (
        <>
          <div className={s.cardHead}>
            <span className={s.full}>
              <span className={s.own}>{res?.name}</span>
            </span>
          </div>
          <p className={s.note}>
            {res?.how === "field" ? "Read by its name alone: the index can't tell the type of what comes before it." : "The index can't tell which of these it means."}
          </p>
          <ul className={s.cands}>
            {to.slice(0, 8).map((x) => (
              <li key={`${x.path}:${x.head}`}>
                <a className={s.cand} href={hrefOf(x)} onClick={(e) => go(e, x)} tabIndex={pinned ? 0 : -1}>
                  <Kind kind={x.kind} />
                  <FullName sym={x} />
                  <Where sym={x} here={path} />
                </a>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <>
          <div className={s.cardHead}>
            <Kind kind={sym.kind} />
            <FullName sym={sym} />
          </div>
          <Where sym={sym} here={path} />
          {sym.kind === "namespace" && sym.files ? <p className={s.where}>opened in {plural(sym.files, "file")}</p> : null}
          {sym.signature && <Signature sym={sym} />}
          {sym.doc && (
            <p className={s.doc}>
              <DocText text={sym.doc} />
            </p>
          )}
          {res && !res.sure && <p className={s.note}>Read by its name alone: the index can&apos;t tell the type of what comes before it.</p>}
        </>
      )}
      </div>
      <div className={s.actions}>
        {!many && !own && (
          <a className={`${s.act} ${s.actPrimary}`} href={hrefOf(sym)} onClick={(e) => go(e, sym)} tabIndex={pinned ? 0 : -1}>
            {sym.kind === "module" ? "Open the file" : "Go to definition"}
          </a>
        )}
        {refsOK && !many && (
          <button type="button" className={`${s.act}${own ? ` ${s.actPrimary}` : ""}`} onClick={() => onRefs(sym)} tabIndex={pinned ? 0 : -1}>
            References
          </button>
        )}
        {refsOK && !many && (
          <a className={s.act} href={`${pageOf(sym)}#cite`} tabIndex={pinned ? 0 : -1}>
            Cite
          </a>
        )}
        <span className={s.keys} aria-hidden="true">
          {own ? (
            <>
              <kbd>↵</kbd> references
            </>
          ) : (
            <>
              <kbd>↵</kbd> go · <kbd>R</kbd> references · <kbd>←→</kbd> names
            </>
          )}
        </span>
      </div>
    </div>
  );
}
