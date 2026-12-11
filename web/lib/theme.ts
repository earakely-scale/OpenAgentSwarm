/** What a reader chose in the header: to follow the system's scheme, or one of the two. */
export type Choice = "system" | "light" | "dark";
export type Scheme = "light" | "dark";

/** The localStorage key the choice is kept under; nothing kept means the system's. */
export const THEME_KEY = "oas:theme";

/** The page's ground in each scheme (--ink-0), which the browser's own bars take. */
export const GROUND: Record<Scheme, string> = { dark: "#07090c", light: "#f5f6f8" };

/**
 * Puts the scheme the page shows on <html data-theme>, and the browser's bars in its ground: an embed's ?theme=, else
 * the reader's kept choice, else the system's; and <html data-still> while the reader holds the site still (lib/still.ts). Only an embed reads ?theme=, as an embedder fixes its colours with it
 * and the header's menu is hidden there; anywhere else it would override every choice the menu makes. The head runs it
 * from its source before the body is parsed (THEME_SCRIPT), so the first paint is in the right scheme, and again
 * whenever the system's scheme or another tab's choice changes; the header's control runs it after keeping a choice.
 * Its text is all the head carries, so it reads nothing outside itself.
 */
export function applyTheme() {
  let t: string | null = null;
  let still = false;
  try {
    t = (location.pathname.startsWith("/embed/") && /[?&]theme=(light|dark)(?:&|$)/.exec(location.search)?.[1]) || localStorage.getItem("oas:theme");
    still = localStorage.getItem("oas:still") === "on";
  } catch {}
  document.documentElement.toggleAttribute("data-still", still);
  const s = t === "light" || t === "dark" ? t : matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  document.documentElement.dataset.theme = s;
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) m.setAttribute("content", s === "light" ? "#f5f6f8" : "#07090c");
}

/** Shows the scheme now and keeps it in step with the system's and with a choice another tab makes. Its text runs in the
 * head too, so it names nothing of this module's but the function it's given. */
export function startTheme(apply: () => void) {
  apply();
  matchMedia("(prefers-color-scheme: light)").addEventListener("change", apply);
  addEventListener("storage", (e) => {
    if (e.key === null || e.key === "oas:theme" || e.key === "oas:still") apply();
  });
}

/** The head's script: the scheme set before the first paint, and kept in step with the system and other tabs. */
export const THEME_SCRIPT = `(${startTheme.toString()})(${applyTheme.toString()})`;

/** The scheme <html> carries now; the dark one before the head's script has run. */
export const schemeNow = (): Scheme => (document.documentElement.dataset.theme === "light" ? "light" : "dark");

/** The reader's kept choice. */
export function keptChoice(): Choice {
  try {
    const t = localStorage.getItem(THEME_KEY);
    return t === "light" || t === "dark" ? t : "system";
  } catch {
    return "system";
  }
}

/** Keeps a choice, shows it, and says so to this tab with an oas:theme event (other tabs hear of it from storage). */
export function choose(c: Choice) {
  try {
    if (c === "system") localStorage.removeItem(THEME_KEY);
    else localStorage.setItem(THEME_KEY, c);
  } catch {}
  applyTheme();
  dispatchEvent(new Event("oas:theme"));
}

/** The choice after `kept` in a cycle that changes what shows on its first two steps: the scheme the system isn't in,
 * then the one it is, then the system's again. */
export function nextChoice(kept: Choice): Choice {
  const system: Scheme = matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  const other: Scheme = system === "light" ? "dark" : "light";
  return kept === "system" ? other : kept === other ? system : "system";
}

/** What a reader is told of a choice made from the keyboard, where the page may look as it did. */
export const choiceSaid = (c: Choice) => (c === "system" ? `Theme: follows the system, ${schemeNow()} now` : `Theme: ${c}`);
