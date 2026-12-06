"use client";

import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from "react";

type Order = { reset: string; keys: string[]; waiting: string[]; fresh: ReadonlySet<string> };

/** Whether the top of the list is on screen below the sticky bars, and nothing in it has focus: a row added there moves
 * nothing the reader is looking at. */
function open(list: HTMLElement | null) {
  if (!list) return false;
  const bars = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--bars")) || 0;
  const top = list.getBoundingClientRect().top;
  return top >= bars - 4 && top < window.innerHeight && !list.contains(document.activeElement);
}

/**
 * A list that changes under the reader without moving what they read. Rows already shown keep their place, and change
 * in it, even once they no longer belong (the caller marks them). A row that arrives goes on top at once while the
 * list's top is in view and nothing in the list has focus, and waits otherwise, counted, until the reader asks for it
 * (show). A new `reset` (another filter, a fresh read of the page) lays the list out again as `keys` order it.
 */
export function useSteady(keys: string[], reset: string, list: RefObject<HTMLElement | null>) {
  const [order, setOrder] = useState<Order>(() => ({ reset, keys, waiting: [], fresh: new Set() }));
  const current = order.reset === reset ? order : { reset, keys, waiting: [], fresh: new Set<string>() };
  const latest = useRef(current);
  latest.current = current;

  useLayoutEffect(() => {
    const o = latest.current;
    if (o !== order) {
      setOrder(o);
      return;
    }
    const known = new Set([...o.keys, ...o.waiting]);
    const arrived = keys.filter((k) => !known.has(k));
    if (!arrived.length) return;
    if (open(list.current)) setOrder({ ...o, keys: [...arrived, ...o.keys], fresh: new Set(arrived) });
    else setOrder({ ...o, waiting: [...arrived, ...o.waiting] });
  }, [keys, order, list]);

  /** Puts the waiting rows on top and takes the reader there, to the first of them. */
  const show = useCallback(() => {
    const o = latest.current;
    if (!o.waiting.length) return;
    setOrder({ ...o, keys: [...o.waiting, ...o.keys], waiting: [], fresh: new Set(o.waiting) });
    requestAnimationFrame(() => {
      const first = list.current?.querySelector<HTMLElement>("a[href], button");
      list.current?.scrollIntoView({ block: "start", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
      first?.focus({ preventScroll: true });
    });
  }, [list]);

  return { keys: current.keys, waiting: current.waiting.length, fresh: current.fresh, show };
}
