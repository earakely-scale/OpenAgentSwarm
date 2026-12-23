import AxeBuilder from "@axe-core/playwright";
import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { DEBT } from "./pages.mts";
import { ldProblems } from "./structured.mts";

/** What a page shows when part of it failed to render. */
export const BROKEN = /This part of the page couldn.t be shown|Application error|Internal Server Error/;

/** What a page that reads the index says while the index isn't answering. */
export const OUTAGE = /can.t be (read|counted|shown) right now/;

/** React's word, in a production build, that the server failed to render: what a swarm page does on purpose while
 * its index is down, so that a page cached from before keeps being served. */
export const SERVER_RENDER_FAILED = /Minified React error #441\b/;

/** The browser's word that an endpoint of the site's public Index API isn't there, as on an index older than it. */
export const MISSING_ENDPOINT = /^Failed to load resource: the server responded with a status of 404 \(Not Found\) https?:\/\/[^/]+\/v1\//;

/** What the production React errors a page may log mean, since a production build logs only their numbers. */
const REACT = new Map([
  ["418", "hydration failed: the HTML the server sent and the browser's first render differ"],
  ["423", "hydration failed, and the root was rendered again in the browser"],
  ["425", "hydration failed: a text differs between the server's HTML and the browser's first render"],
  ["441", "the server failed to render"],
]);
const explain = (text: string) => {
  const code = /Minified React error #(\d+)/.exec(text)?.[1];
  return code && REACT.has(code) ? `${text.slice(0, 120)}… (${REACT.get(code)})` : text;
};

/** WebKit's word for a fetch it refused, which it says, as an uncaught error of the page it leaves, of each fetch a page
 * still has open (the router's prefetches) once the page leaves for another document and of each the leaving page starts
 * after (a live feed's next read), sometimes once the next document is in place. A fetch of the page's own origin has no
 * access control to fail, and the policy's refusals are watched apart, so such a refusal is always a leaving page's. The
 * stack's first line is the whole message, with the address. */
const REFUSED = /^Fetch API cannot load (\S+) due to access control checks\.$/m;

/** Next's word for a read of the page whose request failed. Safari and Firefox cancel a page's requests as a navigation
 * of it starts, before the pagehide Next waits for to keep quiet, so a refresh in flight as the test moves the page says
 * it (and stays out of the way, components/AutoRefresh.tsx). Said within a moment of a navigation of the page, the read
 * is the leaving page's; the test's servers drop no connection, so it can't be another failure. The error comes as its
 * text, or, from a Firefox page already on its way out, as a handle Playwright can no longer read (JSHandle@object). */
const LEFT_READ = /^Failed to fetch RSC payload for \S+\. Falling back to browser navigation\. (TypeError: (Load failed|NetworkError when attempting to fetch resource\.)|JSHandle@object$)/;
const LEFT_MS = 2000;
/** Firefox's word for a static file the site's worker answers (lib/pwa/worker.ts) whose load a navigation of the page
 * called off (NS_BINDING_ABORTED): the worker's fetch of it is cancelled with it, its answer fails, and Firefox says so
 * of the page it leaves, as it does of a font whose download the navigation called off (status 2152398850 is
 * NS_BINDING_ABORTED). Within a moment of a navigation of the page, it is the leaving page's, as LEFT_READ is. */
const LEFT_LOAD =
  /^\[JavaScript Error: "(Failed to load ‘\S+\/_next\/static\/\S+’\. A ServiceWorker intercepted the request and encountered an unexpected error\.|downloadable font: download failed \(.*\): status=2152398850 source: \S+\/_next\/static\/media\/)/;

/** Firefox's word, as an uncaught error with no place, for a response body the page was still reading when a navigation of
 * the page called its request off (NS_BINDING_ABORTED): a refresh's RSC stream on the page it leaves. Within a moment of
 * a navigation of the page, it is the leaving page's, as LEFT_READ is. */
const leftStream = (e: Error) => e.name === "TypeError" && e.message === "Error in input stream";

/** WebKit's word for one of the site's script chunks whose load a navigation of the page called off, said with the
 * chunk as its place. Within a moment of a navigation of the page, it is the leaving page's, as LEFT_READ is. */
const leftChunk = (text: string, where?: string) => text === "TypeError: Load failed" && !!where && /\/_next\/static\//.test(where);

type Violation = { directive: string; blocked: string; disposition: string; source: string; line: number; sample: string };

/** A worker's word that the policy refused it something, in each engine's words. */
const WORKER_POLICY = /Content[- ]Security[- ]Policy/i;

const watched = new WeakSet<Page>();

/**
 * Each violation of the site's Content-Security-Policy, enforced or only reported, in the page and every frame it holds,
 * from before their first script runs (the securitypolicyviolation event, which every engine fires for both), and in
 * its workers, from what they log. The suite fails on any, in every mode and engine.
 */
function watchPolicy(page: Page, problems: string[]) {
  if (watched.has(page)) return;
  watched.add(page);
  const said = (e: unknown) => problems.push(`the policy watch couldn't start: ${String(e)}`);
  page
    .exposeBinding("__oasPolicy", ({ frame }, v: Violation) => {
      const where = `${v.source || frame.url()}${v.line ? `:${v.line}` : ""}`;
      problems.push(`content security policy (${v.disposition}): ${v.directive} refused ${v.blocked || "an inline resource"}${v.sample ? ` "${v.sample}"` : ""} (${where})`);
    })
    .catch(said);
  page
    .addInitScript(() => {
      document.addEventListener(
        "securitypolicyviolation",
        (e) => {
          const report = (window as unknown as { __oasPolicy?: (v: Violation) => void }).__oasPolicy;
          report?.({ directive: e.effectiveDirective, blocked: e.blockedURI, disposition: e.disposition, source: e.sourceFile, line: e.lineNumber, sample: e.sample });
        },
        true,
      );
    })
    .catch(said);
  page.on("worker", (w) =>
    w.on("console", (m) => WORKER_POLICY.test(m.text()) && problems.push(`content security policy in a worker (${w.url()}): ${m.text()}`)),
  );
}

/** Everything the browser complains about while the page is open: console errors, hydration warnings, uncaught
 * exceptions, violations of the site's Content-Security-Policy, and any dialog (an alert from a member's text would be
 * one). A page that answers an error status logs that it did, which isn't a complaint: WebKit logs it before the page's
 * address is the document's, so each document the page asks for counts as its own. */
export function listen(page: Page, own?: () => string | undefined, allow?: RegExp) {
  const problems: string[] = [];
  const dialogs: string[] = [];
  watchPolicy(page, problems);
  const documents = new Set<string>();
  let moved = 0;
  /** Leaving reads said before the navigation that explains them was seen: taken back when it is. */
  let unexplained: { at: number; said: string }[] = [];
  page.on("request", (r) => {
    if (!r.isNavigationRequest() || r.frame() !== page.mainFrame()) return;
    documents.add(r.url());
    moved = Date.now();
    for (const u of unexplained) if (moved - u.at <= LEFT_MS && problems.includes(u.said)) problems.splice(problems.indexOf(u.said), 1);
    unexplained = [];
  });
  page.on("console", (m) => {
    if (m.type() !== "error" && !(m.type() === "warning" && /hydrat/i.test(m.text()))) return;
    const where = m.location().url;
    if (where && own && (where === own() || documents.has(where)) && m.text().startsWith("Failed to load resource")) return;
    if (allow?.test(`${m.text()} ${where}`)) return;
    const left = LEFT_READ.test(m.text()) || LEFT_LOAD.test(m.text()) || leftChunk(m.text(), where);
    if (left && Date.now() - moved <= LEFT_MS) return;
    const said = `console ${m.type()}: ${explain(m.text())}${where ? ` (${where})` : ""}`;
    problems.push(said);
    if (left) unexplained.push({ at: Date.now(), said });
  });
  page.on("pageerror", (e) => {
    const refused = REFUSED.exec(e.stack ?? "")?.[1];
    if (refused && URL.canParse(refused) && URL.canParse(page.url()) && new URL(refused).origin === new URL(page.url()).origin) return;
    const left = leftStream(e);
    if (left && Date.now() - moved <= LEFT_MS) return;
    const said = `uncaught: ${explain(e.message)}`;
    problems.push(said);
    if (left) unexplained.push({ at: Date.now(), said });
  });
  page.on("dialog", (d) => {
    dialogs.push(`${d.type()}: ${d.message()}`);
    void d.dismiss();
  });
  return { problems, dialogs };
}

/** Waits for the page's entrances to end, so what's measured is what stays; endless animations keep going. */
export async function settle(page: Page) {
  await page.evaluate(() =>
    Promise.race([
      Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => {}))),
      new Promise((r) => setTimeout(r, 3000)),
    ]),
  );
}

type Frames = { __frames: number };

/** Counts the animation frames a page asks for, from before its first script runs. */
export function countFrames() {
  const raf = window.requestAnimationFrame.bind(window);
  (window as unknown as Frames).__frames = 0;
  window.requestAnimationFrame = (cb) =>
    raf((t) => {
      (window as unknown as Frames).__frames++;
      cb(t);
    });
}

type Seen = { __prefetchOnSight: Set<Element> };

/** Records each link Next prefetches whenever it comes into view, from before the first script runs: every anchor its
 * links' one IntersectionObserver, the one with a 200px margin, observes. */
function watchPrefetchOnSight() {
  const seen = new Set<Element>();
  (window as unknown as Seen).__prefetchOnSight = seen;
  const Base = window.IntersectionObserver;
  window.IntersectionObserver = class extends Base {
    constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
      super(callback, options);
      if (options?.rootMargin !== "200px") return;
      const observe = this.observe.bind(this);
      this.observe = (target: Element) => {
        if (target instanceof HTMLAnchorElement) seen.add(target);
        observe(target);
      };
    }
  };
}

/**
 * The links on a swarm's page that prefetch whenever they're in view. Each such page reads its data again every 30
 * seconds (AutoRefresh), and Next then prefetches again every link of that kind on screen, a read of each linked page
 * every refresh for as long as the page is open: a swarm's links prefetch when a reader reaches for one (IntentLink).
 * Nothing, on a page outside a swarm.
 */
export async function prefetchOnSight(page: Page): Promise<string[]> {
  return page.evaluate(() =>
    document.querySelector("header.swarm-head")
      ? [...(window as unknown as Seen).__prefetchOnSight].filter((a) => a.isConnected).map((a) => `${a.getAttribute("href")} "${(a.textContent ?? "").trim().slice(0, 40)}"`)
      : [],
  );
}

/** What still moves on a page whose reader asked for less motion, of their system or of the site (Hold still,
 * lib/still.ts): running animations and transitions, and a script that draws a frame on every tick. Nothing, when the
 * reader didn't ask. */
export async function motion(page: Page): Promise<string[]> {
  return page.evaluate(async () => {
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches && !document.documentElement.hasAttribute("data-still")) return [];
    const out = document
      .getAnimations()
      .filter((a) => a.playState === "running")
      .slice(0, 5)
      .map((a) => {
        const what = a instanceof CSSAnimation ? `animation ${a.animationName}` : a instanceof CSSTransition ? `transition of ${a.transitionProperty}` : "an animation";
        const el = (a.effect as KeyframeEffect | null)?.target;
        return `${what} on ${el ? el.tagName.toLowerCase() + [...el.classList].map((c) => `.${c}`).join("") : "the page"}`;
      });
    const w = window as unknown as Frames;
    w.__frames = 0;
    await new Promise((r) => setTimeout(r, 500));
    if (w.__frames > 10) out.push(`a script drew ${w.__frames} animation frames in half a second`);
    return out;
  });
}

/** Elements that reach past the right edge of the viewport without a scrolling or clipping box of their own around
 * them: what makes a page scroll sideways, or cuts its content off. */
export async function overflow(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    if (document.documentElement.scrollWidth <= width && document.body.scrollWidth <= width) return [];
    const contained = (el: Element) => {
      for (let a = el.parentElement; a && a !== document.body; a = a.parentElement) if (getComputedStyle(a).overflowX !== "visible") return true;
      return false;
    };
    const out: string[] = [];
    for (const el of document.body.querySelectorAll("*")) {
      const r = el.getBoundingClientRect();
      if (r.right <= width + 1 || r.width === 0 || r.height === 0 || contained(el)) continue;
      if (el.parentElement && el.parentElement.getBoundingClientRect().right > width + 1 && !contained(el.parentElement)) continue;
      const name = el.tagName.toLowerCase() + (el.id ? `#${el.id}` : "") + [...el.classList].map((c) => `.${c}`).join("");
      out.push(`${name} reaches ${Math.round(r.right)}px of ${width}px: "${(el.textContent ?? "").trim().slice(0, 60)}"`);
      if (out.length >= 5) break;
    }
    return out.length ? out : [`the page is ${document.documentElement.scrollWidth}px wide in a ${width}px viewport`];
  });
}

/** Glossary words a page marks (components/glossary/Term.tsx) more than once, or inside a link or code. */
export async function terms(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const e of document.querySelectorAll("[data-term]")) {
      const t = e.getAttribute("data-term")!;
      if (seen.has(t)) out.push(`${t} is marked twice`);
      if (e.parentElement?.closest("a, code, pre, button")) out.push(`${t} is marked inside a link or code`);
      seen.add(t);
    }
    return out;
  });
}

/** Fields a touch screen shows with text under 16px, which Safari on a phone zooms into as they take focus and stays
 * zoomed after. */
export async function zooms(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    if (!matchMedia("(pointer: coarse)").matches) return [];
    return [...document.querySelectorAll<HTMLElement>("input, select, textarea")]
      .filter((el) => !(el instanceof HTMLInputElement && /^(checkbox|radio|range|hidden|button|submit|reset|image|color|file)$/.test(el.type)))
      .filter((el) => el.getClientRects().length > 0 && parseFloat(getComputedStyle(el).fontSize) < 16)
      .slice(0, 5)
      .map((el) => `${el.tagName.toLowerCase()} "${el.getAttribute("aria-label") ?? el.getAttribute("placeholder") ?? el.id}" is ${getComputedStyle(el).fontSize}`);
  });
}

/**
 * The colour-contrast problems in `scope` at the first frame of its arrival: what a row that has just arrived says while
 * its light is brightest, which axe on a settled page never sees. Its animations are started again and held there,
 * however long ago it arrived, so a slow runner checks what a fast one does; a row that lights nothing up says so,
 * unless the reader asked for less motion, when it stays as it rests.
 */
export async function contrastAsItArrives(page: Page, scope: string): Promise<string[]> {
  const at = page.locator(scope).first();
  const { held, still } = await at.evaluate((el) => {
    const each = [el, ...el.querySelectorAll("*")] as HTMLElement[];
    for (const e of each) e.style.setProperty("animation-name", "none");
    void el.getBoundingClientRect();
    for (const e of each) {
      e.style.removeProperty("animation-name");
      if (!e.getAttribute("style")) e.removeAttribute("style");
    }
    const all = each.flatMap((e) => e.getAnimations());
    for (const a of all) {
      a.pause();
      a.currentTime = 0;
    }
    return { held: all.length, still: matchMedia("(prefers-reduced-motion: reduce)").matches };
  });
  if (!held) return still ? [] : [`${scope} lights nothing up as it arrives`];
  if (page.context().browser()?.browserType().name() === "firefox")
    await page.evaluate(() => Object.defineProperty(Element.prototype, "ariaLabelledByElements", { configurable: true, get: () => null }));
  const r = await new AxeBuilder({ page }).include(scope).withRules(["color-contrast"]).analyze();
  await at.evaluate((el) => [el, ...el.querySelectorAll("*")].flatMap((e) => e.getAnimations()).forEach((a) => a.finish()));
  return r.violations.flatMap((v) => v.nodes.map((n) => `${v.id}: ${n.target.join(" ")} ${n.html.replace(/\s+/g, " ").slice(0, 100)}`));
}

/** The bars that stay at the top of the window as the page scrolls: the site's header and a swarm's tabs. */
const BARS = ".site-head, .swarm-tabs-bar";

/**
 * Every accessibility violation axe finds, at any impact, WCAG 2.2's target size (2.5.8) among its rules, one line
 * each, less the debt DEBT names for this page. A target counts as too small for being covered only when what covers it
 * isn't the bars: a page scrolled to what its address names has the controls above that under them, which scrolling
 * back brings out whole. A target the bars cut, or one above them by the time this asks, while the page was still
 * scrolling to that place when axe measured, is the same case, which axe sometimes reports as too small rather than
 * covered.
 */
export async function violations(page: Page, name: string, skips?: string): Promise<string[]> {
  // Firefox's content process crashes once an element's ariaLabelledByElements has been read in the page's world and
  // then in Playwright's, as axe and then a role or label locator read it. Hidden from the page's world, axe reads
  // aria-labelledby instead, which names the same elements; the site's own code never reads the property.
  if (page.context().browser()?.browserType().name() === "firefox")
    await page.evaluate(() => Object.defineProperty(Element.prototype, "ariaLabelledByElements", { configurable: true, get: () => null }));
  // A row the live feed brought after the page settled is still sliding in: axe measures what stays, and
  // contrastAsItArrives what a row says as it arrives.
  await settle(page);
  // In one pass in the page, keeping one node of each passing rule: axe's partial run hands every node of every result
  // to a blank page to aggregate, which on a long diff in WebKit took past the test's three minutes.
  const axe = new AxeBuilder({ page }).setLegacyMode(true).options({ resultTypes: ["violations"], rules: { "target-size": { enabled: true } } });
  if (skips) axe.exclude(skips);
  const r = await axe.analyze();
  const out: string[] = [];
  for (const v of r.violations) {
    const within = DEBT.filter((d) => d.rule === v.id && d.pages.includes(name)).map((d) => d.within);
    const covers = v.nodes.map((n) => {
      const size = n.any.find((c) => c.id === "target-size");
      const covered = /obscured/i.test(String((size?.data as { messageKey?: string } | undefined)?.messageKey ?? ""));
      return covered ? (size?.relatedNodes ?? []).map((x) => (x.target.length === 1 ? String(x.target[0]) : "")) : [];
    });
    const excused = await page.evaluate(
      ([targets, within, covers, bars, sized]) => {
        const cut = (t: string) => {
          const el = document.querySelector(t);
          if (!el || el.closest(bars)) return false;
          const r = el.getBoundingClientRect();
          return [...document.querySelectorAll(bars)].some((b) => {
            const q = b.getBoundingClientRect();
            return r.top < q.bottom && r.left < q.right && r.right > q.left;
          });
        };
        return targets.map(
          (t, i) =>
            (!!t && within.some((w) => document.querySelector(t)?.closest(w))) ||
            (covers[i].length > 0 && covers[i].every((c) => !!c && !!document.querySelector(c)?.closest(bars))) ||
            (sized && !!t && cut(t)),
        );
      },
      [v.nodes.map((n) => (n.target.length === 1 ? String(n.target[0]) : "")), within, covers, BARS, v.id === "target-size"] as const,
    );
    const nodes = v.nodes.filter((_, i) => !excused[i]);
    if (!nodes.length) continue;
    const at = nodes.slice(0, 3).map((n) => `${n.target.join(" ")} ${n.html.replace(/\s+/g, " ").slice(0, 100)}`);
    out.push(`${v.id} (${v.impact}): ${v.help}, at ${at.join("; ")}${nodes.length > 3 ? ` and ${nodes.length - 3} more` : ""}`);
  }
  return out;
}

export type Expect = {
  name: string;
  /** The status it answers, or those it may answer; 200 when not given. */
  status?: number | number[];
  landmark?: (p: Page) => Locator;
  /** How long its landmark may take to show, when longer than an expectation's usual time. */
  landmarkMs?: number;
  /** Text it must show. */
  says?: RegExp;
  /** Text it must not show once it shows its landmark and what it says. */
  lacks?: RegExp;
  /** The address it settles on once its scripts have run. */
  url?: RegExp;
  /** What local storage holds before the page's first script runs, as a visitor's earlier visit left it. */
  storage?: Record<string, string>;
  /** Console errors it's allowed, matched against the message and the address it names. */
  allow?: RegExp;
  /** What it's set up with before it opens: a live row holds the page's feed of its swarm (e2e/live.mts). */
  before?: (p: Page) => Promise<void>;
  /** What it must do when used, tried once the rest holds. */
  act?: (p: Page) => Promise<void>;
  /** What axe leaves out of this page, which another row checks whole: a large file's linked code takes axe past a CI
   * runner's time on its own, and a small file's row checks the same links, colours and theme. */
  axeSkips?: string;
  /** Served whole before routing (proxy.ts), with no script: it follows the system's scheme in its own style, and
   * carries no data-theme. */
  bare?: true;
};

/** Opens path and checks what every page must hold to: its status, its landmark, no broken part, no member's script
 * run, well-formed structured data, the scheme the browser asks for, stillness when the reader asks for less motion, nothing wider than the screen, no
 * field a phone zooms into, no link on a swarm's page that its refresh prefetches again, no accessibility problem axe
 * finds at any impact, what it must do when used, and a quiet console. */
export async function check(page: Page, path: string, row: Expect) {
  const statuses = [row.status ?? 200].flat();
  const { problems, dialogs } = listen(page, () => page.url(), row.allow);
  await page.addInitScript(countFrames);
  await page.addInitScript(watchPrefetchOnSight);
  if (row.storage)
    await page.addInitScript((entries) => {
      for (const [k, v] of Object.entries(entries)) localStorage.setItem(k, v);
    }, row.storage);
  await row.before?.(page);
  const res = await page.goto(path, { waitUntil: "load" });
  expect(res, `${path} answered`).not.toBeNull();
  const got = res!.status();
  expect(statuses.includes(got), `${path} answered ${got}; it should answer ${statuses.join(" or ")}`).toBe(true);
  await expect(page.getByRole("main"), "the page has one main landmark").toHaveCount(1);
  if (row.landmark) await expect(row.landmark(page).first(), "the page has its landmark").toBeVisible({ timeout: row.landmarkMs });
  if (row.says) await expect(page.locator("main"), "the page says what it must").toContainText(row.says);
  if (row.url) await expect(page, "the page settles on its address").toHaveURL(row.url);
  if (row.lacks) await expect(page.locator("main"), "the page leaves out what it must").not.toContainText(row.lacks);
  // Drawn in the scheme the browser asks for: <html> names it, and the stylesheet's tokens for it apply.
  const scheme = test.info().project.use.colorScheme ?? "light";
  if (!row.bare) await expect(page.locator("html"), `the page is in the ${scheme} scheme`).toHaveAttribute("data-theme", scheme);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme), `the page is drawn in ${scheme}`).toBe(scheme);
  await expect(page.locator("body"), "no part of the page failed to render").not.toContainText(BROKEN);
  expect(await page.evaluate(() => (window as { __xss?: unknown }).__xss), "no member's script ran").toBeUndefined();
  expect(ldProblems(await page.locator('script[type="application/ld+json"]').allTextContents()), "its structured data parses and holds what its types need").toEqual([]);
  expect(dialogs, "no member's script opened a dialog").toEqual([]);
  await settle(page);
  expect(await motion(page), "nothing moves for a reader who asked for less motion").toEqual([]);
  expect(await overflow(page), "nothing reaches past the right edge").toEqual([]);
  expect(await zooms(page), "no field a phone zooms into as it takes focus").toEqual([]);
  expect(await terms(page), "a word of the glossary is marked where the page first uses it, once, never in a link or code").toEqual([]);
  if (got === 200) expect(await prefetchOnSight(page), "no link on a swarm's page prefetches its page again on each refresh").toEqual([]);
  // A page's title can arrive after its body, as Next streams the metadata a slow read holds up, and a refresh of the
  // page's data (AutoRefresh, Freshen) writes the head's metadata again, the title gone for that moment: the page must
  // have its title before axe looks, and axe's word that it has none counts only if it still has none once axe is done.
  await expect.poll(() => page.title(), { message: "the page has a title", timeout: 15_000 }).not.toBe("");
  const found = await violations(page, row.name, row.axeSkips);
  const titled = (await page.title()) !== "";
  expect(found.filter((v) => !(titled && v.startsWith("document-title "))), "no accessibility violations, at any impact").toEqual([]);
  if (row.act) await row.act(page);
  // Firefox lays out MathML as it parses, so a network chunk that ends inside a fraction or a script reports it as
  // invalid for that moment; it counts only if an element of its kind in the finished page really is.
  const midParse = (p: string) => {
    const tag = MATHML.exec(p)?.[1];
    return tag !== undefined && Object.hasOwn(CHILDREN, tag) ? tag : undefined;
  };
  const tags = [...new Set(problems.map(midParse).filter((t) => t !== undefined))];
  const want = Object.fromEntries(tags.map((t) => [t, CHILDREN[t as keyof typeof CHILDREN]]));
  if (tags.length && (await page.evaluate((w) => Object.entries(w).every(([t, n]) => [...document.querySelectorAll(t)].every((e) => e.children.length === n)), want)))
    problems.splice(0, problems.length, ...problems.filter((p) => midParse(p) === undefined));
  expect(problems, "the console stays quiet").toEqual([]);
}

const MATHML = /Invalid markup: Incorrect number of children for <(\w+)\/> tag/;
/** How many children each MathML element Firefox checks this way holds. */
const CHILDREN = { mfrac: 2, mroot: 2, msub: 2, msup: 2, munder: 2, mover: 2, msubsup: 3, munderover: 3 };

const TYPES = {
  png: /^image\/png/,
  svg: /^image\/svg\+xml/,
  json: /^application\/([\w.]+\+)?json/,
  xml: /^application\/([\w+]+\+)?xml/,
  csv: /^text\/csv/,
  bin: /^application\/octet-stream/,
};

/** What a fetched row holds: a PNG of some size, an SVG, JSON, XML in which members' text is escaped, or bytes, kept as
 * `cache` says where it says. With another status than 200, only the status. */
export async function resource(request: APIRequestContext, path: string, kind: keyof typeof TYPES, status = 200, cache?: RegExp) {
  const res = await request.get(path);
  expect(res.status(), `${path} answers ${status}`).toBe(status);
  if (status !== 200) return;
  expect(res.headers()["content-type"], `${path} is ${kind}`).toMatch(TYPES[kind]);
  if (cache) expect(res.headers()["cache-control"], `${path} is kept as long as it should be`).toMatch(cache);
  const body = await res.body();
  if (kind === "png") {
    expect(body.subarray(0, 8).toString("hex"), `${path} holds a PNG`).toBe("89504e470d0a1a0a");
    expect(body.length, `${path} holds a picture, not an empty card`).toBeGreaterThan(5000);
  } else if (kind === "svg") {
    expect(body.toString("utf8"), `${path} holds an SVG`).toMatch(/^<svg[\s>]/);
  } else if (kind === "xml") {
    const text = body.toString("utf8");
    expect(text, `${path} holds an XML document`).toMatch(/^<\?xml /);
    expect(text, `${path} holds no element a member wrote`).not.toMatch(/<(script|img|iframe|svg|a)[\s>]/i);
    expect(text.match(/&(?!(amp|lt|gt|quot|apos|#\d+|#x[0-9a-f]+);)[^\s]{0,20}/gi) ?? [], `${path} escapes every &`).toEqual([]);
  } else if (kind === "bin") {
    expect(body.length, `${path} holds bytes`).toBeGreaterThan(0);
  } else if (kind === "csv") {
    expect(body.toString("utf8"), `${path} holds a CSV that starts with its header`).toMatch(/^[a-z_]+(,[a-z_]+)*\r\n/);
  } else {
    expect(() => JSON.parse(body.toString("utf8")), `${path} holds JSON`).not.toThrow();
  }
}
