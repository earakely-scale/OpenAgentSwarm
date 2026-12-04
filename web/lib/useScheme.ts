import { useSyncExternalStore } from "react";
import { schemeNow, type Scheme } from "./theme";

function onScheme(cb: () => void) {
  const o = new MutationObserver(cb);
  o.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  return () => o.disconnect();
}

/**
 * The scheme the page shows, for what draws its own colours (a canvas, a palette computed in script): dark while
 * hydrating, as the server rendered, then the page's, and again whenever it changes.
 */
export function useScheme(): Scheme {
  return useSyncExternalStore(onScheme, schemeNow, () => "dark");
}
