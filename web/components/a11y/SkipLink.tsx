"use client";

import s from "./SkipLink.module.css";

/**
 * The first stop on every page: past the header and its links to the page itself (WCAG 2.4.1). It moves focus to <main>
 * by script rather than by its address, since some pages keep their state in the address's fragment.
 */
export function SkipLink() {
  return (
    <a
      href="#main"
      className={s.skip}
      onClick={(e) => {
        const main = document.querySelector("main");
        if (!main) return;
        e.preventDefault();
        main.tabIndex = -1;
        main.style.outline = "none";
        main.focus({ preventScroll: true });
        main.scrollIntoView({ block: "start" });
      }}
    >
      Skip to content
    </a>
  );
}
