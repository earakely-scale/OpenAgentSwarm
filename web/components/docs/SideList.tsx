"use client";

import { useEffect, useRef, type ReactNode } from "react";

/** The list of every command beside a command's page, scrolled on arrival so the page's own entry shows in it. */
export function SideList({ className, children }: { className: string; children: ReactNode }) {
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    const el = box.current;
    const here = el?.querySelector<HTMLElement>('[aria-current="page"]');
    if (!el || !here || el.scrollHeight <= el.clientHeight) return;
    const top = here.getBoundingClientRect().top - el.getBoundingClientRect().top + el.scrollTop;
    if (top + here.offsetHeight > el.clientHeight - 24) el.scrollTop = top - el.clientHeight / 3;
  }, []);
  return (
    <aside ref={box} className={className}>
      {children}
    </aside>
  );
}
