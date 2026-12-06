import { useEffect, useRef, useState } from "react";

/**
 * A box whose content runs past it takes focus, named, so that keys scroll it in every browser: Safari never puts a
 * scroller in the keyboard's order of its own accord. While its content fits, it stays out of the order. Spread what it
 * returns on the box.
 */
export function useScrolls<T extends HTMLElement>(label: string) {
  const ref = useRef<T>(null);
  const [scrolls, setScrolls] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () => setScrolls(el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1);
    // The box can keep its size while what's in it grows, as the fonts arrive: its content is watched too.
    const ro = new ResizeObserver(check);
    ro.observe(el);
    for (const c of el.children) ro.observe(c);
    check();
    return () => ro.disconnect();
  }, []);
  return { ref, ...(scrolls ? { tabIndex: 0, role: "region", "aria-label": label } : {}) };
}
