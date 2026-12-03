"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { IntentLink } from "@/components/IntentLink";
import { Sheet } from "@/components/Sheet";
import { fileHref } from "@/lib/findPaths";
import { plural } from "@/lib/format";
import { inSlices, lineAt, takeOver, wrapRange, type TakenOver } from "@/lib/intelDom";
import type { IntelAnswer, IntelSymbol, References, Resolution, Symbols } from "@/lib/intelTypes";
import { DocText, FullName, Kind, MarkedLine, Signature, Where } from "./parts";
import s from "./CodeIntel.module.css";

type Props = { host: string; handle: string; repo: string; path: string; refId: string };

/** A name the code shows linked: a use (its entry of uses) or a declaration's own name (its entry of symbols). */
type Placed = { el: HTMLElement; line: number; col: number; use?: number; sym?: number };

type RefsState = { sym: IntelSymbol; state: "loading" | "ok" | "missing" | "error"; data?: References; more?: boolean };

/** What the outline draws at first; the rest come with a button, or a filter. */
const OUTLINE_SHOWN = 400;
const answers = new Map<string, IntelAnswer<unknown>>();

/** An answer from /api/intel, asked again (three times at most) after the wait it gives while the index is busy. */
async function ask<T>(url: string, signal?: AbortSignal): Promise<IntelAnswer<T>> {
  const kept = answers.get(url);
  if (kept) return kept as IntelAnswer<T>;
  for (let tries = 0; ; tries++) {
    const a = (await (await fetch(url, { signal })).json()) as IntelAnswer<T>;
    if ((a.state !== "busy" && a.state !== "building") || tries === 3) {
      if (a.state === "ok" || a.state === "old" || a.state === "missing") answers.set(url, a);
      return a;
    }
    await new Promise((done, stop) => {
      const t = setTimeout(done, Math.min(10, a.retry || 2) * 1000);
      signal?.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
    });
  }
}

/** A dotted name's last part, where a declaration's own name links: double_eq of Box.double_eq. */
const lastPartAt = (name: string) => (name.includes("«") ? 0 : name.lastIndexOf(".") + 1);

/**
 * A file's code made navigable: its names linked to where they are declared, a card on hover or focus with each
 * one's signature and doc comment, its outline with the declaration being read marked, and a declaration's uses
 * across the repository. Read from the index's code navigation through /api/intel; with an index from before it, or
 * a page at a commit the index doesn't hold, the file view stays as it was.
 */
export function CodeIntel({ host, handle, repo, path, refId }: Props) {
  const router = useRouter();
  const [intel, setIntel] = useState<Symbols>();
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
  const cardId = useId();

  useEffect(() => {
    const mq = matchMedia("(min-width: 1000px)");
    const on = () => setWide(mq.matches);
    on();
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);

  useEffect(() => {
    const ctl = new AbortController();
    const q = new URLSearchParams({ op: "symbols", in: `${host}/${handle}`, repo, path });
    ask<Symbols>(`/api/intel?${q}`, ctl.signal)
      .then((a) => {
        if (a.state === "ok" && a.data.ref === refId && a.data.path === path && Array.isArray(a.data.uses)) setIntel(a.data);
      })
      .catch(() => {});
    return () => ctl.abort();
  }, [host, handle, repo, path, refId]);

  const hrefOf = useCallback(
    (sym: IntelSymbol) => (sym.path === path ? `#L${sym.head}` : fileHref({ host, handle }, repo, sym.path, sym.kind === "module" ? undefined : sym.head)),
    [host, handle, repo, path],
  );

  /** What a name means, the likeliest first: a namespace's own file before the others that open it. */
  const targetsOf = useCallback(
    (r: Resolution) => {
      if (!intel) return [];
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
    if (!intel) return [];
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
    (sym: IntelSymbol, focus: boolean) => {
      hide();
      setRefs({ sym, state: "loading" });
      if (!matchMedia("(min-width: 1000px)").matches) setSheet("refs");
      const q = new URLSearchParams({ op: "references", in: `${host}/${handle}`, repo, name: sym.full, path: sym.path, limit: "500" });
      ask<References>(`/api/intel?${q}`)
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

  const moreRefs = useCallback(() => {
    if (!refs?.data?.cursor) return;
    const { sym, data } = refs;
    setRefs({ ...refs, more: true });
    const q = new URLSearchParams({ op: "references", in: `${host}/${handle}`, repo, name: sym.full, path: sym.path, limit: "500", cursor: data.cursor! });
    ask<References>(`/api/intel?${q}`)
      .then((a) =>
        setRefs((cur) => (cur?.sym !== sym ? cur : a.state === "ok" ? { sym, state: "ok", data: { ...a.data, hits: [...data.hits, ...a.data.hits] } } : { ...cur, more: false })),
      )
      .catch(() => setRefs((cur) => (cur?.sym === sym ? { ...cur, more: false } : cur)));
  }, [refs, host, handle, repo]);

  // The code: a copy shown in the original's place, its names linked a slice at a time.
  useLayoutEffect(() => {
    if (!intel) return;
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
        if (list[0]) list[0].el.tabIndex = 0;
      },
    );
    return () => {
      stop();
      map.clear();
      placed.current = [];
      taken.current = undefined;
      t.restore();
    };
  }, [intel, targetsOf, hrefOf]);

  // What the code's names do: hover and focus show their card, a click goes or asks, arrows move between them.
  useEffect(() => {
    const t = taken.current;
    if (!intel || !t) return;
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
        openRefs(intel.symbols[p.sym], e.detail === 0);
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
      const href = hrefOf(to[0]);
      hide();
      if (href.startsWith("#")) return;
      e.preventDefault();
      router.push(href);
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
          if (sym) openRefs(sym, true);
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
  }, [intel, show, hide, openRefs, targetsOf, hrefOf, router]);

  // The declaration being read: the innermost one a little above the screen's middle, where a link's line lands.
  useEffect(() => {
    if (!intel) return;
    let frame = 0;
    const read = () => {
      frame = 0;
      const lines = taken.current?.lines;
      if (!lines) return;
      setCurrent(owner[lineAt(lines, innerHeight * 0.45)] ?? -1);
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

  useEffect(() => {
    if (!card?.pinned) return;
    const away = (e: PointerEvent) => {
      if (!cardRef.current?.contains(e.target as Node) && !card.p.el.contains(e.target as Node)) hide();
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const inside = cardRef.current?.contains(document.activeElement);
      hide();
      if (inside) card.p.el.focus();
    };
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [card, hide]);

  if (!intel || wide === undefined) return null;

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
      onEnter={() => clearTimeout(timers.current.hide)}
      onLeave={() => {
        if (!card.pinned) timers.current.hide = setTimeout(hide, 220);
      }}
      onGo={(href) => {
        hide();
        if (href.startsWith("#")) {
          location.hash = href;
          return;
        }
        router.push(href);
      }}
      onRefs={(sym) => openRefs(sym, true)}
    />
  );
  const refsView = refs && (
    <RefsPanel
      refs={refs}
      path={path}
      headRef={refsHead}
      fileOf={(p, line) => fileHref({ host, handle }, repo, p, line)}
      onClose={() => {
        setRefs(undefined);
        if (sheet === "refs") setSheet(undefined);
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
            <button type="button" className={s.fab} aria-haspopup="dialog" aria-expanded={!!sheet} onClick={() => setSheet(refs ? "refs" : "outline")}>
              <svg className={s.fabIcon} viewBox="0 0 16 16" aria-hidden="true">
                <path d="M2 3h12M5 8h9M5 13h9" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" fill="none" />
              </svg>
              Outline <span className={s.fabCount}>{intel.symbols.length}</span>
            </button>,
            document.body,
          )}
          {sheet && (
            <Sheet title={sheet === "refs" && refs ? "References" : "Outline"} onClose={() => setSheet(undefined)}>
              <div className={s.sheetBody}>
                {sheet === "refs" && refsView ? (
                  <>
                    {refsView}
                    <button type="button" className={`btn btn-sm ${s.more}`} onClick={() => setSheet("outline")}>
                      The file&apos;s outline
                    </button>
                  </>
                ) : (
                  <nav aria-label="Outline">{outlineView}</nav>
                )}
              </div>
            </Sheet>
          )}
        </>
      )}
      {cardView && createPortal(cardView, document.body)}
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
  const shown = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const items = intel.symbols.map((sym, i) => ({ sym, i, gap: false })).filter((x) => !f || x.sym.full.toLowerCase().includes(f));
    if (f) return items.slice(0, OUTLINE_SHOWN);
    if (all || items.length <= OUTLINE_SHOWN) return items;
    const head = items.slice(0, OUTLINE_SHOWN);
    if (near < 0) return head;
    const from = Math.max(OUTLINE_SHOWN, near - 20);
    return [...head, ...items.slice(from, near + 60).map((x, k) => (k === 0 && from > OUTLINE_SHOWN ? { ...x, gap: true } : x))];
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
              <span className={s.itemLine}>{sym.head.toLocaleString("en-US")}</span>
            </a>
          </li>
        ))}
      </ol>
      {!filter && !all && intel.symbols.length > OUTLINE_SHOWN && (
        <button type="button" className={s.showAll} onClick={() => setAll(true)}>
          Show all {intel.symbols.length.toLocaleString("en-US")} →
        </button>
      )}
      {filter && !shown.length && <p className={s.empty}>No declaration&apos;s name holds that.</p>}
    </>
  );
}

/** A declaration's uses across the repository, by file, this file first. */
function RefsPanel({
  refs,
  path,
  headRef,
  fileOf,
  onClose,
  onMore,
  onPick,
}: {
  refs: RefsState;
  path: string;
  headRef: React.RefObject<HTMLHeadingElement | null>;
  fileOf: (path: string, line?: number) => string;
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
      <div className={s.head}>
        <h2 className={s.title} ref={headRef} tabIndex={-1}>
          References
        </h2>
        <span className={s.refsName}>{refs.sym.name || refs.sym.full}</span>
        <button type="button" className={s.close} onClick={onClose} aria-label="Close the references">
          ×
        </button>
      </div>
      <p className={s.summary} role="status">
        {refs.state === "loading" && "Finding every use…"}
        {refs.state === "missing" && "The index no longer holds this declaration."}
        {refs.state === "error" && "The index couldn't list its uses right now."}
        {d &&
          (d.total + d.maybe === 0 ? (
            "Nothing in the repository uses it."
          ) : (
            <>
              <b>{plural(d.total, "use")}</b> in <b>{plural(d.files, "file")}</b>
              {d.maybe > 0 && <>, and {plural(d.maybe, "place")} that may mean it</>}
              {d.truncated && <> · the first {d.hits.length.toLocaleString("en-US")} listed</>}
            </>
          ))}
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
                      <span className={s.rowLine}>{h.line.toLocaleString("en-US")}</span>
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
                        <IntentLink href={fileOf(h.path, h.line)} className={s.row} onClick={onPick}>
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
  onEnter: () => void;
  onLeave: () => void;
  onGo: (href: string) => void;
  onRefs: (sym: IntelSymbol) => void;
};

/** What a name means: its declaration's kind, full name, place, signature and doc comment, or each it may mean. */
function IntelCard({ ref, id, intel, p, path, pinned, style, targetsOf, hrefOf, onEnter, onLeave, onGo, onRefs }: CardProps) {
  const own = p.sym !== undefined ? intel.symbols[p.sym] : undefined;
  const res = p.use !== undefined ? intel.resolved[intel.uses[p.use][3]] : undefined;
  const to = own ? [own] : res ? targetsOf(res) : [];
  const sym = to[0];
  if (!sym) return null;
  const many = to.length > 1 && res?.how !== "namespace";
  const refsOK = sym.kind !== "namespace" && sym.kind !== "module";
  const go = (e: React.MouseEvent, href: string) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    onGo(href);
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
                <a className={s.cand} href={hrefOf(x)} onClick={(e) => go(e, hrefOf(x))} tabIndex={pinned ? 0 : -1}>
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
          <a className={`${s.act} ${s.actPrimary}`} href={hrefOf(sym)} onClick={(e) => go(e, hrefOf(sym))} tabIndex={pinned ? 0 : -1}>
            {sym.kind === "module" ? "Open the file" : "Go to definition"}
          </a>
        )}
        {refsOK && !many && (
          <button type="button" className={`${s.act}${own ? ` ${s.actPrimary}` : ""}`} onClick={() => onRefs(sym)} tabIndex={pinned ? 0 : -1}>
            References
          </button>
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
