import { useEffect } from "react";

/** While `open`, Escape calls `close`: a tip the pointer or focus brought up goes without either moving (WCAG 1.4.13). */
export function useEscape(open: boolean, close: () => void) {
  useEffect(() => {
    if (!open) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && close();
    document.addEventListener("keydown", k);
    return () => document.removeEventListener("keydown", k);
  }, [open, close]);
}
