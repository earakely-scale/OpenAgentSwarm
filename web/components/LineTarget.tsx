"use client";

import { useEffect } from "react";

/**
 * A link to a line (#L12) of a file the page shows only under "Source", as a Markdown file's: the source opens and the
 * line comes into view, which the browser can't do for a line inside a closed details.
 */
export function LineTarget() {
  useEffect(() => {
    const go = () => {
      if (!/^#L\d{1,7}$/.test(location.hash)) return;
      const line = document.getElementById(location.hash.slice(1));
      const closed = line?.closest("details:not([open])");
      if (!line || !closed) return;
      (closed as HTMLDetailsElement).open = true;
      line.scrollIntoView({ block: "center" });
    };
    go();
    window.addEventListener("hashchange", go);
    return () => window.removeEventListener("hashchange", go);
  }, []);
  return null;
}
