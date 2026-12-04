/** What a reader chose in the header: to follow the system's scheme, or one of the two. */
export type Choice = "system" | "light" | "dark";
export type Scheme = "light" | "dark";

/** The localStorage key the choice is kept under; nothing kept means the system's. */
export const THEME_KEY = "oas:theme";

/** The page's ground in each scheme (--ink-0), which the browser's own bars take. */
export const GROUND: Record<Scheme, string> = { dark: "#07090c", light: "#f5f6f8" };

/**
 * Puts the scheme the page shows on <html data-theme>, and the browser's bars in its ground: an embed's ?theme=, else
 * the reader's kept choice, else the system's. The head runs it from its source before the body is parsed
 * (THEME_SCRIPT), so the first paint is in the right scheme, and again whenever the system's scheme or another tab's
 * choice changes; the header's control runs it after keeping a choice. Its text is all the head carries, so it reads
 * nothing outside itself.
 */
export function applyTheme() {
  let t: string | null = null;
  try {
    t = /[?&]theme=(light|dark)(?:&|$)/.exec(location.search)?.[1] ?? localStorage.getItem("oas:theme");
  } catch {}
  const s = t === "light" || t === "dark" ? t : matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  document.documentElement.dataset.theme = s;
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) m.setAttribute("content", s === "light" ? "#f5f6f8" : "#07090c");
}

/** The head's script: the scheme set before the first paint, and kept in step with the system and other tabs. */
export const THEME_SCRIPT = `(function(){var a=${applyTheme.toString()};a();matchMedia("(prefers-color-scheme: light)").addEventListener("change",a);addEventListener("storage",function(e){if(e.key===null||e.key==="oas:theme")a()})})()`;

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
