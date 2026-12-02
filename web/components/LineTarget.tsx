"use client";

import { useEffect } from "react";

/**
 * The line a link names (#L12), as a search hit's: marked and brought into view, which CSS's :target can't do after a
 * client-side navigation, and its file's source opened when the page shows it only under "Source", as a Markdown
 * file's.
 */
export function LineTarget() {
  useEffect(() => {
    const go = () => {
      for (const el of document.querySelectorAll("[data-line-target]")) el.removeAttribute("data-line-target");
      const m = /^#L(\d{1,7})$/.exec(location.hash);
      const line = m && document.getElementById(`L${m[1]}`);
      if (!line) return;
      const closed = line.closest("details:not([open])");
      if (closed) (closed as HTMLDetailsElement).open = true;
      line.setAttribute("data-line-target", "");
      line.scrollIntoView({ block: "center" });
    };
    go();
    window.addEventListener("hashchange", go);
    return () => window.removeEventListener("hashchange", go);
  }, []);
  return null;
}
