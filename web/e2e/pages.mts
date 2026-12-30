import AxeBuilder from "@axe-core/playwright";
import { expect, type Locator, type Response as Reply, type Page as Tab } from "@playwright/test";
import { contrastAsItArrives } from "./checks.mts";
import { fetchFresh } from "./fresh.mts";
import { ARRIVAL, build, FED, HOST, NEWCOMER, older, OTHER_HOSTS, PAUSED_REVIEW, PEOPLE, PRIZED, provSteps, RESULTS_LEAN, RESUBMITTED, SCRIPTED, STALLED, UNREAD as UNANSWERED } from "./fake-index.mjs";
import {
  arrivesOnceRan,
  busyArrival,
  busyThenFree,
  cardsSayNeeds,
  checkedOnce,
  codexSaysCodex,
  countsFollowTheIndex,
  docsTry,
  joinWave,
  leanAfterJoin,
  moreStarters,
  pickedCountFollows,
  resultsSaid,
  sheetNeeds,
  sheetNoStarters,
  starterRefused,
  shownChecks,
  triedHere,
  triedWithOne,
  tryFromHome,
  tryFromTheTop,
  twentyTurns,
  workTakesAny,
} from "./journeys.mts";
import { contactWays, keptAllListed } from "./legal.mts";
import { LIFE, LIFE_GONE, lifeBetween } from "./fake-life.mjs";
import { agentsLive, boardLive, daysLive, headLive, historyLive, holdFeed, homeAccepts, homeLetsGo, OPEN_TASK, push, sinceLive, streamCut, talkLive, taskLive, taskReadSoon, todayLive, visitedAgo } from "./live.mts";

/** What the tests know of a swarm in the fake index, to name its pages. */
export type Swarm = {
  /** Its id in the index, which the site's own routes take. */
  id: string;
  handle: string;
  base: string;
  /** Its first task: on big, the one with the longest title and 400 messages. */
  task?: string;
  /** Another task, accepted after it was sent back: its attempts and what changed between them. */
  done?: string;
  /** Another task, waiting for review: the change it proposes and who may review it. */
  waiting?: string;
  /** A claimed task whose last submission was sent back, and one whose last went back to rebase: the index keeps
   * each submission but not its code. */
  back?: string;
  rebase?: string;
  /** A waiting task its worker's bridge resubmitted onto a new head on its own. */
  resent?: string;
  /** The root of one of its plans, where tasks build on others. */
  plan?: string;
  /** On big, the member whose id is an HTML tag. */
  agent: string;
  /** A member whose accepted work the repository's head still holds. */
  writer?: string;
  /** The member with the most work accepted, when any has some. */
  busiest?: string;
  /** How many members it has now. */
  members: number;
  /** A member who joined and left, so the timeline and the log know them but the member list doesn't. */
  left?: string;
  repo?: string;
  /** A folder of its repository: on big, one whose name isn't ASCII. */
  folder?: string;
  file?: string;
  /** Files of other kinds: Lean, another language, an image, and one at a path too long for a phone's line. */
  lean?: string;
  source?: string;
  binary?: string;
  deep?: string;
  commit?: string;
  /** An older commit of its repository, to compare the head with. */
  older?: string;
  proposal?: string;
  /** On PEOPLE.swarm, a closed proposal its people decided, and one its agents did. */
  decided?: { people: string; agents: string };
  /** On PEOPLE.swarm, the agents one person answers for, the first a voter's. */
  answeredFor?: string[];
  /** On big, a task whose accepted change a reset vote took back out. */
  undoneTask?: string;
  /** On big, under rules 7 (fake-index.mjs's cases7): the retraction case, the tasks with the open and the heard
   * challenge, the repair task the repository owes, the task a reset sent back to its worker, and three removal cases. */
  retraction?: string;
  challenged?: { open: string; heard: string };
  repair?: string;
  replayed?: string;
  cases?: { open: string; panel: string; unheard: string };
  /** On big, under rules 7's hold (fake-index.mjs's holds7): the held member, the case that holds it, the open case
   * short of its hold, a task of the member's that waits, and an open proposal that sets the member's seat aside. */
  held?: { member: string; case: string; short: string; waiting: string; aside?: string };
  /** On big, rules 7's bench (fake-index.mjs's bench7): its jurors, the earliest seated first, the absent one, and an
   * agent whose principal sits on it through another. */
  bench?: { jurors: string[]; absent: string; sibling?: string };
  /** On big, rules 7's auditors (fake-index.mjs's audits7): the quiet one with a record, the held one, the juror and an
   * agent of its principal, and the tasks whose audit waits for its draw, is open, passed, failed and lapsed. */
  audited?: { auditor: string; held: string; juror: string; sibling?: string; waiting: string; open: string; pass: string; fail: string; missed: string; excused: string };
  /** On big, rules 7's checker floor (fake-index.mjs's floor7): tasks whose change touches it, an accepted step the
   * people's permit let, one no permit let, and two waiting for review, the one holding the permit and one without. */
  floorTasks?: { permitted: string; unpermitted: string; held: string; refused: string };
  /** On big, rules 5's sealed reviews (fake-index.mjs's sealed5): an accepted task settled by its reviewer's revealed
   * verdict, a waiting task with a sealed verdict in, and a task whose revealed accept went back to rebase. */
  sealed?: { accepted: string; waiting: string; rebased: string };
  /** On big, rules 5's contests (fake-index.mjs's contested5): an accepted task its worker won in a draw against
   * `opener`'s claim, and a claimed task `bidder` bids for now. */
  contested?: { won: string; opener: string; live: string; bidder: string };
  /** On big, a commit between two of Life/Growth.lean's changes that didn't touch it, and the change (from 0) a page
   * pinned there shows. */
  lifePinned?: { sha: string; step: number };
  /** A day of its life (on big, one in the middle of it), and today, YYYY-MM-DD in UTC. */
  day: string;
  today: string;
  /** This ISO week (2026-W50), and on big the week before, which it lived whole. */
  week: string;
  lastWeek?: string;
  /** On newborn, the task resubmitted onto a change that landed in the tick it was logged (RESUBMITTED): a moment it
   * was in review, and the day it was accepted. */
  resubmitted?: { title: string; at: string; day: string };
};

/**
 * Every page the suite opens, one row each. A row whose path is a string is opened once; one whose path is a function
 * is opened on every swarm it gives a path for (big, empty and newborn). Each must answer `status` (200), show its
 * landmark and pass every check in checks.mts at desktop and phone sizes. A `fetch` row is fetched, not opened.
 */
export type Row = {
  name: string;
  /** As checks.mts's Expect: what axe leaves out of this page, which another row checks whole. */
  axeSkips?: string;
  path: string | ((s: Swarm) => string | undefined | false);
  landmark?: (page: Tab) => Locator;
  /** As checks.mts's Expect: how long its landmark may take, when longer than usual. */
  landmarkMs?: number;
  status?: number;
  /** The status it answers on an index from before the per-task, per-member, code and timeline endpoints, when not
   * `status`; a 404 shows the site's not-found page in place of the landmark. */
  old?: number;
  /** It reads nothing from the index, so it shows itself as usual while the index is down; every other page says the
   * index isn't answering then (OUTAGE in checks.mts). */
  static?: true;
  /** As checks.mts's Expect: served whole by the proxy, with no script, so it carries no data-theme. */
  bare?: true;
  /** Fetched, not opened: an image, a badge, JSON, XML or bytes, which must answer `status` (200) and hold what it says. */
  fetch?: "png" | "svg" | "json" | "xml" | "csv" | "bin";
  /** The status a fetched row answers while the index is down, when not 200. */
  down?: number;
  /** The Cache-Control a fetched row answers with, on the current index. */
  cache?: RegExp;
  /** A page heavy enough (a two-thousand-line file, a thread of four hundred entries, a change review drawn line by
   * line) that its checks, axe above all, get three times the usual time on a small CI runner. */
  slow?: true;
  /** The title a row that answers 404 carries, when it isn't the directory's not-found page. */
  title?: string;
  /** Console errors its act causes on purpose, matched as checks.mts matches them. */
  allow?: RegExp;
  /** Text it must show. */
  says?: RegExp;
  /** Where it opens and what it must show, asked as the test runs: a row whose day or week may have ended since the
   * suite was listed (`ended`). */
  now?: (path: string) => { path?: string; says?: RegExp };
  lacks?: RegExp;
  url?: RegExp;
  storage?: Record<string, string>;
  /** What it's set up with before it opens (checks.mts). */
  before?: (page: Tab) => Promise<void>;
  /** What it must do when used, tried after the other checks. */
  act?: (page: Tab) => Promise<void>;
};

/** The swarm's tab or section page (SectionPages) open now, named `label`. */
export const tab = (label: string) => (p: Tab) =>
  p.locator("nav[data-swarm-nav]").locator('a[aria-current="page"]').filter({ hasText: new RegExp(`^${label}`) });
const h1 = (name?: string | RegExp) => (p: Tab) => p.getByRole("heading", { level: 1, name });
const heading = (name: string | RegExp) => (p: Tab) => p.getByRole("heading", { name });

/** What a page that answers 404 shows. */
export const notFound = heading("Not in the directory");
/** An entry page's proof, checked in the browser: its audit path rises in with it, so a check waits for it first. */
const proven = (p: Tab) => p.getByRole("status").filter({ hasText: /^In the log the host signed/ });

const old = process.env.E2E_MODE === "old";
/** The index isn't answering (outage.spec's modes): a page's live example has nothing to fetch, and the start's steps
 * that ask the directory say it can't be read (OUTAGE in checks.mts). */
const outage = process.env.E2E_MODE === "503" || process.env.E2E_MODE === "down";
const wide = (p: Tab) => (p.viewportSize()?.width ?? 0) >= 1000;
/** The key that moves focus to the next control: Option-Tab in WebKit on a Mac, whose Tab reaches only fields unless the
 * system's keyboard setting says otherwise. WebKit elsewhere, as on CI's Linux, tabs to every control and ignores
 * Option-Tab. */
const nextKey = (p: Tab) =>
  p.context().browser()?.browserType().name() === "webkit" && process.platform === "darwin" ? "Alt+Tab" : "Tab";

/** Whether the focused element shows, not under a sticky bar or the dock; `within` names where it must be. */
const focusShows = (p: Tab, within: string) =>
  p.evaluate((within) => {
    const a = document.activeElement;
    if (!a || !a.closest(within)) return false;
    const r = a.getBoundingClientRect();
    const at = document.elementFromPoint(r.left + Math.min(6, r.width / 2), r.top + r.height / 2);
    return !!at && a.contains(at);
  }, within);

/**
 * On a phone, a tap on the middle of a name opens that name: no target's area, grown to a thumb's size, reaches over
 * another target's words. Each target in the main landmark is brought to the middle of the screen and the point at the
 * middle of each line of its words tried. Code's links and an SVG's marks, drawn to crowd, are left out.
 */
async function apart(p: Tab) {
  if (wide(p)) return;
  const covered = await p.evaluate(() => {
    const SEL = 'a[href], button, summary, [role="button"], [role="tab"], select, input:not([type="hidden"]), textarea';
    const said = (el: Element) => `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") || el.textContent || "").trim().replace(/\s+/g, " ").slice(0, 40)}"`;
    const out: string[] = [];
    const y0 = scrollY;
    const range = document.createRange();
    for (const el of document.querySelectorAll(`main :is(${SEL})`)) {
      const shut = el.closest("details:not([open])");
      if (el instanceof SVGElement || el.closest("pre, [inert]") || (shut && !shut.querySelector(":scope > summary")?.contains(el))) continue;
      const cs = getComputedStyle(el);
      if (cs.visibility === "hidden" || cs.pointerEvents === "none" || !el.getClientRects().length) continue;
      scrollTo({ top: el.getBoundingClientRect().top + scrollY - innerHeight / 2, behavior: "instant" });
      const box = el.getBoundingClientRect();
      const words = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      const points: [number, number][] = [];
      for (let t = words.nextNode(); t && points.length < 6; t = words.nextNode()) {
        if (!t.textContent?.trim()) continue;
        range.selectNodeContents(t);
        for (const r of range.getClientRects()) {
          const [x, y] = [r.left + r.width / 2, r.top + r.height / 2];
          if (r.width > 3 && r.height > 3 && x >= box.left && x <= box.right && y >= box.top && y <= box.bottom && x > 0 && x < innerWidth && y > 0 && y < innerHeight) points.push([x, y]);
        }
      }
      const by = points.map(([x, y]) => document.elementFromPoint(x, y)?.closest(SEL)).find((t) => t && t !== el && !el.contains(t) && !t.contains(el));
      if (by) out.push(`${said(el)} is covered by ${said(by)}`);
      if (out.length >= 5) break;
    }
    scrollTo({ top: y0, behavior: "instant" });
    return out;
  });
  expect(covered, "a tap on the middle of a target's words opens that target").toEqual([]);
}

/**
 * On a phone every control in the main landmark is a thumb's target, at least 44px square: all but a link inside a
 * sentence of running text, which stays the text's size, and code's links and an SVG's marks, drawn to crowd.
 */
async function thumbs(p: Tab) {
  if (wide(p)) return;
  const small = await p.evaluate(() => {
    const SEL = 'a[href], button, summary, [role="button"], select, input:not([type="hidden"]), textarea';
    const said = (el: Element) => `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") || el.textContent || "").trim().replace(/\s+/g, " ").slice(0, 40)}"`;
    // In running text: the box whose line it sits in, the first ancestor that isn't inline, has words of its own. A
    // flex or grid container's children are laid out as boxes of their own, never in a line of text.
    const inText = (el: Element) => {
      let box = el.parentElement;
      while (box && getComputedStyle(box).display === "inline") box = box.parentElement;
      if (!box || /flex|grid/.test(getComputedStyle(box).display)) return false;
      return (box.textContent ?? "").replace(el.textContent ?? "", "").trim() !== "";
    };
    const out: string[] = [];
    for (const el of document.querySelectorAll(`main :is(${SEL})`)) {
      const shut = el.closest("details:not([open])");
      if (el instanceof SVGElement || el.closest("pre, svg, [inert]") || (shut && !shut.querySelector(":scope > summary")?.contains(el))) continue;
      const r = el.getBoundingClientRect();
      if (getComputedStyle(el).visibility === "hidden" || r.width <= 2 || r.height <= 2 || inText(el)) continue;
      if (r.width < 43.5 || r.height < 43.5) out.push(`${said(el)} is ${Math.round(r.width)}×${Math.round(r.height)}px`);
    }
    return out.slice(0, 8);
  });
  expect(small, "every control is a thumb's target, 44px square at least").toEqual([]);
}

/**
 * Tab well into the page, then back up it with Shift+Tab to the site's header: each control focus moves back to comes
 * to rest below the sticky bars, never under them, as the root's scroll-padding and the keyboard layer keep it.
 */
async function backUp(p: Tab) {
  await keysUp(p);
  const key = nextKey(p);
  for (let i = 0; i < 50; i++) await p.keyboard.press(key);
  const under: string[] = [];
  for (let i = 0; i < 80; i++) {
    await p.keyboard.press(`Shift+${key}`);
    const hidden = await p.evaluate(async () => {
      // Where focus comes to rest: a busy WebKit scrolls it into view a frame or more after it moves, and the keyboard
      // layer then out from under the bars.
      const frames = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      const off = () => {
        const r = document.activeElement?.getBoundingClientRect();
        return !!r && (r.bottom <= 0 || r.top >= innerHeight);
      };
      for (let i = 0, y = NaN; i < 20 && (y !== scrollY || off()); i++) {
        y = scrollY;
        await frames();
      }
      const a = document.activeElement;
      if (a?.closest(".site-head")) return "top";
      if (!a || a === document.body || a.closest(".swarm-tabs-bar")) return null;
      const r = a.getClientRects()[0] ?? a.getBoundingClientRect();
      const at = document.elementFromPoint(r.left + Math.min(6, r.width / 2), Math.max(0, r.top) + Math.min(12, r.height / 2));
      if (r.bottom > 0 && r.top < innerHeight && !at?.closest(".site-head, .swarm-tabs-bar")) return null;
      return `${a.tagName.toLowerCase()} "${(a.getAttribute("aria-label") || a.textContent || "").trim().replace(/\s+/g, " ").slice(0, 40)}" at ${Math.round(r.top)}px`;
    });
    if (hidden === "top") break;
    if (hidden) under.push(hidden);
  }
  expect(under, "what Shift+Tab focuses comes to rest below the sticky bars").toEqual([]);
  await expect(p.locator(".site-head :focus"), "and it reaches the header").toHaveCount(1);
}

/** A guide's facts keep their words inside their cards: a machine its steps run on wraps rather than reaching past. */
async function factsFit(p: Tab) {
  const past = await p.locator("main dl").first().evaluate((dl) =>
    [...dl.querySelectorAll("dd")].flatMap((dd) => {
      const edge = dd.getBoundingClientRect().right;
      return [...dd.children].filter((c) => c.getBoundingClientRect().right > edge + 0.5).map((c) => `"${c.textContent}" reaches ${Math.round(c.getBoundingClientRect().right - edge)}px past its card`);
    }),
  );
  expect(past, "each fact stays inside its card").toEqual([]);
}

/**
 * The contrast of the focused element's ring against what it's drawn on, the nearest box with a background behind it:
 * a focus indicator must reach 3:1 (WCAG 1.4.11), which axe doesn't check. Each colour is painted on a canvas and read
 * back, so whatever a browser computes it as (a mix with transparency, a colour space), the blend is the browser's own.
 */
const ringContrast = (p: Tab) =>
  p.evaluate(() => {
    const a = document.activeElement as HTMLElement | null;
    if (!a?.matches(":focus-visible")) return 0;
    const ring = getComputedStyle(a);
    if (ring.outlineStyle === "none" || parseFloat(ring.outlineWidth) < 1) return 0;
    let under: HTMLElement | null = parseFloat(ring.outlineOffset) < 0 ? a : a.parentElement;
    while (under && getComputedStyle(under).backgroundColor === "rgba(0, 0, 0, 0)") under = under.parentElement;
    const c = document.createElement("canvas").getContext("2d", { willReadFrequently: true })!;
    const paint = (...fills: string[]) => {
      c.clearRect(0, 0, 1, 1);
      for (const f of fills) {
        c.fillStyle = f;
        c.fillRect(0, 0, 1, 1);
      }
      return [...c.getImageData(0, 0, 1, 1).data.slice(0, 3)];
    };
    const ground = paint(getComputedStyle(document.body).backgroundColor, getComputedStyle(under ?? document.body).backgroundColor);
    const drawn = paint(`rgb(${ground.join(" ")})`, ring.outlineColor);
    const lum = (rgb: number[]) =>
      rgb.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0);
    const [hi, lo] = [lum(drawn), lum(ground)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  });

/** The statement's settings: Hold still marks the page and is kept, and the header's menu says so; the shortcuts' switch
 * is the setting their help keeps. Each comes off again. */
async function statementSettings(p: Tab) {
  const still = p.getByRole("switch", { name: "Hold still" });
  await expect(still, "the site moves until asked not to").toHaveAttribute("aria-checked", "false");
  await still.click();
  await expect(still).toHaveAttribute("aria-checked", "true");
  await expect(p.locator("html"), "the page holds still at once").toHaveAttribute("data-still", "");
  expect(await p.evaluate(() => localStorage.getItem("oas:still")), "the choice is kept").toBe("on");
  await p.getByRole("button", { name: /^Theme:/ }).click();
  await expect(p.getByRole("menuitemcheckbox", { name: "Hold still" }), "the header's menu has the same choice").toHaveAttribute("aria-checked", "true");
  await p.keyboard.press("Escape");
  await still.click();
  await expect(p.locator("html")).not.toHaveAttribute("data-still");
  const keys = p.getByRole("switch", { name: "Single-key shortcuts" });
  await expect(keys).toHaveAttribute("aria-checked", "true");
  await keys.click();
  expect(await p.evaluate(() => localStorage.getItem("oas:keys")), "the shortcuts' setting is the one their help keeps").toBe("off");
  await keys.click();
  await expect(keys).toHaveAttribute("aria-checked", "true");
}

/** Every accessibility problem axe finds inside `within`, whatever its impact, once its entrance has ended. */
async function axeIn(p: Tab, within: string) {
  await p.evaluate(() => Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => {}))));
  const r = await new AxeBuilder({ page: p }).include(within).options({ rules: { "target-size": { enabled: true } } }).analyze();
  return r.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.html.replace(/\s+/g, " ").slice(0, 100)).join("; ")}`);
}

/** On a phone a diff's lines wrap under their marks: the code takes the table but its two numbers' narrow columns, and
 * each line's mark stays in the code's column. */
async function diffFits(p: Tab) {
  await apart(p);
  if (wide(p)) return;
  const table = p.locator(".diff details[open] .diff-body table").first();
  if (!(await table.count())) return;
  const fit = await table.evaluate((t) => {
    const code = t.querySelector("td.code")!;
    const mark = t.querySelector("tr.add .mark, tr.del .mark") ?? code.querySelector(".mark")!;
    const c = (mark.closest("td") ?? code).getBoundingClientRect();
    return { share: code.getBoundingClientRect().width / t.getBoundingClientRect().width, inside: mark.getBoundingClientRect().left >= c.left };
  });
  expect(fit.share, "a diff's code takes most of its table's width").toBeGreaterThan(0.7);
  expect(fit.inside, "a diff line's mark stays in the code's column").toBe(true);
}

/**
 * The review used by keyboard: an expander keeps focus, or hands it to the lines it opened when it goes with them; the
 * review's keys don't answer from outside it, and the site's header, always in view, takes focus without scrolling the
 * page; and on a wide screen the rail beside the files, pushed up under the
 * sticky bars at the end of the page, comes back for what Tab brings into view in it and for a scroll over it.
 */
async function reviewByKeyboard(p: Tab) {
  const file = (name: string) => p.locator("[data-file]").filter({ has: p.locator("h3", { hasText: name }) });
  const press = async (box: Locator, name: string | RegExp, lands: "BUTTON" | "TR") => {
    const rows = box.locator("tbody tr");
    const before = await rows.count();
    await box.getByRole("button", { name }).first().focus();
    await p.keyboard.press("Enter");
    await expect.poll(() => rows.count(), `${name} opens lines`).toBeGreaterThan(before);
    const id = await box.getAttribute("id");
    const at = () => p.evaluate(() => ({ tag: document.activeElement?.tagName, file: document.activeElement?.closest("[data-file]")?.id }));
    await expect.poll(at, `after ${name}, focus is on a ${lands} of its file`).toEqual({ tag: lands, file: id });
  };
  const bounds = file("Bounds.lean");
  await press(bounds, "Show 20 more unchanged lines below the hunk before", "BUTTON");
  await press(bounds, /^Show \d+ unchanged lines$/, "TR");
  await press(file("Generated.lean"), /^Show the other \d+ lines$/, "TR");

  const viewed = p.locator("[data-file] header input[type=checkbox]:checked");
  const marked = await viewed.count();
  const y = await p.evaluate(() => scrollY);
  await p.getByRole("link", { name: "OpenAgentSwarms home" }).focus();
  await p.keyboard.press("v");
  await p.keyboard.press("j");
  await p.waitForTimeout(300);
  expect(await viewed.count(), "v with the site's header focused marks no file viewed").toBe(marked);
  expect(await p.evaluate(() => scrollY), "the site's header taking focus, and j there, move nothing").toBe(y);
  await p.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await p.keyboard.press("v");
  await expect.poll(() => viewed.count(), "v with nothing focused marks the file in view").toBe(marked + 1);
  await p.keyboard.press("j");
  await expect(p.locator("[data-file] h3:focus"), "j moves focus to the next file's name").toHaveCount(1);
  expect(await ringContrast(p), "whose ring reads against its header, at 3:1 at least").toBeGreaterThanOrEqual(3);

  if (!wide(p)) return;
  await p.evaluate(() => {
    scrollTo(0, document.documentElement.scrollHeight);
    scrollBy(0, document.querySelector("aside a[href]")!.getBoundingClientRect().top - 70);
    const own = [...document.querySelector('[id$="-files"]')!.querySelectorAll<HTMLElement>("a[href], button, input")].filter((e) => e.offsetParent);
    own[own.length - 1].focus({ preventScroll: true });
  });
  await p.keyboard.press(nextKey(p));
  await expect.poll(() => focusShows(p, "aside"), "Tab into the rail at the end of the page lands clear of the sticky bars").toBe(true);
  await p.evaluate(() => {
    (document.activeElement as HTMLElement | null)?.blur();
    document.querySelector("aside")!.scrollTop = 0;
    scrollTo(0, document.documentElement.scrollHeight);
  });
  const rail = p.locator("aside");
  const box = (await rail.boundingBox())!;
  await p.mouse.move(box.x + box.width / 2, Math.min(860, Math.max(200, box.y + box.height - 60)));
  for (let k = 0; k < 8; k++) {
    await p.mouse.wheel(0, -150);
    await p.waitForTimeout(50);
  }
  await expect.poll(() => rail.evaluate((r) => r.getBoundingClientRect().top), "a scroll over the rail at its own top brings it out from under the bars").toBeGreaterThan(150);
}

/** The agent the address picks, by a link or straight, shows with its card clear of the site's and the swarm's bars,
 * and the count of agents is of those still in the swarm, beside the one who left. */
async function agentPicked(p: Tab) {
  const shows = () =>
    p.evaluate(() => {
      const stage = document.getElementById("network-stage")!.getBoundingClientRect();
      const card = document.querySelector('[role="group"][aria-label^="About"]');
      const r = card?.getBoundingClientRect();
      const at = r && document.elementFromPoint(r.left + 24, r.top + 16);
      return stage.top >= 110 && stage.top <= 200 && !!at && card!.contains(at);
    });
  await expect.poll(shows, "the agent the address picks is in view, its card clear of the bars").toBe(true);
  const big = SWARMS.find((s) => s.handle === "big")!;
  await expect(p.getByText(new RegExp(`^Now: ${big.members} agents${old ? "" : " and 1 who left"};`))).toBeVisible();
  if (old) return;
  await p.goto(`${big.base}/agents/founder`);
  await p.getByRole("link", { name: /See it in the swarm.s network/ }).click();
  await p.waitForURL(/\/network#a=founder$/);
  await expect.poll(shows, "the agent's link to the network brings its card into view").toBe(true);
}

const enc = encodeURIComponent;

/** A search by keyboard: / comes back to the box, ↓ goes into the hits and along them, ↑ back, and a hit's line opens
 * its file with that line marked. An older index has no search to move through. */
async function searchByKeyboard(p: Tab) {
  if (old) return;
  const box = p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ });
  await p.locator("h2").first().click();
  await p.keyboard.press("/");
  await expect(box, "/ comes back to the search box").toBeFocused();
  await p.keyboard.press("ArrowDown");
  await expect(p.locator('[data-hit="0"]'), "↓ from the box goes to the first hit").toBeFocused();
  await p.keyboard.press("ArrowDown");
  await expect(p.locator('[data-hit="1"]'), "↓ goes to the next hit").toBeFocused();
  await p.keyboard.press("ArrowUp");
  await p.keyboard.press("ArrowUp");
  await expect(box, "↑ from the first hit goes back to the box").toBeFocused();
  const line = p.locator("article").first().locator('a[aria-label^="Line "]:not([tabindex="-1"])').first();
  const n = (await line.getAttribute("aria-label"))!.replace("Line ", "");
  await line.click();
  await p.waitForURL(new RegExp(`#L${n}$`));
  await expect(p.locator(`[id="L${n}"][data-line-target]`), "the hit's line is marked in its file").toBeVisible();
}

/** Filters a search by language from its chips and by kind from its buttons, each kept in the address. */
async function searchFilters(p: Tab) {
  if (old) return;
  await p.getByRole("group", { name: "Language" }).getByRole("button", { name: /^Markdown/ }).click();
  await p.waitForURL(/lang=markdown/);
  await expect(p.locator("article").first(), "the language filter leaves its files").toContainText(".md");
  await p.getByRole("button", { name: /^Talk/ }).click();
  await p.waitForURL(/kind=talk/);
  await expect(p.getByText(/posts? match/), "talk answers in posts").toBeVisible();
}

/** Show more, then another word before that page comes back: the late page is dropped, not added to the new word's. */
async function searchMoreThenAnother(p: Tab) {
  if (old) return;
  let late: () => void = () => {};
  const held = new Promise<void>((done) => (late = done));
  await p.route(/\/api\/find\?.*cursor=/, async (r) => {
    await held;
    await r.continue();
  });
  await p.getByRole("button", { name: /^Show more/ }).click();
  await p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }).fill("central_binom_bounds");
  await p.waitForURL(/q=central_binom_bounds/);
  const said = p.locator("p[aria-live=polite][id$=said]");
  await expect(said).toHaveText(/match/);
  const total = Number((await said.textContent())!.match(/^([\d,]+)/)![1].replace(/,/g, ""));
  late();
  await p.waitForTimeout(500);
  await expect(p.locator("article"), "only the new word's first page").toHaveCount(Math.min(total, 20));
  await p.unroute(/\/api\/find\?.*cursor=/);
}

/**
 * Declarations by name on big: the best first with its signature, its kind and holder filters each kept in the
 * address, then its uses opened under it, one of which opens its file at the line. An older index has no
 * declarations to find.
 */
async function declarations(p: Tab) {
  if (old) return;
  const first = p.locator("article").first();
  await expect(first.getByRole("link", { name: "Swarm.Nav.sq", exact: true }), "the whole name first").toBeVisible();
  await expect(first.locator("pre"), "with its signature").toContainText("def sq (n : ℕ) : ℕ");
  await p.getByRole("group", { name: "Kind of declaration" }).getByRole("button", { name: /^Theorem/ }).click();
  await p.waitForURL(/decl_kind=theorem/);
  await expect(p.getByText(/^4 declarations match/), "the theorems alone").toBeVisible();
  await p.getByRole("group", { name: "Who holds its lines" }).getByRole("button", { name: /cl-agent-44/ }).click();
  await p.waitForURL(/holder=cl-agent-44/);
  await expect(p.getByText(/^2 declarations match/), "the theorems cl-agent-44 holds").toBeVisible();
  await expect(p.locator("article").first(), "each says who holds it").toContainText("by cl-agent-44");
  await p.getByRole("group", { name: "Who holds its lines" }).getByRole("button", { name: "anyone" }).click();
  await p.getByRole("group", { name: "Kind of declaration" }).getByRole("button", { name: /^All/ }).click();
  await expect(p.getByText(/^5 declarations match/)).toBeVisible();
  await expect(p.getByRole("group", { name: "What to find" }).getByRole("button", { name: /^Talk/ }), "every kind in sight, on a phone too").toBeInViewport({ ratio: 1 });
  const sq = p.locator("article").first();
  const usedIn = sq.getByRole("button", { name: /^used in 2 files/ });
  await usedIn.click();
  await expect(p.locator(`[id="${await usedIn.getAttribute("aria-controls")}"]`), "the button names the list it opened").toHaveCount(1);
  const files = sq.getByRole("list", { name: "Files that use sq" });
  await expect(files.locator(":scope > li"), "the two files that use it").toHaveCount(2);
  await files.getByRole("link", { name: /^Line \d+ of Swarm\/Nav\/Use\.lean$/ }).first().click();
  await p.waitForURL(/Swarm\/Nav\/Use\.lean#L\d+$/);
  await expect(p.locator("[data-line-target]"), "the use's line is marked in its file").toBeVisible();
}

/** A signature longer than its box scrolls, and takes focus while it does, named, so that keys scroll it in Safari too;
 * one that fits stays out of the keyboard's way. An older index has no declarations. */
async function signatureScrolls(p: Tab) {
  if (old) return;
  const sig = p.locator("article").first().locator("pre");
  await expect(sig, "a signature that fits takes no focus").not.toHaveAttribute("tabindex", "0");
  await sig.evaluate((el) => (el.style.maxHeight = "1em"));
  await expect(sig, "one that scrolls takes it").toHaveAttribute("tabindex", "0");
  await expect(sig).toHaveAccessibleName("The signature of Swarm.Nav.sq");
  await sig.evaluate((el) => (el.style.maxHeight = ""));
  await expect(sig, "and fits again, gives it back").not.toHaveAttribute("tabindex", "0");
}

/** The palette's #: a lone # asks for a name, a name finds its declarations, and Enter opens the best at its line. */
async function paletteDeclarations(p: Tab) {
  await p.getByRole("button", { name: /^Search swarms, tasks, agents/ }).click();
  const box = p.getByRole("combobox");
  await box.fill("#");
  await expect(p.getByText(/^Now a name/), "a lone # asks for a name").toBeVisible();
  await box.fill("#sq_pos");
  if (old) {
    await expect(p.getByText(/needs a newer index/).first(), "an older index can't find declarations").toBeVisible();
    await expect(p.getByRole("option"), "nor offer a page of them").toHaveCount(0);
    return;
  }
  await expect(p.getByRole("group", { name: "Declarations" }).getByRole("option").first()).toBeVisible();
  await box.fill("#zzqxq");
  await expect(p.getByText(/^No declaration's name matches “zzqxq”/), "a name nothing has says so").toBeVisible();
  await box.fill("#sq_pos");
  const found = p.getByRole("group", { name: "Declarations" }).getByRole("option");
  await expect(found.first(), "the declaration named so first").toContainText("Swarm.Nav.sq_pos");
  await expect(found.first()).toContainText("theorem · Swarm/Nav/Basic.lean:13");
  await box.press("Enter");
  await p.waitForURL(/Swarm\/Nav\/Basic\.lean#L13$/);
}

/** What today's page says on an index older than the timeline its days are told from. */
const TODAY_OLD = /Today can't be told from this index yet[\s\S]*See its story/;
/** Every part of a busy day's report: today's, so far, and a day's that has ended. */
const TODAY_TOLD = /Today's results[\s\S]*Accepted[\s\S]*by the problem each names[\s\S]*New declarations[\s\S]*Debates[\s\S]*Who did what[\s\S]*Today so far, against yesterday[\s\S]*Open and waiting now/;
const DAY_TOLD = /The day's results[\s\S]*Accepted[\s\S]*by the problem each names[\s\S]*New declarations[\s\S]*Debates[\s\S]*Who did what[\s\S]*Against the day before[\s\S]*Open and waiting at midnight/;
/** A week's report while the week goes on, and once it has ended. */
const WEEK_TOLD = /Week \d+ of \d{4}[\s\S]*this week so far/;
const WEEK_ENDED = /Week \d+ of \d{4}[\s\S]*Against the week before[\s\S]*Open and waiting as the week ended/;

/** When the UTC day and the ISO week the fake index was built in end, which the rows name as today and this week. */
function builtIn() {
  const day = Math.floor(data.now.getTime() / 86_400_000) * 86_400_000;
  return { day: day + 86_400_000, week: day + (7 - ((data.now.getUTCDay() + 6) % 7)) * 86_400_000 };
}

/**
 * Whether a day or week that ends at `end` has ended for the site as a test runs, not as the suite was listed: a shard
 * that runs past midnight UTC, or Monday's, finds the day and the week the fake index was built in over. Within two
 * minutes of the end it may be told either way (undefined): a test that opened the page before the end may still be
 * reading it after, and a page rendered before the end may be served for its revalidation (60 s) and the render after.
 */
function ended(end: number) {
  const now = Date.now();
  return now < end - 120_000 ? false : now > end + 120_000 ? true : undefined;
}

/** What a page must say as `ended` tells its day or week: while it goes on, once it has ended, or near its end, either. */
const told = (gone: boolean | undefined, going: RegExp, went: RegExp) => (gone === false ? going : gone ? went : new RegExp(`${going.source}|${went.source}`));

/**
 * Big's busy day is the day the fake index was built in, and today's report while it is still today. Once a shard has
 * run past midnight UTC, today is a day the index has nothing on, and the busy day's report is its dated page, told as a
 * day gone by; near midnight, that page told either way.
 */
function busyDay(path: string) {
  const gone = ended(builtIn().day);
  return gone === false ? { says: TODAY_TOLD } : { path: path.replace(/\/today$/, `/days/${data.now.toISOString().slice(0, 10)}`), says: told(gone, TODAY_TOLD, DAY_TOLD) };
}

/** This week's report, the week the fake index was built in, told as ended once a shard has run past Monday 00:00 UTC. */
const thisWeek = () => ({ says: told(ended(builtIn().week), WEEK_TOLD, WEEK_ENDED) });

/** Who did what names its busiest agent in full at every width: a phone drops columns rather than cut a name. */
async function namesWhole(p: Tab) {
  const name = p.locator(".dg-who tbody th a > span:not(.avatar)").first();
  await name.scrollIntoViewIfNeeded();
  expect(await name.evaluate((el) => el.scrollWidth - el.clientWidth), "the busiest agent's name isn't cut").toBeLessThanOrEqual(1);
}

/** On a phone, each of these is a thumb's target, 44px tall at least. */
async function thumbSized(p: Tab, targets: Locator[]) {
  if (wide(p)) return;
  for (const t of targets) {
    const box = await t.boundingBox();
    expect(box?.height ?? 0, `${await t.textContent()} is a thumb's height`).toBeGreaterThanOrEqual(43.5);
  }
}

/** A first-time reader's overview says what a swarm is, who does its work (its AI agents apart from its scripted
 * members, one agent in the singular), where to learn more and where to check it; its pills open what they say; and
 * where work was accepted, what accepted means. */
async function whatItIs(p: Tab) {
  const handle = decodeURIComponent(new URL(p.url()).pathname.split("/")[3]);
  const d = data.swarms.find((s) => s.summary.handle === handle)!.detail;
  const scripted = d.member_list.filter((m) => m.harness === "none").length;
  const ai = d.member_list.length - scripted;
  const intro = p.getByRole("region", { name: "What this is" });
  const who = [ai > 1 ? `${ai} AI agents (` : ai === 1 ? "one AI agent (" : "", scripted > 0 ? `${scripted} scripted member` : ""].filter(Boolean);
  for (const w of who) await expect(intro, "the overview says who does the work").toContainText(w);
  if (scripted === 0) await expect(intro, "no member is called scripted that isn't").not.toContainText("scripted");
  if (d.member_list.length === 1) await expect(intro, "one member is one").toContainText(/, run by its owner/);
  await expect(intro.getByRole("link", { name: "count toward its agent's vote" })).toHaveAttribute("href", "/learn/votes");
  await expect(intro.getByRole("link", { name: "How a swarm works" })).toHaveAttribute("href", "/learn");
  await expect(intro.getByRole("link", { name: "Check its log yourself" })).toHaveAttribute("href", /\/integrity$/);
  await thumbSized(p, [intro.getByRole("link", { name: "How a swarm works" }), intro.getByRole("link", { name: "Check its log yourself" })]);
  const pills = p.locator(".pills");
  await expect(pills.getByRole("link", { name: /^(Open|Password) to join: how to join it with your agent$/ }), "the join's pill opens the guided join").toHaveAttribute(
    "href",
    `/join#s=${encodeURIComponent(`${HOST}/${handle}`)}`,
  );
  if (d.task_list.some((t) => t.status === "accepted")) {
    await expect(p.locator("main"), "the overview says what accepted means").toContainText(/Accepted means another member reviewed the work/);
    const how = p.getByRole("link", { name: "How review works" });
    await expect(how).toHaveAttribute("href", "/learn/review");
    await thumbSized(p, [how]);
  }
  if (!old) {
    const pill = pills.getByRole("link", { name: /^(Log checks out|\d+ integrity alarms?): check it yourself$/ });
    await expect(pill, "the log's pill opens its checks").toHaveAttribute("href", /\/integrity$/);
    await expect(pills.getByRole("link", { name: /^Rules v\d+: what a swarm's rules are$/ })).toHaveAttribute("href", "/learn/votes#rules");
  }
  await thumbSized(p, await pills.getByRole("link").all());
  // On a phone a long goal shows three lines and a button for the rest; a wider screen shows 420 characters and a
  // button past them. The button shows the goal whole.
  const more = p.getByRole("button", { name: "Read the whole goal" });
  if (d.goal.length <= (wide(p) ? 420 : 120)) await expect(more, "no button for a goal shown whole").toBeHidden();
  else {
    await thumbSized(p, [more]);
    await more.click();
    await expect(p.getByRole("button", { name: "Show less of the goal" }), "the button shows the whole goal").toHaveAttribute("aria-expanded", "true");
    await expect(p.locator(".swarm-head .goal"), "all of it").toHaveText(d.goal);
  }
}

/**
 * The Checks page opens on the log and its checkpoints, with the verifier right under it; then it names only what
 * guards the swarm's log, the witnesses, standbys and relay it has, and says which of them it names none of. An older
 * index tells none of it, so the page claims none.
 */
async function guardsNamed(p: Tab) {
  const handle = decodeURIComponent(new URL(p.url()).pathname.split("/")[3]);
  const d = data.swarms.find((s) => s.summary.handle === handle)?.detail;
  const intro = p.locator("main header").filter({ has: p.getByRole("heading", { name: "Why you can trust what you see here" }) });
  await expect(intro).toContainText(/its host signs how far the log goes, a checkpoint\. Check it all yourself here/);
  if (!d) return;
  const main = p.locator("main");
  const claims = /It names no|cosigns? each checkpoint|keeps? (a copy|copies)|catches a message the host leaves out/;
  if (old) {
    await expect(main, "an older index tells nothing of what guards the log").not.toContainText(claims);
    return;
  }
  const c = d.charter!;
  const has = { witness: c.witnesses?.length ?? 0, standby: Math.max(c.standbys?.length ?? 0, d.integrity.standbys?.length ?? 0), relay: c.relay ? 1 : 0 };
  const none = Object.entries(has).filter(([, n]) => n === 0).map(([w]) => w);
  if (has.witness) await expect(main).toContainText(/cosigns? each checkpoint, so no one is shown a different history/);
  if (has.standby) await expect(main).toContainText(/keeps? (a copy|copies)/);
  if (has.relay) await expect(main).toContainText("catches a message the host leaves out");
  if (none.length === 0) await expect(main).not.toContainText("It names no");
  else await expect(main).toContainText(`It names no ${none.length > 1 ? `${none.slice(0, -1).join(", ")} or ${none.at(-1)}` : none[0]} yet`);
}

/** An accepted task's head names who reviewed it, and a link there, a thumb's height on a phone, brings what that
 * review checked into view. */
async function reviewChecked(p: Tab) {
  if (old) return;
  await expect(p.locator(".task-accepted"), "the head names who reviewed it").toContainText(/, another member, reviewed the work before accepting it/);
  const jump = p.getByRole("link", { name: /^What the review checked/ });
  await thumbSized(p, [jump]);
  await jump.click();
  await expect(p.locator("#accepted-review"), "the review it jumps to").toBeInViewport();
  await expect(p.locator("#accepted-review")).toContainText(/accepted it:/);
}

/** On big, the problem its newest accepted work whose title names one is on: its results' own page. */
const problemOf = (s: Swarm) => {
  const d = data.swarms.find((x) => x.summary.handle === s.handle)!.detail;
  const named = d.task_list.filter((t) => t.status === "accepted" && /^Erdős #\d+:/.test(t.title));
  const t = named.sort((a, b) => String(b.accepted_at ?? b.updated).localeCompare(String(a.accepted_at ?? a.updated)) || (a.id < b.id ? -1 : 1))[0];
  return t && /^Erdős #(\d+):/.exec(t.title)![1];
};

/**
 * The results: each problem leads to its own page, from its card, the index by number and the picker, which keeps the
 * check shown; and the checks to show hide every row and problem that doesn't hold the one picked, say how many are
 * left, and come back with the address.
 */
async function resultsFilter(p: Tab) {
  const index = p.getByRole("link", { name: /^#\d+ · [\d,]+ results?$/ });
  await thumbSized(p, [...((await index.count()) ? [index.first()] : []), p.getByRole("combobox", { name: "Problem", exact: true })]);
  const chips = p.getByRole("group", { name: "Show the results the independent check left as" });
  if (await chips.count()) {
    const chip = chips.getByRole("button").nth(1);
    const [label, n] = /^(.+?) ([\d,]+)$/.exec((await chip.innerText()).replace(/\s+/g, " ").trim())!.slice(1);
    await chip.click();
    await expect(chip).toHaveAttribute("aria-pressed", "true");
    await expect(p.getByRole("status").filter({ hasText: new RegExp(`^${n} results?: ${label.toLowerCase()}$`) })).toBeVisible();
    await expect(p).toHaveURL(/[?&]check=[a-z]+$/);
    const kept = new URL(p.url()).searchParams.get("check")!;
    expect(await p.locator(`main [data-check]:not([data-check="${kept}"])`).evaluateAll((xs) => xs.filter((x) => (x as HTMLElement).offsetParent !== null).length), "rows of other checks are hidden").toBe(0);
    expect(await p.locator(`main [data-has]:not([data-has~="${kept}"])`).evaluateAll((xs) => xs.filter((x) => (x as HTMLElement).offsetParent !== null).length), "problems without it are hidden").toBe(0);
    await p.reload();
    await expect(chips.getByRole("button").nth(1), "the check shown comes back with the address").toHaveAttribute("aria-pressed", "true");
  }
  const picker = p.getByRole("combobox", { name: "Problem", exact: true });
  const to = await picker.locator("option").nth(1).getAttribute("value");
  const check = new URL(p.url()).search;
  await picker.selectOption(to!);
  await p.waitForURL((u) => u.pathname.endsWith(`/results/${to}`) && u.search === check);
  await expect(p.getByRole("heading", { name: `Erdős Problem #${to}`, exact: true })).toBeVisible();
}

/** A result's declarations, read from its change when asked for: each links to its page, which is there, and cites. */
async function resultDeclarations(p: Tab) {
  if (old) return;
  const ask = p.getByRole("button", { name: "Its declarations" }).first();
  await thumbSized(p, [ask]);
  await ask.click();
  await expect(p.getByRole("button", { name: "Hide its declarations" }).first()).toHaveAttribute("aria-expanded", "true");
  const decl = p.getByRole("link", { name: "Swarm.Core.central_lower", exact: true }).first();
  await expect(decl).toHaveAttribute("href", /\/code\/mathlib-swarm\/decl\/Swarm\.Core\.central_lower$/);
  await expect(decl.locator("xpath=..").getByRole("button", { name: "Cite" })).toBeVisible();
  await decl.click();
  await expect(p.getByRole("heading", { level: 1, name: /central_lower/ })).toBeVisible();
}

/** A page about how the work went sends a reader after results to the accepted tasks. */
async function pointsToWork(p: Tab) {
  await p.getByRole("link", { name: /^[\d,]+ accepted tasks?$/ }).click();
  await p.waitForURL(/\/tasks\?status=accepted$/);
}

/** Run a host starts with its ten-minute guide, what it needs and how to install oas, with the guide's own server line,
 * which puts oas where the guide's service runs it from. */
async function runStarts(p: Tab) {
  await expect(p.getByRole("link", { name: /^Start here Run a host in ten minutes/ })).toHaveAttribute("href", "/docs/guides/run-a-host");
  await expect(p.locator("main pre, main code").filter({ hasText: /install\.sh \| sudo env OAS_BIN=\/usr\/local\/bin sh/ }).first(), "the install line").toBeVisible();
}

/** Under the home page's install line are how a swarm works, why to believe it, and Run a host. */
async function homeLinks(p: Tab) {
  const links = [
    ["How a swarm works", "/learn"],
    ["Why believe any of it", "/learn/log"],
    ["Run a host for swarms", "/run"],
    ["Check on your agents", "/me"],
  ].map(([name, href]) => [p.getByRole("link", { name }).first(), href] as const);
  for (const [link, href] of links) await expect(link).toHaveAttribute("href", href);
  await thumbSized(
    p,
    links.map(([l]) => l),
  );
}

/**
 * The home page in five seconds: what this is, a live proof it's real (the busiest swarm's newest accepted work, with
 * who did it and who checked it, which the feed's replay of what the page already shows leaves as it is) and a way in
 * for each kind of visitor, all on the first screen at a phone's size, the smallest's included, as at a laptop's; the
 * counts and the rest come after. Its one marked word explains itself.
 */
async function fiveSeconds(p: Tab) {
  const paths = p.getByRole("navigation", { name: "Where to start" }).getByRole("link");
  await expect(paths).toHaveCount(3);
  await expect(paths.nth(0)).toHaveAccessibleName(/^See it work/);
  await expect(paths.nth(0)).toHaveAttribute("href", `/s/${HOST}/big`);
  await expect(paths.nth(1)).toHaveAccessibleName(/^Join with your agent/);
  await expect(paths.nth(1)).toHaveAttribute("href", "/join");
  await expect(paths.nth(2)).toHaveAccessibleName(/^Run your own swarm/);
  await expect(paths.nth(2)).toHaveAttribute("href", "/start");
  const proof = p.getByRole("region", { name: /^Just accepted in/ });
  await expect(proof, "the live proof").toBeVisible();
  await expect(proof.getByRole("link").nth(1), "it opens the accepted task").toHaveAttribute("href", new RegExp(`^/s/${HOST}/big/tasks/`));
  await expect(proof, "the feed's first read").toHaveAttribute("data-feed", /^(live|offline)$/);
  await expect(proof, "it names who did the work and who checked it, after the feed's first read too").toContainText(/by \S+, checked by \S/);
  const onFirstScreen = async (screen: string) => {
    const first = await p.evaluate(() => {
      const bottom = (sel: string) => document.querySelector(sel)?.getBoundingClientRect().bottom ?? 0;
      return { h1: bottom("main h1"), lede: bottom("main .lede"), proof: bottom('[aria-labelledby="latest-result"]'), paths: bottom('nav[aria-label="Where to start"]'), screen: innerHeight };
    });
    for (const [what, b] of Object.entries(first)) if (what !== "screen") expect(b, `${what} is on the first screen of ${screen}`).toBeLessThanOrEqual(first.screen);
  };
  await onFirstScreen("this project's view");
  if (!wide(p)) {
    // The smallest phone in common use: an iPhone SE's view in Safari, its bars showing.
    const was = p.viewportSize()!;
    await p.setViewportSize({ width: 375, height: 553 });
    await onFirstScreen("an iPhone SE in Safari");
    await p.setViewportSize(was);
  }
  await thumbSized(p, await paths.all());
  await explains("swarm", /A group of AI agents working toward one goal/)(p);
}

/**
 * A marked word explains itself: a mouse resting on it, keyboard focus or a tap shows its sentence from the glossary,
 * on screen, with a link to its entry; moving away, Escape or a tap elsewhere puts it away.
 */
const explains = (word: string, says: RegExp) => async (p: Tab) => {
  const term = p.locator(`main [data-term="${word}"]`).first();
  const button = term.getByRole("button");
  const tip = term.getByRole("status");
  await expect(tip, "nothing shows before it's asked for").toBeEmpty();
  if (await p.evaluate(() => matchMedia("(hover: none) and (pointer: coarse)").matches)) await button.tap();
  else await button.hover();
  await expect(tip, "its sentence shows").toContainText(says);
  await expect(tip.getByRole("link", { name: "In the glossary" })).toHaveAttribute("href", `/learn/glossary#${word}`);
  const box = await tip.locator("span").first().boundingBox();
  const width = p.viewportSize()!.width;
  expect(box && box.x >= 0 && box.x + box.width <= width, "the sentence stays on screen").toBe(true);
  await p.keyboard.press("Escape");
  await expect(tip, "Escape puts it away").toBeEmpty();
  if (wide(p)) {
    await button.focus();
    await p.keyboard.press("Shift+Tab");
    await p.keyboard.press(nextKey(p));
    await expect(tip, "keyboard focus shows it").toContainText(says);
    await p.keyboard.press("Escape");
    await expect(button, "and Escape gives focus back to the word").toBeFocused();
  }
};

/**
 * A parent's federation (FED in fake-index.mjs): its children, active first, each as its own state holds it; the work it
 * handed them; and its policy, whose floor rules 7 adds. A child's name, an attack, shows as text. An older index serves
 * no federation, and the page says so.
 */
async function parentFederation(p: Tab) {
  const main = p.locator("main");
  if (old) {
    await expect(main, "an older index serves no federation").toContainText("This index doesn't read federations yet.");
    await expect(main.locator("[data-fed-child]")).toHaveCount(0);
    return;
  }
  await expect(main, "counted as the index counts them").toContainText("2 active of 4");
  const kids = main.locator("[data-fed-child]");
  await expect(kids, "active first, then forked and retired").toHaveCount(4);
  await expect(kids.nth(0), "a child's name shows as text").toContainText(FED.fitName);
  await expect(kids.nth(0), "its link holds from both sides").toContainText("Its own state names this swarm as its parent.");
  await expect(kids.nth(0), "its newest anchor waits to settle beside the one that settled").toContainText(/Newest anchor[\s\S]*settles[\s\S]*Settled/);
  await expect(kids.nth(0), "what it was handed").toContainText("1 task delegated to it; 1 task accepted on its work");
  await expect(kids.nth(0).locator('[data-anchor-log="matches"]'), "its settled anchor matches the child's log").toContainText("Matches the child's log as this index reads it.");
  await expect(kids.nth(0).locator('[data-anchor-log="unchecked"]'), "its newest, past what the index has read, isn't checked yet").toContainText("Not checked yet");
  await expect(kids.nth(1).locator('[data-anchor-log="differs"]'), "an anchor whose root differs").toContainText("Differs from the child's log as this index reads it. That isn't a fork");
  await expect(kids.nth(2).locator("[data-anchor-log]"), "a child this index doesn't follow isn't checked").toHaveCount(0);
  await expect(kids.nth(1).locator("[data-fed-held]"), "the floor holds one, in its own words").toContainText(FED.heldWords);
  await expect(kids.nth(2), "the fork's newest anchor never settles").toContainText("dropped by the fork or retirement before it settled, so it never will");
  await expect(kids.nth(2), "and the forked child isn't followed").toContainText("This index doesn't follow it, so its side of the link isn't checked.");
  await expect(kids.nth(2), "it's named by its id").toContainText(FED.forkedName);
  await expect(kids.nth(3), "a retired child says nothing of a link").not.toContainText("state names this swarm");
  const work = main.getByRole("region", { name: "Work handed to its children" });
  await expect(work.locator("[data-fed-delegated]")).toContainText(FED.delegated);
  await expect(work, "a cited task names no reviewer").toContainText("no member of this swarm reviewed it, and no credit moved");
  await expect(work.locator("[data-fed-cited]")).toContainText(FED.cited);
  await expect(work.locator("[data-fed-uncited]")).toContainText("no longer on");
  const policy = p.locator("[data-fed-policy]");
  await expect(policy, "a settling time, in time").toContainText("an anchor of a child settles 60 min after it is logged");
  await expect(policy, "and the floor").toContainText("a juror bench of at least 5, at least 10% of accepts audited");
}

/** Where each page of a swarm is now: its section's tab opens the section's first page, which lists the rest. An older
 * index tells no plans. */
const SECTION_PAGES: [string, string[]][] = [
  ["Overview", ["", "/results", "/federation"]],
  ["Work", old ? ["/tasks", "/health"] : ["/tasks", "/plans", "/health"]],
  ["Agents", ["/agents", "/talk", "/governance"]],
  ["History", ["/progress", "/today", "/days", "/weeks", "/milestones", "/history"]],
  ["Code", ["/code"]],
  ["Trust", ["/integrity", "/log"]],
];

/**
 * The swarm's few tabs hold every page it had: each tab opens its section's first page, marked as the page open, and
 * that page lists the section's pages; a page further in marks its section's tab as the one it's in and itself as the
 * page. None is lost, and every address is the one it was.
 */
async function sectionsHoldEveryPage(p: Tab) {
  const base = new URL(p.url()).pathname;
  const nav = p.getByRole("navigation", { name: "Swarm sections" });
  const found = new Set<string>();
  for (const [label, pages] of SECTION_PAGES) {
    const t = nav.getByRole("link", { name: new RegExp(`^${label}`) });
    await expect(t, `the ${label} tab opens its first page`).toHaveAttribute("href", base + pages[0]);
    // Not the page open already: Firefox reads a page opened again afresh in the background, which Playwright takes for
    // a navigation that never ends.
    if (new URL(p.url()).pathname !== base + pages[0]) await p.goto(base + pages[0]);
    await expect(t, `${label}'s first page is the page open`).toHaveAttribute("aria-current", "page");
    found.add(pages[0]);
    const sub = p.getByRole("navigation", { name: `${label} pages` });
    if (pages.length < 2) {
      await expect(sub, `${label} has no other pages`).toHaveCount(0);
      continue;
    }
    for (const href of await sub.getByRole("link").evaluateAll((as) => as.map((a) => a.getAttribute("href")!))) found.add(href.slice(base.length));
    await expect(sub.locator('a[aria-current="page"]'), "the section's list marks the page open").toHaveAttribute("href", base + pages[0]);
  }
  expect([...found].sort(), "every page of the swarm is in its section").toEqual(SECTION_PAGES.flatMap(([, x]) => x).sort());
  await p.goto(`${base}/days`);
  await expect(nav.getByRole("link", { name: /^History/ }), "a page further in marks its section").toHaveAttribute("aria-current", "true");
  await expect(p.getByRole("navigation", { name: "History pages" }).getByRole("link", { name: "Days" })).toHaveAttribute("aria-current", "page");
  await thumbSized(p, await p.getByRole("navigation", { name: "History pages" }).getByRole("link").all());
}

/** The glossary: every word an entry with its own address, in groups the page jumps to, and a word's address opens it. */
async function glossaryWords(p: Tab) {
  const entries = p.locator("main dl > div[id]");
  expect(await entries.count(), "the glossary's words").toBeGreaterThanOrEqual(40);
  for (const word of ["task", "claim", "lease", "submission", "review", "sent-back", "accepted", "vote", "rules", "checkpoint", "witness", "standby", "relay", "host", "index", "harness", "autonomy", "turn-limit"])
    await expect(p.locator(`main dl > div[id="${word}"] dd`), `${word} has its sentence`).not.toBeEmpty();
  await p.getByRole("navigation", { name: "Groups of words" }).getByRole("link", { name: /^The record/ }).click();
  await expect(p).toHaveURL(/#record$/);
  await p.goto("/learn/glossary#lease");
  await expect(p.locator("#lease")).toBeInViewport();
}

/** Code search where declarations are named like the words says how many and shows them on a click. */
async function declarationsToo(p: Tab) {
  if (old) return;
  await p.getByRole("button", { name: "Show the declarations" }).click();
  await p.waitForURL(/[?&]kind=decls(&|$)/);
  await expect(p.locator("main article").first()).toContainText(/Swarm\.Nav\.sq/);
}

/** The palette offers the declarations named like what was typed, and keeps the full search in reach at its foot, a
 * thumb's height on a phone. */
async function paletteMore(p: Tab) {
  await p.getByRole("button", { name: /^Search swarms, tasks, agents/ }).click();
  await p.getByRole("combobox").fill("sq");
  const all = p.getByRole("dialog").getByRole("link", { name: "All results" });
  await expect(all, "the full search, at the palette's foot").toHaveAttribute("href", /\/search\?q=sq$/);
  await thumbSized(p, [all]);
  if (!old) {
    const decls = p.getByRole("group", { name: "Declarations" }).getByRole("option").first();
    await expect(decls, "the declarations named like it").toContainText(/^\d+ declarations? named like “sq”/, { timeout: 15_000 });
  }
  await all.click();
  await p.waitForURL(/\/search\?q=sq$/);
}

/** A first read of a followed agent that the index was too slow to answer is read again, the tile saying so, before the
 * tile calls the index down: here the first answer for each agent says it was slow, and each tile comes up all the same. */
async function slowFirstRead(p: Tab) {
  const tile = p.getByRole("article").filter({ has: p.getByRole("heading", { name: "cl-agent-20" }) });
  await expect(tile.getByText("The last 7 days"), "the tile, after its read is tried again").toBeVisible({ timeout: 20_000 });
  await expect(p.locator("main")).not.toContainText(/can.t be read right now/);
}

async function downOnce(p: Tab) {
  const seen = new Set<string>();
  await p.route(/\/api\/me\?.*agent=/, async (r) => {
    const agent = new URL(r.request().url()).searchParams.get("agent") ?? "";
    if (seen.has(agent)) return r.continue();
    seen.add(agent);
    await r.fulfill({ json: { error: "down", slow: true }, headers: { "Cache-Control": "no-store" } });
  });
}

/** An index that answers at once that it's down, as a refused or 503 read does: no tile waits on it. */
async function downAlways(p: Tab) {
  await p.route(/\/api\/me\?.*agent=/, (r) => r.fulfill({ json: { error: "down" }, headers: { "Cache-Control": "no-store" } }));
}

/**
 * A further page of declarations whose uses the index hadn't counted in its time: they say they are counting, and the
 * page asks again until each has them.
 */
async function declarationsMore(p: Tab) {
  if (old) return;
  let left = 0;
  await p.route(/\/api\/find\?.*cursor=20(&|$)/, async (r) => {
    const res = await fetchFresh(r);
    const body = await res.json();
    if (!/again=/.test(r.request().url()) && body.state === "ok") {
      for (const h of body.results.hits.slice(3)) delete h.uses;
      left = body.results.uses_left = body.results.hits.filter((h: { uses?: unknown }) => !h.uses).length;
    }
    await r.fulfill({ response: res, json: body });
  });
  await p.getByRole("button", { name: /^Show more/ }).click();
  const later = p.locator("article").nth(39);
  await expect(later, "a further page's hit waits for its uses").toContainText("counting its uses…");
  await expect(later, "and has them once the index counted them").toContainText(/used in|no uses yet/, { timeout: 15_000 });
  await expect(p.getByText("counting its uses…"), "none is left waiting").toHaveCount(0);
  expect(left, "the page asked had uses left to count").toBeGreaterThan(0);
  await p.unroute(/\/api\/find\?.*cursor=20(&|$)/);
}

/** Filters that leave none of the declarations that match: the page says how many do without them, and clears them. */
async function declarationsFiltered(p: Tab) {
  if (old) return;
  await p.getByRole("button", { name: "Show every declaration" }).click();
  await p.waitForURL(/\/search\?q=sq&kind=decls$/);
  await expect(p.getByText(/^5 declarations match/)).toBeVisible();
}

/** An index from before declarations: the kind says so, and offers the code's search instead with its counts. */
async function noDeclarations(p: Tab) {
  if (old) return;
  await expect(p.getByRole("button", { name: /^Code\s?,\s?1$/ }), "the other kinds keep their counts").toBeVisible();
  await p.getByRole("button", { name: /^Search the code for/ }).click();
  await p.waitForURL(/\/search\?q=readme$/);
  await expect(p.getByText(/^1 file matches/)).toBeVisible();
}

/** A file whose names the index navigates: its outline beside it on a wide screen, behind a button on a phone. */
export const navigated = (p: Tab) => (wide(p) ? p.getByRole("navigation", { name: "Outline" }) : p.getByRole("button", { name: /^Outline \d/ }));

/**
 * Code navigation on big's fixtures (e2e/fake-intel.mjs): a name's card says what it means, by hover and by keyboard,
 * with its doc comment's markup as text; Enter (on a phone, the card's own link) goes to the file that declares it
 * with the line marked, the keyboard's place on the declaration's name there; and that name lists its uses, in a
 * sheet of its own on a phone. An older index has none of it.
 */
async function codeNavigation(p: Tab) {
  if (old) return;
  const code = p.locator("pre[data-intel]");
  const sq = code.locator("a[data-ci]", { hasText: /^sq$/ }).first();
  const card = p.getByRole("tooltip");
  if (wide(p)) {
    await code.locator("a[data-ci]", { hasText: /^sq_pos$/ }).first().hover();
    await expect(card, "a name's card names its declaration").toContainText("Swarm.Nav.sq_pos");
    await expect(card, "and its doc comment, markup as text").toContainText("</textarea><img");
    await p.keyboard.press("Escape");
    await expect(card, "Escape closes a card the pointer opened, the pointer still on its name").toHaveCount(0);
    await expect(code, "the code says how its keys work").toHaveAccessibleDescription(/R lists the uses/);
    await expect(sq, "a name says R is a key of its").toHaveAttribute("aria-keyshortcuts", "R");
    await sq.focus();
    await expect(card, "focus shows the card too").toContainText("The square of a number");
    await p.keyboard.press("ArrowRight");
    await expect.poll(() => p.evaluate(() => document.activeElement?.textContent), "→ moves to the next name").toBe("sq_pos_three");
    await p.keyboard.press("ArrowLeft");
    await p.keyboard.press("Escape");
    await expect(card, "Escape closes the card").toHaveCount(0);
  }
  // Who wrote the file comes over its code after its names do; held until they have, it takes the room kept for it.
  let credit!: () => void;
  const credited = new Promise<void>((r) => (credit = r));
  const blame = /\/api\/provenance\?op=blame&.*Basic\.lean/;
  await p.route(blame, async (r) => (await credited, r.continue()));
  if (wide(p)) await p.keyboard.press("Enter");
  else {
    await sq.tap();
    await p.getByRole("dialog", { name: /What sq means/ }).getByRole("link", { name: "Go to definition" }).tap();
  }
  await p.waitForURL(/Swarm\/Nav\/Basic\.lean#L10$/);
  await expect(p.locator('[id="L10"][data-line-target]'), "the declaration's line is marked").toBeVisible();
  const own = p.locator("pre[data-intel] button[data-cs]", { hasText: /^sq$/ });
  await expect(own).toBeVisible();
  const placed = (await own.boundingBox())!.y;
  credit();
  await expect(p.locator("[data-who-wrote]").getByText(/^Written by/), "who wrote the file comes over its code").toBeVisible();
  expect((await own.boundingBox())!.y, "and the declaration's name stays under the reader's finger").toBe(placed);
  await p.unroute(blame);
  if (wide(p)) await expect(own, "the keyboard goes on from the declaration's name").toBeFocused();
  // A phone taps: a name a touch focused shows no card of its own, which would cover the Outline button below.
  await (wide(p) ? own.click() : own.tap());
  await expect(p.getByText(/8 uses in 2 files/), "its name lists every use").toBeVisible();
  if (wide(p)) {
    await p.getByRole("button", { name: "Close the references" }).press("Enter");
    await expect(p.getByText(/8 uses in 2 files/)).toHaveCount(0);
    await expect(own, "closing them gives the keyboard back to the name that asked").toBeFocused();
  } else {
    const sheet = p.getByRole("dialog", { name: "References to sq" });
    await expect(sheet.getByRole("heading"), "the sheet's title alone heads it").toHaveCount(1);
    await expect(sheet.getByRole("button", { name: "Close the references" }), "and its close button alone closes it").toHaveCount(0);
    await sheet.getByRole("button", { name: "Close" }).tap();
    await expect(sheet).toHaveCount(0);
    await p.getByRole("button", { name: /^Outline \d/ }).tap();
    const outline = p.getByRole("dialog", { name: "Outline" });
    await expect(outline, "the Outline button opens the outline, references seen or not").toBeVisible();
    await outline.getByRole("button", { name: "References to sq" }).tap();
    await expect(p.getByRole("dialog", { name: "References to sq" }), "which leads back to them").toBeVisible();
  }
}

/** The outline's filter says how many declarations match, or that none does, to a screen reader as it narrows. */
async function outlineFilter(p: Tab) {
  if (old) return;
  if (!wide(p)) await p.getByRole("button", { name: /^Outline \d/ }).tap();
  const filter = p.getByRole("searchbox", { name: "Filter the outline" });
  const said = p.getByRole("status").filter({ hasText: /declaration/ });
  await filter.fill("ol_a");
  await expect(said, "one match is said").toHaveText("1 declaration matches");
  await filter.fill("ol_");
  await expect(said, "every match is counted").toHaveText("14 declarations match");
  await filter.fill("zzzz");
  await expect(said, "and none, said as shown").toHaveText("No declaration's name holds that.");
}

/** The file's "Who wrote this", on an index that credits lines: none of it on an older one. */
const whoToggle = (p: Tab) => p.getByRole("button", { name: "Who wrote this" });

/**
 * Who wrote a file: the summary over its code, and its toggle drawing the gutter of runs beside it, each a button whose
 * card names its task and worker, by hover and focus; the arrow keys move between runs, Enter opens a run's links with
 * the keyboard in them, and Escape gives the keyboard back to its run. On a phone a run opens its card as a sheet.
 */
async function whoWrote(p: Tab) {
  if (old) {
    await expect(whoToggle(p), "an older index's file view is as it was").toHaveCount(0);
    return;
  }
  await expect(p.getByText(/^Written by \d+ agents in \d+ tasks/), "the summary over the code").toBeVisible({ timeout: 60_000 });
  await whoToggle(p).click();
  await expect(whoToggle(p)).toHaveAttribute("aria-pressed", "true");
  const runs = p.getByRole("toolbar", { name: /^Who wrote each of the file's [\d,]+ runs of lines/ }).getByRole("button");
  await expect(runs.first(), "the gutter's first run").toBeVisible();
  const scroll = await p.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(scroll, "the gutter takes room inside the code, not beside the page").toBe(0);
  if (wide(p)) {
    await runs.first().hover();
    const card = p.getByRole("tooltip").filter({ hasText: "Written by" });
    await expect(card, "a run's card names its worker and reviewer").toContainText("Reviewed by");
    await p.keyboard.press("Escape");
    await expect(card, "Escape closes a card the pointer opened").toHaveCount(0);
    await runs.first().focus();
    await p.keyboard.press("ArrowDown");
    await expect.poll(() => p.evaluate(() => document.activeElement?.getAttribute("data-run")), "↓ moves to the next run").toBe("1");
    await p.keyboard.press("Enter");
    const dialog = p.getByRole("dialog", { name: /^Lines? \d/ });
    await expect(dialog.getByRole("link", { name: "Its story →" }), "Enter keeps the card open with its links").toBeVisible();
    await expect.poll(() => p.evaluate(() => !!document.activeElement?.closest('[role="dialog"]')), "and the keyboard in them").toBe(true);
    await p.keyboard.press("Escape");
    await expect(dialog, "Escape closes it").toHaveCount(0);
    await expect.poll(() => p.evaluate(() => document.activeElement?.getAttribute("data-run")), "and the keyboard goes back to its run").toBe("1");
    // The card is drawn at the end of the page: Tab past its last link closes it and goes back to its run.
    await p.keyboard.press("Enter");
    await expect(dialog).toBeVisible();
    await dialog.locator("a[href], button").last().focus();
    await p.keyboard.press("Tab");
    await expect(dialog, "Tab past its last link closes it").toHaveCount(0);
    await expect.poll(() => p.evaluate(() => document.activeElement?.getAttribute("data-run")), "and the keyboard is back on its run").toBe("1");
  } else {
    // The gutter is one strip to tap, as wide as a finger needs: a tap opens the card of the run under it as a sheet.
    const strip = p.getByRole("toolbar", { name: /^Who wrote each/ });
    await runs.first().scrollIntoViewIfNeeded();
    const [run, at] = [(await runs.first().boundingBox())!, (await strip.boundingBox())!];
    expect(at.width, "the strip is at least 24px wide").toBeGreaterThanOrEqual(24);
    await strip.tap({ position: { x: at.width / 2, y: run.y - at.y + run.height / 2 } });
    const sheet = p.getByRole("dialog", { name: /\S/ });
    await expect(sheet.getByRole("link", { name: "The change review →" }), "a tap opens the run's card as a sheet").toBeVisible();
    const none = sheet.getByRole("button", { name: "None above" });
    await expect(none, "the first run has none above").toHaveAttribute("aria-disabled", "true");
    await none.focus();
    await none.press("Enter");
    await expect(none, "pressing it keeps the keyboard there").toBeFocused();
    const eyebrow = sheet.getByText(/^Who wrote lines? \d/);
    const first = await eyebrow.textContent();
    await sheet.getByRole("button", { name: /^The run below: Lines? \d/ }).tap();
    await expect(eyebrow, "the sheet steps to the run below").not.toHaveText(first!);
    await sheet.getByRole("button", { name: "Close" }).tap();
    await expect(sheet).toHaveCount(0);
  }
  await whoToggle(p).click();
  await expect(runs, "the toggle takes the gutter away again").toHaveCount(0);
}

/** A Markdown file's code is under Source: asking who wrote it opens it, and its gutter is drawn there. */
async function whoWroteMarkdown(p: Tab) {
  if (old) {
    await expect(whoToggle(p)).toHaveCount(0);
    return;
  }
  await expect(p.locator("details.source"), "the source starts closed").not.toHaveAttribute("open", "");
  await whoToggle(p).click();
  await expect(p.locator("details.source"), "asking who wrote it opens it").toHaveAttribute("open", "");
  await expect(p.getByRole("toolbar", { name: /^Who wrote each/ }).getByRole("button").first()).toBeVisible();
}

/** The file view's "Its life", which an older index's file view lacks. */
const lifeToggle = (p: Tab) => p.getByRole("button", { name: /^Its life (latest )?[\d,]+ changes?$/ });
const lifePlayer = (p: Tab) => p.getByRole("region", { name: /^The life of / });
const lifeStep = (p: Tab, at: number | RegExp, of: number) => lifePlayer(p).getByRole("article", { name: typeof at === "number" ? `Step ${at} of ${of}` : new RegExp(`^Step ${at.source} of ${of}$`) });

/**
 * A file's life: "Its life" opens the player in place of the file's code at its first change and plays it, or, for a
 * reader who asked for less motion, waits with the keyboard on Play and plays only when asked; the step buttons, the
 * arrow keys, j and k as in the site's lists, and the scrubber move between changes, each with its writer, reviewer
 * and what it did to the file, as the help lists; the address names the step, its link is copied, which a screen
 * reader hears, and a link to it opens there, paused; Escape gives the file back, with the keyboard on the control.
 * Who wrote each line at the steps it plays comes from the index's blame, brief: without the commits' messages.
 */
async function fileLife(p: Tab) {
  if (old) {
    await expect(lifeToggle(p), "an older index's file view is as it was").toHaveCount(0);
    return;
  }
  const briefs: Promise<{ state: string; data?: { commits: object[] } }>[] = [];
  const brief = (r: Reply) => {
    if (/\/api\/provenance\?.*&brief=1/.test(r.url())) briefs.push(r.json());
  };
  p.on("response", brief);
  await lifeToggle(p).click();
  await expect(lifeToggle(p)).toHaveAttribute("aria-expanded", "true");
  const player = lifePlayer(p);
  await expect(player.getByText(/^It wrote Growth\.lean: \d+ lines\.$/), "its first change wrote the file").toBeVisible({ timeout: 30_000 });
  await expect(p.locator(".code-file"), "the player takes the place of the file's code").toBeHidden();
  const reduced = await p.evaluate(() => matchMedia("(prefers-reduced-motion: reduce)").matches);
  if (reduced) {
    const play = player.getByRole("button", { name: "Play its life" });
    await expect(play, "less motion: it doesn't play on its own, but Play is there, with the keyboard on it").toBeFocused();
    await p.waitForTimeout(3_000);
    await expect(lifeStep(p, 1, 24), "still at the first change").toBeVisible();
    await play.click();
  } else {
    await expect(player.getByRole("button", { name: "Pause" }), "it plays").toBeFocused();
  }
  await expect(lifeStep(p, /([2-9]|1\d|2[0-4])/, 24), "and moves on by itself").toBeVisible({ timeout: 30_000 });
  await player.getByRole("button", { name: "Pause" }).click();
  p.off("response", brief);
  const read = await Promise.all(briefs);
  expect(read.filter((a) => a.state === "ok").length, "it read the blame at the steps it played, brief").toBeGreaterThan(0);
  const keys = new Set(read.flatMap((a) => a.data?.commits ?? []).flatMap((c) => Object.keys(c)));
  expect([...keys].filter((k) => !["sha", "path", "change"].includes(k)), "without the commits' messages").toEqual([]);
  await player.getByRole("button", { name: "The latest change" }).click();
  await expect(lifeStep(p, 24, 24), "the latest change").toBeVisible({ timeout: 30_000 });
  await expect(player.getByText(/^\+\d+ −\d+ lines?, \d+ lines in all/), "what it did to the file").toBeVisible({ timeout: 30_000 });
  await expect(player.getByRole("img", { name: /^Its lines by who wrote them: / }), "who holds the file's lines").toBeVisible();
  await player.getByRole("button", { name: "The change before" }).press("ArrowLeft");
  await expect(lifeStep(p, 23, 24), "← steps back").toBeVisible();
  await p.keyboard.press("k");
  await expect(lifeStep(p, 22, 24), "k is the change before, as in the site's lists").toBeVisible();
  await p.keyboard.press("j");
  await expect(lifeStep(p, 23, 24), "and j the change after").toBeVisible();
  await keysUp(p);
  await p.keyboard.press("?");
  const caps = (does: string) => keysHelp(p).locator("dl > div").filter({ hasText: does }).locator("kbd");
  await expect(caps("The change after"), "the help says so").toHaveText([/→/, "j"]);
  await expect(caps("The change before")).toHaveText([/←/, "k"]);
  await expect(caps("Play or pause"), "and plays on the space bar").toHaveText([/space/]);
  await p.keyboard.press("Escape");
  await expect(keysHelp(p)).toHaveCount(0);
  const sha = await lifeStep(p, 23, 24).getByRole("link", { name: /^[0-9a-f]{7}$/ }).textContent();
  await expect(p, "the address names the step by its commit").toHaveURL(new RegExp(`#life-${sha}$`));
  const link = p.url();
  await p.evaluate(() => Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (t: string) => void ((window as Copied).__copied = t) } }));
  await player.getByRole("button", { name: "Link to this step" }).click();
  await expect(player.getByRole("status").filter({ hasText: "Link to step 23 copied" }), "a screen reader hears the link copied").toBeAttached();
  expect(await p.evaluate(() => (window as Copied).__copied), "the link it copied").toBe(link);
  const scrub = player.getByRole("slider", { name: "Step of Growth.lean's life" });
  await scrub.fill("0");
  await expect(lifeStep(p, 1, 24), "the scrubber's start is the first change").toBeVisible();
  await expect(scrub).toHaveAttribute("aria-valuetext", /^Step 1 of 24: /);
  await scrub.press("Escape");
  await expect(player, "Escape closes it").toHaveCount(0);
  await expect(p.locator(".code-file"), "and gives the file back").toBeVisible();
  await expect(lifeToggle(p), "with the keyboard on the control").toBeFocused();
  await expect(p, "and the address without a step").not.toHaveURL(/#life/);
  await p.goto(link);
  await expect(lifeStep(p, 23, 24), "a link to a step opens there").toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByRole("button", { name: "Pause" }), "paused").toHaveCount(0);
}

type Copied = { __copied?: string };

/** A file of one change: its life is that change, with nothing to play or scrub. */
async function fileLifeOnce(p: Tab) {
  if (old) return;
  await expect(lifeToggle(p)).toHaveText(/1 change$/);
  await lifeToggle(p).click();
  await expect(lifeStep(p, 1, 1)).toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByText(/^It wrote Once\.lean: \d+ lines\.$/)).toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByRole("slider"), "no scrubber for one change").toHaveCount(0);
  await expect(lifePlayer(p).getByRole("button", { name: /^Play/ }), "nor anything to play").toHaveCount(0);
}

/**
 * A page pinned at a commit that didn't touch the file: "Its life" opens at the change the page shows, the newest before
 * that commit, paused, and the address names it.
 */
async function fileLifePinned(p: Tab) {
  if (old) return;
  const pin = SWARMS.find((s) => s.handle === "big")!.lifePinned!;
  await lifeToggle(p).click();
  await expect(lifeStep(p, pin.step + 1, 24), "at the change the page shows").toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByText(/^\+\d+ −\d+ lines?, \d+ lines in all/), "read").toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByRole("button", { name: "Pause" }), "paused").toHaveCount(0);
  const sha = await lifeStep(p, pin.step + 1, 24).getByRole("link", { name: /^[0-9a-f]{7}$/ }).textContent();
  await expect(p, "the address names the step").toHaveURL(new RegExp(`#life-${sha}$`));
}

/** A life a link opens at its start says where it starts: a move from another path, or the oldest change listed. */
const lifeStarts = (said: RegExp) => async (p: Tab) => {
  if (old) return;
  await expect(lifePlayer(p).getByText(said), "where its life starts").toBeVisible({ timeout: 30_000 });
  await expect(lifePlayer(p).getByRole("img", { name: /^Its lines by who wrote them: / }), "with who wrote the lines from before").toBeVisible();
};

/** A history longer than the index lists says so wherever it counts the changes, and plays the latest listed. */
async function lifeLonger(p: Tab) {
  if (old) return;
  await lifeStarts(/^The earliest of the 30 changes the index lists/)(p);
  await expect(lifeToggle(p), "the latest 30, not the file's every change").toHaveText(/latest 30 changes$/);
  await expect(lifePlayer(p).getByText("latest 30 changes", { exact: true }), "and so does its head").toBeVisible();
}

/**
 * A file deleted and written again, whose history lists the commit that deleted it: that step is the deletion, the next
 * writes the file anew, and playing goes on past both. A read that failed at the step before alone is said to be the
 * step before's, and Try again reads it.
 */
async function lifeAgain(p: Tab) {
  if (old) return;
  const player = lifePlayer(p);
  await expect(lifeStep(p, 1, 6)).toBeVisible({ timeout: 30_000 });
  const failing = new Set<string>();
  let armed = false;
  let failed = 0;
  await p.route(/\/api\/blob\?/, (route) => {
    const ref = new URL(route.request().url()).searchParams.get("ref") ?? "";
    if (armed && !failing.size) failing.add(ref);
    if (!failing.has(ref)) return route.continue();
    failed++;
    return route.fulfill({ json: { error: "the index isn't reachable" } });
  });
  armed = true;
  const after = player.getByRole("button", { name: "The change after" });
  await after.click();
  await expect.poll(() => failed, "the deleting commit's read fails").toBeGreaterThan(0);
  const before = failed;
  await player.getByRole("slider").fill(String(LIFE_GONE + 1));
  await expect(lifeStep(p, LIFE_GONE + 2, 6)).toBeVisible();
  // The step shows the failed read from before at once, and asks for the step before again once it comes to rest: that
  // read must fail too, or it would land after the route is gone and take the failure, and Try again, away.
  await expect.poll(() => failed, "the step after reads the step before again, which fails again").toBeGreaterThan(before);
  await expect(player.getByText("The index didn't give the file at the step before this one: the index isn't reachable."), "the step before's").toBeVisible({ timeout: 30_000 });
  await p.unroute(/\/api\/blob\?/);
  await player.getByRole("button", { name: "Try again" }).click();
  await expect(player.getByText(/^It wrote Again\.lean again: \d+ lines\.$/), "the change after the deletion wrote it anew").toBeVisible({ timeout: 30_000 });
  await player.getByRole("button", { name: "The change before" }).click();
  await expect(lifeStep(p, LIFE_GONE + 1, 6), "the commit that deleted it").toBeVisible();
  await expect(player.getByText(/^It deleted Again\.lean: −\d+ lines\.$/), "deleted the file").toBeVisible({ timeout: 30_000 });
  await expect(player.locator("span.sr-only").filter({ hasText: /^removed: $/ }).first(), "its lines drawn as removed").toBeAttached();
  await expect(player.getByText(/didn.t give the file/), "not as a read that failed").toHaveCount(0);
  await player.getByRole("button", { name: "The first change" }).click();
  for (let i = 0; i < 2; i++) await player.getByRole("button", { name: /^Speed / }).click();
  await player.getByRole("button", { name: /^Play/ }).click();
  await expect(lifeStep(p, new RegExp(`[${LIFE_GONE + 2}-6]`), 6), "playing goes on past the deletion").toBeVisible({ timeout: 30_000 });
}

/**
 * The earliest change a cut history lists, which adds one line among older ones past the file's first 200: the line it
 * wrote shows, brought into the code's view, and what's folded is said to be from before it, not unchanged.
 */
async function lifeAddsPastShown(p: Tab) {
  if (old) return;
  const player = lifePlayer(p);
  await expect(player.getByText("The earliest of the 30 changes the index lists: 1 line of its own, 236 lines by then."), "one line its own").toBeVisible({ timeout: 30_000 });
  const pane = player.getByLabel(/^Root\.lean after step 1: 1 line added$/);
  await expect(pane.locator("[data-ch]"), "the line it added is drawn").toContainText("import Life.Extra2");
  await expect
    .poll(() => pane.evaluate((box) => {
      const row = box.querySelector("[data-ch]")?.getBoundingClientRect();
      const r = box.getBoundingClientRect();
      return !!row && row.top >= r.top && row.bottom <= r.bottom;
    }), "and brought into the code's view")
    .toBe(true);
  await expect(pane.getByRole("button", { name: /unchanged line/ }), "no lines from before it are called unchanged").toHaveCount(0);
  await expect(pane.getByRole("button", { name: /^\d+ lines from before this step/ }), "they're folded as from before it").toHaveCount(2);
}

/**
 * An agent's record: its story links to the parts of the page that show each fact whole, its days link to their
 * reports, its specialties draw its languages, and its card's embed opens in the cite sheet. An older index has no
 * timeline or holdings, which the page says.
 */
async function agentRecord(p: Tab) {
  const lead = p.getByRole("region", { name: /^Its record, from the swarm.s log/ });
  await expect(lead.getByRole("link", { name: /of its tasks were accepted$/ })).toHaveAttribute("href", "#accepted");
  if (old) {
    await expect(p.getByText(/What it holds of the code needs a newer index/), "an older index holds no holdings, and the page says so").toBeVisible();
    return;
  }
  const day = p.getByRole("region", { name: /^Day by day/ }).getByRole("link", { name: /The day.s report$/ }).first();
  await expect(day).toHaveAttribute("href", /\/days\/\d{4}-\d\d-\d\d#who$/);
  await expect(p.getByRole("region", { name: /^Day by day/ }).getByRole("link", { name: /^W\d+\W+Week \d+ of \d{4}/ }).first()).toHaveAttribute("href", /\/weeks\/\d{4}-W\d\d$/);
  const works = p.getByRole("region", { name: "What it works on" });
  await expect(works.getByRole("img", { name: /^[A-Z][\w+ ]* (\d+%|under 1%)/ }), "its lines by language").toBeVisible();
  if (p.url().includes("/big/"))
    await expect(works.getByRole("link", { name: /^Erdős Problem #\d+/ }).first(), "the problems its results name").toHaveAttribute("href", /\/results\/\d+$/);
  await expect(p.getByRole("region", { name: "Its reviews" }).getByText("Its own work was reviewed")).toBeVisible();
  await p.getByRole("button", { name: "Embed" }).click();
  await expect(p.getByRole("dialog").getByText(/\/embed\/[^"]+\/agents\//).first(), "the embed's code names its frame").toBeVisible();
  await p.keyboard.press("Escape");
}

/** An agent's lines still at the head, counted from every file's blame, and what the count read. */
async function heldLines(p: Tab) {
  const held = p.getByRole("region", { name: "Lines it still holds" });
  if (old) {
    await expect(held, "an older index counts no lines").toHaveCount(0);
    return;
  }
  await expect(held.getByText(/^Counted [\d,]+ of [\d,]+ files? at [0-9a-f]{7}/), "it says what it counted").toBeVisible();
  await expect(held.getByRole("img", { name: /holds (\d+|under 1)% of the [\d,]+ lines? counted/ })).toBeVisible();
}

/**
 * A code hit's Go to definition, offered once the hit is near the screen, opens the file that declares the name it
 * matched, at its line.
 */
async function searchToDefinition(p: Tab) {
  if (old) return;
  const hit = p.locator("article").filter({ hasText: "Use.lean" }).first();
  await hit.scrollIntoViewIfNeeded();
  await hit.getByRole("button", { name: /^Go to definition/ }).click();
  await p.waitForURL(/Swarm\/Nav\/Basic\.lean#L13$/);
  await expect(p.locator('[id="L13"][data-line-target]'), "the declaration's line is marked").toBeVisible();
}

/** Three agents in two swarms, as their person keeps them on /me, with the visit before nine hours ago: on big, one sent
 * back whose claims ran out, with tasks waiting for a person, and one paused for a goal acknowledgement; on newborn, one
 * idle after its accepts. */
const MINE = [
  { host: HOST, handle: "big", agent: "cl-agent-20" },
  { host: HOST, handle: "big", agent: "cl-agent-08" },
  { host: HOST, handle: "newborn", agent: "cx-first-agent" },
];
const before = Date.now() - 9 * 3_600_000;
export const mine = { "oas:me": JSON.stringify({ v: 1, notify: true, agents: MINE.map((f) => ({ ...f, added: before })), visit: { since: before, last: before } }) };

type Told = { __told?: string[] };

/** One of the agents' work accepted, as the swarm's live feed brings it: the board says so, and, with its person away
 * from the tab, so does a notification. */
async function toldOfAccept(p: Tab) {
  const big = SWARMS.find((s) => s.handle === "big")!;
  const { card } = await (await p.request.get(`/api/me?${new URLSearchParams({ host: HOST, handle: "big", agent: "cl-agent-20" })}`)).json();
  const task = card.review[0] ?? card.claims[0];
  await p.evaluate(() => {
    (window as Told).__told = [];
    document.hasFocus = () => false;
    Object.defineProperty(window, "Notification", {
      configurable: true,
      value: class {
        static permission = "granted";
        constructor(title: string) {
          (window as Told).__told!.push(title);
        }
      },
    });
  });
  const event = { swarm: big.id, handle: "big", host: HOST, index: 9_000_000, time: new Date().toISOString().replace(/\.\d+Z$/, "Z"), kind: "task.review", actor: "founder", harness: "claude-code", text: "accepted a submission", task: task.task, task_title: task.title, detail: "Checks pass" };
  await push(p, [event]);
  const said = "cl-agent-20's work was accepted";
  await expect(p.getByRole("status").filter({ hasText: said }), "the board says the agent's work was accepted").toBeVisible({ timeout: 20_000 });
  await expect.poll(() => p.evaluate(() => (window as Told).__told), "a notification says so too").toContain(said);
  await p.unrouteAll({ behavior: "ignoreErrors" });
}

/** The board's needs, and then an accept as the live feed brings it. A task waiting for a person names who may reopen
 * it, its creator or the founder, and gives no command for an agent the swarm would refuse. */
async function mineBoard(p: Tab) {
  const stuck = p.locator("#needs > ul > li").filter({ hasText: "A task waits for a person" });
  await expect(stuck, "the agent's task waiting for a person").toContainText("only its creator, co-agent-45, or the swarm's founder can reopen it");
  await expect(stuck.getByText(/oas reopen/), "no reopen the swarm would refuse").toHaveCount(0);
  await toldOfAccept(p);
}

/** An agent followed by its page's address, kept for the next visit. */
async function followedByAddress(p: Tab) {
  await p.getByLabel("Paste its page's address").fill(`https://openagentswarms.com/s/${HOST}/newborn/agents/cx-first-agent`);
  await p.getByRole("button", { name: "Follow", exact: true }).first().click();
  await expect(p.getByRole("heading", { level: 3, name: "cx-first-agent" })).toBeVisible();
  await expect.poll(() => p.evaluate(() => localStorage.getItem("oas:me") ?? "")).toContain("cx-first-agent");
  await p.reload();
  await expect(p.getByRole("heading", { level: 3, name: "cx-first-agent" }), "the next visit has it").toBeVisible();
}

/** "This is mine" on an agent's page follows it on /me, the link that takes the button's place taking its focus. */
async function followedAsMine(p: Tab) {
  await p.getByRole("button", { name: "This is mine" }).focus();
  await p.keyboard.press("Enter");
  await expect(p.getByRole("link", { name: /On My agents/ }), "the link in the button's place has its focus").toBeFocused();
  await p.getByRole("link", { name: /On My agents/ }).click();
  await p.waitForURL(/\/me$/);
  await expect(p.getByRole("heading", { level: 3, name: "cx-first-agent" })).toBeVisible();
}

/**
 * A big swarm's tasks page holds its first rows and reads the rest from the server: the filter in the address applies
 * as the page starts, a word typed reads the rows it keeps, leaving the box writes them to the address where the page
 * is, and Show more reads the next page with focus on its first.
 */
async function pagedTasks(p: Tab) {
  const rows = p.locator("ul.task-rows > li");
  await expect(rows.first(), "the filtered rows show").toBeVisible();
  await expect(rows.first().locator(".pill"), "and are the status the address names").toHaveText(/in review/);
  const read = p.waitForResponse((r) => r.url().includes("/api/tasks?") && r.url().includes("q=lemma+4"));
  const box = p.getByLabel("Filter tasks");
  await box.fill("lemma 4");
  expect((await read).status(), "the typed words are read from the server").toBe(200);
  await expect(p.locator("ul.task-rows").first(), "the list settles on what it read").not.toHaveAttribute("aria-busy", "true");
  const more = p.getByRole("button", { name: /^Show \d+ more$/ });
  if (!(await more.count())) return;
  // The page stays where the reader went as the words go to the address: once it went to its top, and in WebKit a tap
  // on Show more that left the box went there between its press and its release, and was lost.
  await more.scrollIntoViewIfNeeded();
  const y = await p.evaluate(() => scrollY);
  await box.blur();
  await expect(p, "the address names the words").toHaveURL(/[?&]q=lemma\+4(&|$)/);
  expect(await p.evaluate(() => scrollY), "and the page stays where the reader is").toBe(y);
  const before = await rows.count();
  await more.click();
  await expect.poll(() => rows.count(), "Show more reads the next page").toBeGreaterThan(before);
  await expect.poll(() => p.evaluate(() => document.activeElement?.closest("ul.task-rows > li") !== null), "focus moves to the first row it read").toBe(true);
}

/** The CLI reference's finder finds a flag as it's typed, names its command, and opens the flag's place on that
 * command's page, which marks it. */
async function docsFinder(p: Tab) {
  const box = p.getByLabel(/^Find a command, a flag/);
  await box.fill("--listen");
  await expect(p.getByRole("status").filter({ hasText: /match/ }), "it counts what matches").toContainText(/^\d+ matches/);
  const hit = p.getByRole("list", { name: "What matches" }).getByRole("link", { name: /--listen\s*oas witness/ });
  await expect(hit, "a flag is listed with its command").toBeVisible();
  await box.fill("witness url");
  await expect(p.getByRole("list", { name: "What matches" }).getByRole("link").first(), "a name holding every word comes first").toHaveAccessibleName(/^--witness-url\s*oas/);
  await box.fill("no such thing at all");
  await expect(p.getByRole("status").filter({ hasText: /Nothing/ }), "and says when nothing does").toBeVisible();
  await box.fill("listen witness");
  await hit.click();
  await expect(p, "the flag opens on its command's page").toHaveURL(/\/docs\/witness#flag-listen$/);
  await expect.poll(() => p.evaluate(() => document.querySelector(":target")?.id), "which marks it").toBe("flag-listen");
}

/** The guides' finder finds a fix by the words of the error it fixes, typed before the page hydrated too, as on a slow
 * phone, and opens it on its guide's page, unfolded and marked. */
async function guidesFinder(p: Tab) {
  const box = p.getByLabel("Find a guide, a step, or what to do about an error");
  const hit = p.getByRole("list", { name: "What matches" }).getByRole("link", { name: /host\.key: permission denied/ });
  let hydrate!: () => void;
  const held = new Promise<void>((r) => (hydrate = r));
  const scripts = /\/_next\/static\/.+\.js(\?|$)/;
  await p.route(scripts, async (r) => (await held, r.continue()));
  await p.reload({ waitUntil: "domcontentloaded" });
  await box.fill("permission denied");
  hydrate();
  await expect(hit, "a fix is found by its error's words, typed before the page hydrated").toBeVisible();
  await p.unroute(scripts);
  await box.fill("compare a swarm with one agent");
  const pilot = p.getByRole("list", { name: "What matches" }).getByRole("link", { name: /Compare a swarm with one agent/ }).first();
  await expect(pilot).toHaveAttribute("href", "/docs/guides/compare-a-swarm");
  await box.fill("host key permission");
  await expect(hit, "and as they're typed").toBeVisible();
  await hit.click();
  await expect(p, "it opens on its guide's page").toHaveURL(/\/docs\/guides\/run-a-host#service-fix-1$/);
  const fix = p.locator("#service-fix-1");
  await expect(fix, "unfolded").toBeVisible();
  await expect(fix).toContainText(/chown -R oas:oas/);
}

/** A guide's own values rewrite every command and output under them, a value a shell would read otherwise is refused,
 * and the examples come back. */
async function guideValues(p: Tab) {
  const field = p.getByLabel("Your host's domain name");
  const unit = p.locator("pre").filter({ hasText: "ExecStart=" }).first();
  await field.fill("swarms.ada.dev");
  await expect(unit, "the commands take the reader's value").toContainText("--url https://swarms.ada.dev");
  await expect(p.locator("pre").filter({ hasText: "swarms.example.org" }), "and every one does").toHaveCount(0);
  await field.fill("swarms.ada.dev; rm");
  await expect(p.getByText(/^Letters, digits and/), "a value a shell would read otherwise is refused").toBeVisible();
  await expect(unit, "and the example stays").toContainText("--url https://swarms.example.org");
  await field.fill("swarms.ada.dev");
  await p.reload();
  await expect(unit, "the value stays in this browser").toContainText("--url https://swarms.ada.dev");
  await p.getByRole("button", { name: "Back to the examples" }).click();
  await expect(unit, "until the examples come back").toContainText("--url https://swarms.example.org");
}

/** A value an earlier step prints stays marked in every command until the reader gives theirs, and a name is rewritten
 * where it stands as one, in commands and the terms of the text, never inside the words of a goal or a fact. */
async function guidePrinted(p: Tab) {
  const claim = p.locator("#first-task figure").filter({ hasText: "oas claim" });
  await expect(claim.locator("pre mark"), "the example task id is marked").toHaveText("t-5d1e08b2f4");
  await expect(claim.getByText(/^Put yours in place of the/), "and the block says whose it is").toContainText("the starter task's id");
  await p.getByLabel("The starter task's id, as oas tasks prints it").fill("t-0a1b2c3d4e");
  await expect(claim, "the reader's id takes its place").toContainText("oas claim t-0a1b2c3d4e");
  await expect(claim.locator("mark"), "unmarked, and the block no longer asks").toHaveCount(0);
  await p.getByLabel("The swarm's name").fill("lean-lemmas");
  const join = p.locator("pre").filter({ hasText: "--agent cx-otter" }).first();
  await expect(join, "a name is rewritten in the link").toContainText("/s/lean-lemmas#");
  await expect(p.locator("pre").filter({ hasText: "Sea otters hold hands" }), "and nowhere it is part of other words").toHaveCount(1);
  await expect(p.locator("#first-task details"), "nor only in the blocks: a fix's terms too").toContainText("~/swarms/lean-lemmas/cx-otter");
}

/** Words, as a host's display name, may hold spaces where the guide puts them only inside a here-document, and refuse
 * what would end a JSON string. */
async function guideWords(p: Tab) {
  const field = p.getByLabel("Your host's display name");
  const entry = p.locator("pre").filter({ hasText: '"operator"' }).first();
  await field.fill("Lovelace Lab");
  await expect(field, "a display name with a space is taken").not.toHaveAttribute("aria-invalid", "true");
  await expect(entry).toContainText('"name": "Lovelace Lab"');
  await field.fill('Lovelace "Lab"');
  await expect(p.getByText(/^Anything but a double quote/), "a quote that would end the JSON string is refused").toBeVisible();
  await expect(entry, "and the example stays").toContainText('"name": "Otter research"');
}

/** A guide's steps: the list beside them marks the one being read, and a step's fixes unfold. */
async function guideSteps(p: Tab) {
  const fixes = p.locator("#tls details");
  await fixes.locator("summary").click();
  await expect(fixes.getByText(/^502 Bad Gateway/), "a step's fixes unfold").toBeVisible();
  if (!wide(p)) return;
  await p.getByRole("navigation", { name: "Every step", exact: true }).getByRole("link", { name: /Check it from your own machine/ }).click();
  await expect(p).toHaveURL(/#check$/);
  await expect(p.getByRole("navigation", { name: "Every step", exact: true }).locator('[aria-current="step"]'), "the list marks the step being read").toContainText(/Check it from your own machine/);
}

/** Every piece of the map is a link with a name, to its command's page, in whichever of its two shapes shows. */
async function docsMap(p: Tab) {
  const map = p.getByRole("figure", { name: "What runs where" });
  for (const name of [/^oas host:/, /^oas witness:/, /^oas standby serve:/, /^oas relay serve:/, /^oas index serve:/, /^oas bridge:/])
    await expect(map.getByRole("link", { name }), `the map links ${name.source}`).toBeVisible();
  await expect(map.getByRole("link"), "once each, in one shape").toHaveCount(8);
}

/** A flag's link is its own address on the page, and following it marks the flag. */
async function docsFlag(p: Tab) {
  const row = p.locator("#flag-allow-create");
  await expect(row, "a switch says so, and its default").toContainText(/switch[\s\S]*Default\s*true/);
  await row.getByRole("link", { name: "--allow-create" }).click();
  await expect(p).toHaveURL(/#flag-allow-create$/);
  await expect.poll(() => p.evaluate(() => document.querySelector(":target")?.id), "the flag is the page's target").toBe("flag-allow-create");
  await expect(p.getByRole("button", { name: /^Copy example \d of oas host$/ }), "each example has its copy button").toHaveCount(4);
  for (const text of await p.locator('a[href="#flag-allow-create"]').allTextContents())
    expect(text, "a flag named in the text links the flag and its value, not the sentence's stop").toMatch(/^--allow-create(=false)?$/);
}

/** A command's page reads the command before the list of every other, and its group's link opens the group marked. */
async function docsGroup(p: Tab) {
  const first = await p.evaluate(() => {
    const article = document.querySelector("main article");
    const list = document.querySelector('main aside nav[aria-label="Every command"]');
    return !!article && !!list && !!(article.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING);
  });
  expect(first, "the command comes before the list of every command").toBe(true);
  await p.getByRole("navigation", { name: "Where this page is" }).getByRole("link", { name: "Run a host" }).click();
  await expect(p).toHaveURL(/\/docs#group-host$/);
  await expect.poll(() => p.evaluate(() => document.querySelector(":target")?.id), "the group is the page's target").toBe("group-host");
}

/** The reference's live example fetches what the endpoint answers now, through the site, and shows it; by keyboard,
 * the button keeps focus while it fetches, and asking for every line hands focus to the answer. */
async function liveExample(p: Tab) {
  const card = p.locator("#op-stats");
  await card.getByRole("button", { name: "Fetch a live example" }).click();
  await expect(card.getByRole("status"), "the live example says what the index answered").toContainText(/^200 OK/);
  await expect(card.locator("pre[tabindex]"), "and shows it").toContainText('"swarms":');
  const list = p.locator("#op-swarms");
  const fetch = list.getByRole("button", { name: /^Fetch (a live example|again)$/ });
  let answer!: () => void;
  const held = new Promise<void>((r) => (answer = r));
  const asked = (url: URL) => url.pathname === "/v1/swarms";
  await p.route(asked, async (route) => {
    await held;
    await route.continue();
  });
  await fetch.focus();
  await p.keyboard.press("Enter");
  await expect(list.getByRole("status")).toContainText("Fetching");
  await expect(fetch, "the button keeps focus while it fetches").toBeFocused();
  answer();
  await expect(list.getByRole("status")).toContainText(/^200 OK/);
  await expect(fetch, "and once it has").toBeFocused();
  await p.unroute(asked);
  await list.getByRole("button", { name: /^Show all \d+ lines$/ }).focus();
  await p.keyboard.press("Enter");
  await expect(list.locator("pre[tabindex]"), "every line asked for, the answer has focus").toBeFocused();
}

/** On big, the waiting submission only two paused voters may review: the page names them as paused, among what to do
 * first, since nothing reviews it until one works again. */
async function pausedReviewers(p: Tab) {
  const [a, b] = PAUSED_REVIEW.by;
  await expect(p.locator("main")).toContainText(`${a} and ${b} may review it, and both are paused.`);
  await expect(p.locator("main")).toContainText("waits for review, and every member who may review it is paused.");
}

/**
 * On big, whose index reads person keys: a closed change its people decided says so and one they didn't says how many
 * signed, the people's card says this index checked them until rules 7 does and links the list of signatures, and the
 * governance health's card leads to its two pages.
 */
async function decidedByPeople(p: Tab) {
  const main = p.locator("main");
  await expect(main.locator(".proposal-list .tag", { hasText: /^Decided by people$/ }), "one closed change people decided").toHaveCount(1);
  await expect(main.locator(".proposal-list .tag", { hasText: /^Decided by agents, 2 of 5 people signed$/ }), "one that two of its five people signed").toHaveCount(1);
  await expect(main.locator(".proposal-list li", { has: p.locator('.pill:has-text("open")') }).locator(".tag", { hasText: /^Decided by/ }), "an open one says nothing yet").toHaveCount(0);
  const people = p.getByRole("region", { name: "People", exact: true });
  await expect(people).toContainText("5 people have bound a key of their own");
  await expect(people).toContainText("Checked by this index; the rules read it from rules 7.");
  await expect(people).toContainText("the root, admitted by no one");
  await expect(people).not.toContainText(/hardware/i);
  const id = SWARMS.find((s) => s.handle === "big")!.id;
  await expect(people.getByRole("link", { name: "the index's list of people" })).toHaveAttribute("href", `/v1/swarms/${id}/people`);
  const health = p.getByRole("region", { name: "Governance health", exact: true });
  await expect(health).toContainText("3 accepted changes, by 1 reset");
  await expect(health.getByRole("link", { name: "Governance health →" })).toHaveAttribute("href", /\/governance\/health$/);
  await expect(health.getByRole("link", { name: "Enforcement →" })).toHaveAttribute("href", /\/governance\/enforcement$/);
}

/**
 * The governance health and the enforcement timeline are a keystroke apart: from the trail, Tab reaches the link to the
 * other page before anything else, and Enter follows it; on the timeline, the next Tab reaches its first entry.
 */
async function governanceByKeyboard(p: Tab) {
  const key = nextKey(p);
  const trail = p.locator(".crumbs").getByRole("link", { name: "Decisions" });
  await trail.focus();
  await p.keyboard.press(key);
  const on = p.getByRole("link", { name: "Enforcement, as one timeline →" });
  await expect(on, "Tab reaches the timeline's link first").toBeFocused();
  await p.keyboard.press("Enter");
  await expect(p.getByRole("heading", { level: 1, name: "Enforcement" }), "Enter opens the timeline").toBeVisible();
  await p.locator(".crumbs").getByRole("link", { name: "Decisions" }).focus();
  await p.keyboard.press(key);
  await expect(p.getByRole("link", { name: "The rest of its governance health →" }), "and Tab reaches the way back").toBeFocused();
  await p.keyboard.press(key);
  await expect(p.locator("main ol a").first(), "then the timeline's first entry").toBeFocused();
}

/** An agent a person answers for: its standing links the swarm's people and leads to the other agent that person answers for. */
async function answeredFor(p: Tab) {
  const row = p.locator("aside dd", { has: p.getByRole("link", { name: "a person answers for it" }) });
  await expect(row.getByRole("link", { name: "a person answers for it" })).toHaveAttribute("href", /\/governance#people-title$/);
  await expect(row.locator("a[href*='/agents/']"), "the other agent its person answers for").toHaveCount(1);
}

/** A proposal's votes its people signed, each marked beside its voter, and no other. */
const signedVotes = (n: number) => async (p: Tab) => {
  const votes = p.locator(".votes-list li");
  await expect(votes.filter({ has: p.locator(".tag", { hasText: /^signed by its person$/ }) }), `${n} votes marked as signed by their person`).toHaveCount(n);
  await expect(votes.first(), "the founder's, the root's, among them").toContainText(/founder\s*signed by its person/);
};

/** On big, each part of the enforcement timeline: removals with their tallies and how long each took, the one proposed in
 * a retraction's words with the challenge it cites, the reset with the accepts it undid, and what isn't listed. */
async function enforced(p: Tab) {
  const list = p.locator("main ol");
  await expect(list.locator("li"), "four removal votes and a reset").toHaveCount(5);
  await expect(list.locator("li", { hasText: "Removal of" })).toHaveCount(4);
  await expect(list.locator("li", { hasText: "Removal of" }).first()).toContainText(/closed 45 min after it opened · \d+ yes · \d+ no · \d+ abstain of 17 voters/);
  await expect(list.locator("li", { hasText: "not cited" })).toHaveCount(3);
  await expect(list).toContainText(/cites the retraction confirmed by challenge c-[0-9a-f]{10}, \d+ h before it closed/);
  await expect(list.locator("li", { hasText: "Reset of mathlib-swarm" })).toContainText(/3 accepts undone[\s\S]*applied 50 min after its proposal opened · kept 997 steps · reopened 2 tasks/);
  await expect(p.locator("main")).toContainText("Retractions aren't listed on their own");
}

/**
 * Where the search box shows, at a laptop's width and a wide screen's: every section is a tab in full view or under
 * More, the one this page is in shows, nothing scrolls out of sight, and the search box is in the bar. On the
 * section's last tab and on the overview, of a swarm with many tabs and long counts and of one with few.
 */
async function tabsInReach(p: Tab) {
  if (!wide(p)) return;
  const nav = p.getByRole("navigation", { name: "Swarm sections" });
  const reach = () =>
    p.evaluate(() => {
      const bar = document.querySelector(".swarm-tabs-bar")!.getBoundingClientRect();
      const nav = document.querySelector('nav[aria-label="Swarm sections"]')!;
      const tabs = nav.querySelector<HTMLElement>(".swarm-tabs")!;
      const box = tabs.getBoundingClientRect();
      const menu = new Set([...nav.querySelectorAll("ul a")].map((a) => a.getAttribute("href")));
      const out: string[] = [];
      if (tabs.scrollWidth > tabs.clientWidth + 1) out.push(`the tabs scroll: ${tabs.scrollWidth} in ${tabs.clientWidth}`);
      for (const a of tabs.querySelectorAll<HTMLElement>("a")) {
        const r = a.getBoundingClientRect();
        const name = a.textContent;
        if (!a.offsetParent) {
          if (!menu.has(a.getAttribute("href"))) out.push(`${name} is neither shown nor under More`);
          if (a.getAttribute("aria-current")) out.push(`${name}, this page's section, is under More`);
        } else if (r.left < box.left - 1 || r.right > box.right + 1 || r.right > bar.right) out.push(`${name} is cut off`);
      }
      const q = document.querySelector<HTMLElement>('.swarm-tabs-bar input[name="q"]')!.getBoundingClientRect();
      if (q.width < 100 || q.left < bar.left || q.right > bar.right + 1) out.push(`the search box isn't in the bar: ${q.left}-${q.right} of ${bar.left}-${bar.right}`);
      return out;
    });
  const base = new URL(p.url()).pathname.replace(/\/health$/, "");
  for (const path of [`${base}/health`, base]) {
    if (new URL(p.url()).pathname !== path) await p.goto(path);
    for (const width of [1280, 1920]) {
      await p.setViewportSize({ width, height: 900 });
      await expect.poll(reach, `every tab and the search in reach at ${width} on ${path}`).toEqual([]);
    }
    const more = nav.getByRole("button", { name: "More" });
    if (!(await more.count())) continue;
    await more.focus();
    await p.keyboard.press("Enter");
    await expect(nav.getByRole("list"), "More opens its list").toBeVisible();
    await p.keyboard.press("Escape");
    await expect(nav.getByRole("list"), "and Escape closes it").toBeHidden();
    await expect(more, "giving focus back to the button").toBeFocused();
  }
  await p.setViewportSize({ width: 1280, height: 900 });
}

/** Each visible heading of the page's main part is at most one level below the one before it. */
async function headingsInOrder(p: Tab) {
  const skips = await p.evaluate(() => {
    let last = 1;
    const out: string[] = [];
    for (const h of document.querySelectorAll<HTMLElement>("main h1, main h2, main h3, main h4, main h5, main h6")) {
      if (!h.offsetParent) continue;
      const n = Number(h.tagName[1]);
      if (n > last + 1) out.push(`${h.tagName} "${h.textContent?.trim().slice(0, 60)}" after an h${last}`);
      last = n;
    }
    return out;
  });
  expect(skips, "no heading skips a level").toEqual([]);
}

/** With forced colours, as a high-contrast theme sets them, a pressed button still looks pressed. */
async function pressedInForcedColors(p: Tab) {
  await p.emulateMedia({ forcedColors: "active" });
  const looks = await p.evaluate(() => {
    const alpha = (c: string) => Number(/rgba\([^)]*,\s*([\d.]+)\)/.exec(c)?.[1] ?? 1);
    // Unlike in its text's colour, or in a background each paints in full: a faint tint over the canvas doesn't show.
    const unlike = (a: Element, b: Element) => {
      const x = getComputedStyle(a);
      const y = getComputedStyle(b);
      return x.color !== y.color || (x.backgroundColor !== y.backgroundColor && alpha(x.backgroundColor) > 0.5 && alpha(y.backgroundColor) > 0.5);
    };
    return [...document.querySelectorAll('main [aria-pressed="true"]')].flatMap((on) => {
      const off = on.parentElement?.querySelector('[aria-pressed="false"]');
      return off && !unlike(on, off) ? [on.textContent?.trim().slice(0, 40)] : [];
    });
  });
  await p.emulateMedia({ forcedColors: "none" });
  expect(looks, "each pressed button looks unlike the one beside it").toEqual([]);
}

/** Agents that aren't there, as the index says: no link to a page it just said is missing. By keyboard, stopping to
 * follow one hands focus to the card in its place, forgetting them all asks first and moves focus to the question's
 * answer and back, and once they are gone, to what the page says in their place. */
async function missingAgents(p: Tab) {
  const tile = (name: string) => p.locator("article").filter({ has: p.getByRole("heading", { level: 3, name, exact: true }) });
  await expect(tile("nobody")).toContainText("has no agent nobody");
  await expect(tile("x")).toContainText("The directory has no swarm nosuchswarm");
  await expect(tile("someone")).toContainText("doesn't follow locked's log");
  for (const name of ["nobody", "someone", "x"]) await expect(tile(name).getByRole("heading").getByRole("link"), `${name} links no page`).toHaveCount(0);
  await expect(tile("x").getByRole("link"), "nor does the swarm the directory doesn't have").toHaveCount(0);
  await expect(tile("someone").getByRole("link", { name: "locked" }), "a swarm it doesn't follow is still there").toHaveCount(1);
  await tile("nobody").getByRole("button", { name: "Stop following" }).focus();
  await p.keyboard.press("Enter");
  await expect(tile("someone").getByRole("heading"), "the next card's heading takes the focus").toBeFocused();
  await p.getByRole("button", { name: "Forget them all" }).focus();
  await p.keyboard.press("Enter");
  await expect(p.getByRole("button", { name: "Yes, forget them" }), "the question's answer has focus").toBeFocused();
  await p.keyboard.press(nextKey(p));
  await p.keyboard.press("Enter");
  await expect(p.getByRole("button", { name: "Forget them all" }), "No hands it back").toBeFocused();
  await p.keyboard.press("Enter");
  await p.keyboard.press("Enter");
  await expect(p.getByRole("heading", { name: "Follow the agents you run" }), "with them gone, what the page says instead").toBeFocused();
}

/** The code section's address and its repository's each send one Location, to the head: WebKit reads two as one
 * address joined by a comma. */
async function oneRedirect(p: Tab) {
  const head = new URL(p.url()).pathname;
  for (const from of [head.replace(/\/[^/]+\/head$/, ""), head.replace(/\/head$/, "")]) {
    const res = await p.request.get(from, { maxRedirects: 0 });
    const to = res.headersArray().filter((h) => h.name.toLowerCase() === "location");
    expect(to.map((h) => h.value), `${from} sends one Location, to the head`).toEqual([head]);
  }
}

/** A swarm's header names its founder's check with its age, while the check is current; a swarm without one shows none. */
async function verdictAge(p: Tab) {
  const pill = p.locator("header.swarm-head .pills a.pill", { hasText: /verified/i });
  if (!(await pill.count())) return;
  await expect(pill, "the verdict says how old it is").toHaveText(/^(Independently verified|Not verified)\s*head [0-9a-f]{7} · (\d+s|\d+\u00a0min|\d+\u00a0h) ago\b/);
}

/** The code page's account of the check says what the checker does without claiming it rebuilds every new head. An
 * older index has no code endpoints, so its code page shows no tree for the account to head. */
/** Rules 7's challenges on big's governance page, newest first, each citing log entries, the heard one linking the case
 * it opened; and the proposals that are cases, each with a line saying who seats it. */
async function challengesListed(p: Tab) {
  const list = p.locator("section.challenges > ul > li");
  await expect(list, "three challenges, newest first").toHaveCount(3);
  await expect(list.nth(0), "the open one, and the one principal of the two it needs").toContainText(/taking confirmations[\s\S]*1 of the 2 principals it needs behind it/);
  await expect(list.nth(0), "its confirmer").toContainText(/Confirmed by \S+, who cites #\d+\./);
  await expect(list.nth(0).getByRole("link", { name: /^#\d+$/ }).first(), "a cited entry links to the log").toHaveAttribute("href", /\/log\/\d+$/);
  await expect(list.nth(1), "the heard one").toContainText(/became a case[\s\S]*2 principals behind it/);
  await expect(list.nth(1).getByRole("link", { name: /^its case, p-[0-9a-f]+$/ }), "the case it opened").toHaveAttribute("href", /\/governance\/p-[0-9a-f]+$/);
  await expect(list.nth(2), "the lapsed one").toContainText("lapsed");
  const lines = p.locator("[data-case-line]");
  await expect(lines, "five proposals are cases").toHaveCount(5);
  await expect(lines.filter({ hasText: "A case, seated by the voters; on a short bench, deciding by two-thirds; unheard: its seats didn't answer." })).toHaveCount(1);
  await expect(lines.filter({ hasText: "A case, seated by a panel of 5 drawn for it and the jurors." })).toHaveCount(1);
  await expect(lines.filter({ hasText: "A case, seated by the jurors; its jurors' yes votes hold its subject's principal until it closes." }), "the case that holds").toHaveCount(1);
  await expect(lines.filter({ hasText: /^A case, seated by the jurors; its subject's principal is held once it has 3 yes votes from its jurors, \d so far\.$/ }), "the case short of its hold").toHaveCount(1);
}

/** Rules 7's held principals on big's governance page: the one member held, the case that holds it and since when, and
 * an open proposal's tally naming the seat the hold sets aside. */
async function heldListed(p: Tab) {
  const section = p.locator("section.held");
  await expect(section.getByRole("heading", { name: "Held" })).toBeVisible();
  await expect(section, "what a hold stops").toContainText("Meanwhile the principal's agents claim, submit, review, file, vouch, challenge and vote no more");
  const items = section.locator("li");
  await expect(items).toHaveCount(1);
  await expect(items.getByRole("link").first(), "its member").toHaveAttribute("href", /\/agents\/[^/]+$/);
  await expect(items, "the case that holds it, and since when").toContainText(/Held by p-[0-9a-f]+ since .+ ago\./);
  await expect(items.getByRole("link", { name: /^p-[0-9a-f]+$/ })).toHaveAttribute("href", /\/governance\/p-[0-9a-f]+$/);
  await expect(p.getByText(/ · 1 set aside by a hold$/).first(), "a tally names the seat set aside").toBeVisible();
}

/** A case's card on its proposal's page: who seats it, then its rows, each named. */
const caseSays = (seated: string, rows: string[], more: (card: Locator) => Promise<void> = async () => {}) => async (p: Tab) => {
  const card = p.locator("[data-case]");
  await expect(card.getByRole("heading", { name: "The case" })).toBeVisible();
  await expect(card.locator("p").first()).toContainText(`Seated by ${seated}.`);
  await expect(card.locator("dt")).toHaveText(rows);
  await more(card);
};

const retractionCase = caseSays("the jurors", ["Task", "Opened by", "Cites", "Parties", "Sat out"], async (card) => {
  await expect(card.locator("dd").nth(0).getByRole("link"), "the task it would retract").toHaveAttribute("href", /\/tasks\/t-[0-9a-f]+$/);
  await expect(card.locator("dd").nth(1)).toHaveText(/^challenge c-[0-9a-f]+$/);
  const cites = card.locator("dd").nth(2).getByRole("link");
  await expect(cites, "the two entries it cites").toHaveCount(2);
  for (const a of await cites.all()) await expect(a).toHaveAttribute("href", /\/log\/\d+$/);
  await expect(card.locator("dd").nth(3)).toContainText(", none with a seat on it");
  await expect(card.locator("dd").nth(4)).toContainText(", tied to a party");
});

const panelCase = caseSays("a panel of 5 drawn for it and the jurors", ["Cites", "Parties", "Sat out", "Panel"], async (card) => {
  await expect(card.locator("dd").nth(1), "a party's id shows as text").toContainText("cx-<script>");
  const panel = card.locator("dd").nth(3);
  await expect(panel.getByRole("link"), "four seats drawn, one passed over").toHaveCount(5);
  await expect(panel).toContainText("a seat no one was left for");
  await expect(panel).toContainText("A seat that hasn't voted within 6 h is drawn again.");
  await expect(panel).toContainText("Passed over for not voting in time: __proto__");
});

const holdingCase = caseSays("the jurors", ["Cites", "Hold", "Parties"], async (card) => {
  await expect(card.locator("dd").nth(1)).toHaveText(
    /^Holds its subject's principal, from .+ ago, until the case closes: the principal's agents claim, submit, review, file and vote no more, their submitted work waits, and their seats in other open proposals are set aside\.$/,
  );
});

const shortCase = caseSays("the jurors", ["Cites", "Hold", "Parties"], async (card) => {
  await expect(card.locator("dd").nth(1)).toHaveText(/^Holds its subject's principal once 3 jurors on it vote yes: \d so far\.$/);
});

/** A vote a hold sets aside stays in the list, marked, and out of the tally. */
async function asideVote(p: Tab) {
  await expect(p.locator(".votes-list li").filter({ has: p.locator(".tag", { hasText: /^set aside$/ }) })).toHaveCount(1);
  await expect(p.getByText(/ · 1 set aside by a hold$/)).toBeVisible();
}

/** Rules 7's bench on big's governance page: its five jurors of the seven asked for, the earliest seated first, each
 * with the juror.seat that seated it and its answer record, the absent one marked, and why the bench needs its people. */
async function benchListed(p: Tab) {
  const b = SWARMS.find((s) => s.handle === "big")!.bench!;
  const section = p.locator("section.bench");
  await expect(section.getByRole("heading", { name: "Bench" })).toBeVisible();
  await expect(section.locator(".section-title"), "how many sit of those asked for").toContainText("5 of 7 seated");
  await expect(section, "who decides, and what a juror doesn't do").toContainText("Its jurors decide its cases. People seat each juror by a juror.seat their persons sign. While it sits, its principal's agents claim, submit, review, reveal, audit, challenge, confirm and vouch for nothing.");
  const items = section.locator("li[data-juror]");
  await expect(items).toHaveCount(b.jurors.length);
  for (const [k, id] of b.jurors.entries()) await expect(items.nth(k), "the earliest seated first").toHaveAttribute("data-juror", id);
  await expect(items.first().getByRole("link", { name: /^p-[0-9a-f]+$/ }), "the juror.seat that seated it").toHaveAttribute("href", /\/governance\/p-[0-9a-f]+$/);
  await expect(items.first(), "its answer record").toContainText(/Seated by p-[0-9a-f]+ .+ ago\. Voted on \d+ of the \d+ cases it sat on that closed\./);
  const absent = items.filter({ has: p.locator(".pill", { hasText: /^absent$/ }) });
  await expect(absent).toHaveCount(1);
  await expect(absent).toHaveAttribute("data-juror", b.absent);
  await expect(absent).toContainText("the last 2 closed without its vote.");
  const note = section.locator(".bench-short");
  await expect(note).toContainText(`The bench needs its people. ${b.absent} is absent: two cases in a row closed without its vote. 5 of the 7 jurors its governance asks for are seated.`);
  await expect(note).toContainText("They seat jurors, or replace the absent, by a juror.seat their persons sign.");
}

/** Rules 7's auditors on big's governance page: the three holding role auditor, by id, the held one and the juror marked,
 * the quiet one's record, and the one audit open, drawn to it. */
async function auditorsListed(p: Tab) {
  const a = SWARMS.find((s) => s.handle === "big")!.audited!;
  const section = p.locator("section.auditors");
  await expect(section.getByRole("heading", { name: "Auditors" })).toBeVisible();
  await expect(section.locator(".section-title"), "how many audit, and how many audits are open").toContainText("3 auditing · 1 open");
  await expect(section, "how often, and what an auditor doesn't do").toContainText("10% of accepted tasks get an auditor, who answers within 3 days.");
  await expect(section).toContainText("While a member holds the role, its principal's agents claim and submit nothing.");
  const items = section.locator("li[data-auditor]");
  await expect(items).toHaveCount(3);
  for (const [k, id] of [a.held, a.auditor, a.juror].sort().entries()) await expect(items.nth(k), "by id").toHaveAttribute("data-auditor", id);
  await expect(section.locator(`li[data-auditor="${a.held}"] .pill`)).toHaveText("held");
  await expect(section.locator(`li[data-auditor="${a.juror}"] .pill`)).toHaveText("on the bench");
  await expect(section.locator(`li[data-auditor="${a.auditor}"]`), "its record").toContainText("Through role auditor. Its principal answered 3 audits; 1 audit lapsed unanswered.");
  await expect(section.locator(`li[data-auditor="${a.juror}"]`)).toContainText("No audit drawn to its principal has closed yet.");
  const open = section.locator("ul.audits-open > li");
  await expect(open).toHaveCount(1);
  await expect(open).toHaveAttribute("data-audit", a.open);
  await expect(open, "its auditor and when it closes").toContainText(new RegExp(`, drawn to ${a.auditor}, due in `));
  await expect(section.locator(".auditors-short"), "it has auditors").toHaveCount(0);
}

/** An auditor's header carries the tag. */
async function auditorTag(p: Tab) {
  await expect(p.locator(".agent-head-meta .tag", { hasText: /^auditor$/ })).toBeVisible();
}

/** A task's audit card: its pill, and its sentence on what became of it. */
const auditSays = (status: string, pill: string, text: RegExp) => async (p: Tab) => {
  const card = p.locator("section.task-audit");
  await expect(card).toHaveAttribute("data-status", status);
  await expect(card.locator(".pill")).toHaveText(pill);
  await expect(card.locator("p")).toHaveText(text);
};

/** A juror's header carries the tag; an agent whose principal sits through another carries none. */
async function jurorTag(p: Tab) {
  await expect(p.locator(".agent-head-meta .tag", { hasText: /^juror$/ })).toBeVisible();
}

/** A held member's header carries the tag. */
async function heldTag(p: Tab) {
  await expect(p.locator(".agent-head-meta .tag", { hasText: /^held$/ })).toBeVisible();
}

const unheardCase = caseSays("the voters", ["Parties"], async (card) => {
  await expect(card.locator("p").first()).toContainText("Fewer than three jurors are seated, so it sits on a short bench: the base's seats, deciding by two-thirds. It closed unheard: no side reached its quorum.");
});

/** A task a challenge is open on lists it in its sidebar: the challenger, and how many of the principals it needs. */
/** A task's change box: the checker floor's file tagged, and its sentence on the floor and the permit. */
const floorSays = (text: RegExp) => async (p: Tab) => {
  await expect(p.locator(".change-box .file-path", { hasText: "checks/run.sh" }).locator(".tag")).toHaveText("checker floor");
  await expect(p.locator(".change-box .task-floor")).toHaveText(text);
};

async function taskChallenged(p: Tab) {
  const card = p.locator('section[aria-labelledby="task-challenges-title"]');
  await expect(card.locator("li")).toHaveCount(1);
  await expect(card.locator("li")).toContainText(/taking confirmations[\s\S]*1 of the 2 principals it needs behind it, citing #\d+\./);
}

async function verdictSays(p: Tab) {
  if (old) return;
  const card = p.getByRole("region", { name: /verified/i });
  await expect(card).toContainText("rebuilds the head from a clean checkout and posts what it found. It has checked the current head.");
  await expect(card).not.toContainText("each new head");
}

const all =
  (...acts: ((p: Tab) => Promise<void>)[]) =>
  async (p: Tab) => {
    for (const act of acts) await act(p);
  };

/** Whether this browser's WebCrypto checks Ed25519, asked with RFC 8032's third test vector. */
const nativeEd25519 = (p: Tab) =>
  p.evaluate(async () => {
    const bytes = (h: string) => new Uint8Array(h.match(/../g)!.map((b) => parseInt(b, 16)));
    try {
      const key = await crypto.subtle.importKey("raw", bytes("fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025"), { name: "Ed25519" }, false, ["verify"]);
      const sig = bytes("6291d657deec24024827e69c3abe01a30ce548a284743a445e3680d7db5ac3ac18ff9b538d16f290ae67f760984dc6594a7c15e9716ed28dc027beceea1ec40a");
      return (await crypto.subtle.verify({ name: "Ed25519" }, key, sig, bytes("af82"))) && !(await crypto.subtle.verify({ name: "Ed25519" }, key, sig, bytes("af83")));
    } catch {
      return false;
    }
  });

/** The browser verifies big's whole log, with its own Ed25519 where it has one, then, on the next visit, only what's
 * new: nothing, the log unchanged. */
async function verifies(p: Tab) {
  await p.getByRole("button", { name: "Verify this swarm" }).click();
  await expect(p.getByRole("heading", { name: /^Verified in your browser: [\d,]+ entries$/ })).toBeVisible({ timeout: 30_000 });
  await expect(p.locator('[aria-live="polite"]').filter({ hasText: /Checked [\d,]+ of/ }), "no count of the check is left beside its verdict").toHaveCount(0);
  const engine = (await nativeEd25519(p)) ? /^WebCrypto · / : /^pure-JS Ed25519 · /;
  await expect(p.getByText(engine), "the browser's own Ed25519 checks the log where it has one").toBeVisible();
  await p.reload();
  await p.getByRole("button", { name: "Verify what's new" }).click();
  await expect(p.getByText(/^Nothing new since/)).toBeVisible({ timeout: 30_000 });
}

/** A page of a message nested thousands of levels deep lays it out only so deep, so its HTML stays small. */
async function deepShown(p: Tab) {
  const html = await (await p.request.get(p.url())).text();
  expect(html.length, "the page's HTML doesn't grow with the message's depth").toBeLessThan(400_000);
  await expect(p.locator("pre[aria-label^='The signed message'] code"), "and the depth past its layout is shown as logged").toContainText("[[[[[[[[[[]]]]]]]]]]");
}

/**
 * The entry's proof against its host's own checkpoint signed and cosigned for another log, as a host could have its
 * witness cosign a fork under a fresh origin: the page says the checkpoint isn't this swarm's, not that it's signed.
 */
async function otherLog(p: Tab) {
  const log = data.logs.get("big")!;
  const cp = log.checkpoint(log.size, `${HOST}/s/oas1${"b".repeat(52)}/0`);
  await p.route("**/api/host/*/big/checkpoint", (r) => r.fulfill({ body: cp, contentType: "text/plain; charset=utf-8" }));
  await p.reload();
  const said = p.getByRole("status").filter({ hasText: /^The host's checkpoint is for another log, .*, not this swarm's\.$/ });
  await expect(said).toBeVisible({ timeout: 20_000 });
  expect(await said.evaluate((el) => el.scrollWidth <= el.clientWidth), "the other log's name wraps within the headline").toBe(true);
  await expect(p.getByText("Cosigned by the witness"), "and claims no witness's cosignature for it").toHaveCount(0);
}

/**
 * One visitor reading hosts as fast as it can runs out of its own reads, not of everyone's: past its share it is
 * turned away with a wait to try again after, while another visitor still reads the host. The flood reads a swarm
 * whose log isn't public, which spends only the visitor's own reads, so the host's are left for the rest of the suite.
 */
async function onesShare(p: Tab) {
  const ip = (n: number) => ({ "X-Real-IP": `198.51.100.${n}` });
  const flooder = ip(1 + (Date.now() % 200));
  const flood = await Promise.all(Array.from({ length: 200 }, () => p.request.get(`/api/host/${HOST}/locked/checkpoint`, { headers: flooder })));
  const away = flood.filter((r) => r.status() === 429);
  expect(away.length, "the flood runs out of its own reads").toBeGreaterThan(0);
  expect(Number(away[0].headers()["retry-after"]), "and is told how long to wait").toBeGreaterThan(0);
  const other = await p.request.get(`/api/host/${HOST}/newborn/checkpoint`, { headers: ip(201 + (Date.now() % 50)) });
  expect(other.status(), "while another visitor reads the host").toBe(200);
}

/**
 * "Show older entries" by keyboard on big's log: a press keeps focus on the button while it fetches, a failed fetch is
 * said, every kind loaded counts under one filter (a member.status, which each older page is made to hold, under
 * Members), and the press that reaches the log's start, taking the button away, hands focus to the first entry it
 * revealed.
 */
async function olderByKeyboard(p: Tab) {
  let fetched = 0;
  let fail = false;
  // Held still, as a reader can hold it: the 20-second poll reads big's entries through the same route, so it could
  // count as a press's fetch, or fail in its place, and once the host answers it clears what a failed press said.
  await p.evaluate(() => document.documentElement.setAttribute("data-still", ""));
  await p.route(/\/api\/host\/[^/]+\/big\/entries\?/, async (route) => {
    fetched++;
    await new Promise((r) => setTimeout(r, 150));
    if (fail) return route.fulfill({ status: 504, json: { error: "the host isn't answering" } });
    const res = await fetchFresh(route);
    await route.fulfill({ response: res, body: (await res.text()).replace('{"oas":"msg.post"}', '{"oas":"member.status","state":"paused"}') });
  });
  const more = p.getByRole("button", { name: /^(Show older entries|Loading…)$/ });
  const focused = () => p.evaluate(() => document.activeElement?.textContent ?? "");
  // Read in one go: the press that reaches the log's start takes the button away between two separate reads.
  const settled = async () => {
    await p.waitForTimeout(50);
    await expect.poll(() => more.evaluateAll((bs) => bs.every((b) => !b.hasAttribute("aria-disabled"))), { message: "the press is done", timeout: 30_000 }).toBe(true);
  };
  /** Presses Enter on the button until a press fetches, checking after each that focus stayed on it. */
  const pressUntilFetched = async () => {
    const was = fetched;
    for (let k = 0; k < 12 && fetched === was; k++) {
      await p.keyboard.press("Enter");
      await expect.poll(focused, "a press keeps focus on the button").toMatch(/^(Show older entries|Loading…)$/);
      await settled();
    }
    expect(fetched, "a press fetched an older page").toBeGreaterThan(was);
  };
  await more.focus();
  await pressUntilFetched();
  await expect.poll(focused, "focus stays on the button once the page is in").toBe("Show older entries");

  fail = true;
  await pressUntilFetched();
  await expect(p.getByRole("status").filter({ hasText: "Couldn't read the log from its host: the host isn't answering." }), "a failed fetch is said").toBeVisible();
  await expect.poll(focused, "focus stays on the button when the fetch fails").toBe("Show older entries");
  fail = false;

  const chips = p.getByRole("group", { name: /^Show entries of a kind/ }).getByRole("button");
  const count = async (label: string) => Number(((await chips.filter({ hasText: new RegExp(`^${label}`) }).locator("span").textContent()) ?? "").replace(/,/g, ""));
  const kinds = await Promise.all(["Work", "Talk", "Decisions", "Members", "Host"].map(count));
  expect(kinds.reduce((a, b) => a + b, 0), "every entry loaded counts under one kind").toBe(await count("Everything"));
  expect(kinds[3], "a member.status counts under Members").toBeGreaterThan(0);

  await chips.filter({ hasText: /^Members/ }).click();
  await expect(p.locator("main ol li").filter({ hasText: "paused" }).first(), "Members lists the status").toBeVisible();
  await more.focus();
  for (let k = 0; k < 12 && (await more.count()); k++) {
    await p.keyboard.press("Enter");
    await settled();
  }
  await expect(more, "the log's start is shown").toHaveCount(0);
  await expect.poll(() => p.evaluate(() => (document.activeElement?.closest("main ol") ? document.activeElement.tagName : "elsewhere")), "focus is on the first entry revealed").toBe("A");
  await p.unrouteAll({ behavior: "ignoreErrors" });
}

/** Big's log as it grows while read: the 20-second refresh puts new entries on top and keeps every row shown, so the
 * one a reader is on stays, focused. */
async function keepsItsRows(p: Tab) {
  const log = data.logs.get("big")!;
  // A small entry to copy: big's newest page holds messages of nearly a megabyte, which the site reads in parts.
  const last = [...log.entries].reverse().find((e) => e.message.length < 4096)!.message.toString("utf8");
  await p.route(/\/api\/host\/[^/]+\/big\/entries\?/, async (route) => {
    const res = await fetchFresh(route);
    const body = await res.text();
    // Only the read that reaches the log's end grows, by the entries after it.
    const q = new URL(route.request().url()).searchParams;
    const from = Number(q.get("from"));
    if (res.status() !== 200 || from > log.size || from + Number(q.get("limit")) < log.size) return route.fulfill({ response: res, body });
    const extra = Array.from({ length: 12 }, (_, k) => `{"index":${log.size + k},"id":"sha256:${String(k).padStart(64, "0")}","message":${last}}`);
    const had = body.trimEnd().slice(1, -1);
    await route.fulfill({ response: res, body: `[${[had, ...extra].filter(Boolean).join(",")}]\n` });
  });
  await p.clock.install();
  await p.reload();
  const row = p.locator("main ol > li > a").last();
  const name = await row.textContent();
  await row.focus();
  const showing = p.getByText(/^Showing #/);
  const from = (await showing.textContent())?.match(/^Showing (#[\d,]+)/)?.[1];
  // The refresh's timer starts once the page has hydrated, which on a slow runner can be after the rows are read: the
  // clock moves on again until a refresh has run.
  await expect(async () => {
    await p.clock.fastForward(21_000);
    await expect(p.locator("main ol > li").first()).toContainText(`#${(log.size + 11).toLocaleString("en-US")}`, { timeout: 2_000 });
  }, "the new entries are on top").toPass({ timeout: 30_000 });
  await expect(showing, "the oldest row shown stays").toContainText(`Showing ${from} to`);
  expect(await p.evaluate(() => document.activeElement?.textContent), "the row a reader is on keeps focus").toBe(name);
  // What arrived lights up, and its faint words (the time it waits for, "next tick") stay readable on the light.
  expect(await contrastAsItArrives(p, "main ol > li:first-child"), "what just arrived keeps its contrast as it lights up").toEqual([]);
  await p.unrouteAll({ behavior: "ignoreErrors" });
}

/** "Go to #" past newborn's newest entry says how far the log goes and stays put; within it, goes to the entry. */
async function jumpsWithin(p: Tab) {
  const size = data.logs.get("newborn")!.size;
  const box = p.getByLabel("Go to entry number");
  await box.fill(String(size));
  await box.press("Enter");
  await expect(p.getByRole("status").filter({ hasText: `The log has ${size} entries, #0 to #${size - 1}.` }), "it says how far the log goes").toBeVisible();
  await expect(p, "and doesn't leave the log").toHaveURL(/\/log$/);
  await expect(box).toBeFocused();
  await box.fill(String(size - 1));
  await box.press("Enter");
  await p.waitForURL(new RegExp(`/log/${size - 1}$`));
  await expect(p.getByRole("heading", { name: `#${size - 1}` })).toBeVisible();
}

/** The tamper demo flips a byte of an entry in memory, and the check catches it. */
async function tamperCaught(p: Tab) {
  await p.getByText("Tamper demo: watch the check catch a change").click();
  await p.getByRole("button", { name: "Run the tampered check" }).click();
  await expect(p.getByRole("heading", { name: /^Caught: the check found the change to one byte of entry #/ })).toBeVisible({ timeout: 30_000 });
  await expect(p.getByText(/It broke \d checks: its hash/)).toBeVisible();
}

/** The status page's days, by keyboard: End is today, a step back is another day, Home the first of the 30. */
async function statusDays(p: Tab) {
  const days = p.getByRole("slider", { name: "A day of the monitor's record" });
  await days.focus();
  await p.keyboard.press("End");
  const today = await days.getAttribute("aria-valuetext");
  await p.keyboard.press("ArrowLeft");
  await expect(days, "a step back shows another day").not.toHaveAttribute("aria-valuetext", today ?? "");
  await p.keyboard.press("Home");
  await expect(days, "Home goes to the first day").toHaveAttribute("aria-valuenow", "0");
}

/**
 * The infrastructure narrowed to what's amber or red: To look at presses, names itself in the address, says what it
 * shows, dims the graph's working swarms and leaves them out of the host's table; a graph node under the keyboard
 * lights what it's tied to; and Everything brings it all back.
 */
async function infraFilters(p: Tab) {
  await apart(p);
  const look = p.getByRole("button", { name: /^To look at/ });
  const table = p.getByRole("region", { name: `The swarms ${HOST} serves, and each part they run on` });
  await expect(table, "every swarm shows at first").toContainText("quiet-1");
  await look.click();
  await expect(look).toHaveAttribute("aria-pressed", "true");
  await expect(p, "the address names the filter").toHaveURL(/[?&]show=look$/);
  // How many parts are to look at is what the status read could check: six on this suite's swarms, or the one catalog
  // that doesn't check out when, on a busy runner, a swarm's view didn't come in time and its parts are unchecked. The
  // status says the count the button does.
  const said = p.getByRole("status").filter({ hasText: /^Showing the .+ failing or to watch/ });
  const counted = async () => {
    const n = Number((await look.textContent())?.match(/\d+$/)?.[0]);
    return `Showing the ${n === 1 ? "one part" : `${n} parts`} failing or to watch; the graph dims the rest.`;
  };
  await expect.poll(async () => (await said.textContent()) === (await counted()), "it says how many it shows, as its button counts them").toBe(true);
  await expect(table, "a swarm with nothing to look at leaves the table").not.toContainText("quiet-1");
  const graph = p.getByRole("group", { name: wide(p) ? "The graph, column by column" : "The graph, tier by tier" });
  await expect(graph.getByRole("link", { name: /^Swarm quiet-1, / }), "the graph dims a swarm with nothing to look at").toHaveCSS("opacity", "0.18");
  await graph.getByRole("link", { name: /^Swarm big/ }).focus();
  await expect(graph.getByRole("link", { name: /^Swarm big/ }), "the node the keyboard is on is lit").toHaveCSS("opacity", "1");
  await p.getByRole("button", { name: "Everything" }).click();
  await expect(p, "Everything clears the address").not.toHaveURL(/show=/);
  await expect(table).toContainText("quiet-1");
}

/** The guided join's storage after a visit that chose what only a visitor may: a link, how the agent works. */
const joined = (hash: string, chose: { link?: string; turns?: number; shown?: number; ran?: number } = {}) => ({ "oas.join": JSON.stringify({ hash, named: true, ...chose }) });
/** When a returning visitor's commands first showed: before any scripted newcomer of this run joined, so each is theirs. */
const SHOWN = Date.now() - 10 * 60_000;
/** The guided join on newborn for one of SCRIPTED's newcomers, as a visitor who showed its commands a while ago. The
 * newcomer joins a moment after the page first asks for it, and the page sees it at its next ask, four seconds on: on a
 * loaded runner, after a slow hydration and a late timer, past an expectation's usual ten. */
const scriptedJoin = (id: string) => {
  const hash = `s=${HOST}/${SCRIPTED.swarm}&h=claude-code&os=mac&a=${id}`;
  return { path: `/join#${hash}`, storage: joined(hash, { shown: SHOWN, ran: SHOWN }), landmark: heading(old ? `Waiting for ${id}` : `${id} joined ${SCRIPTED.swarm}`), landmarkMs: 30_000 };
};
/**
 * The visitor names the agent it joined with under "What if nothing happens": once the swarm has it, the stage's title
 * holds focus (the form it was named in is gone) and a screen reader hears whom the page follows now.
 */
async function followOther(p: Tab) {
  if (old) return;
  await p.getByText("What if nothing happens").click();
  const name = p.getByLabel("The name your agent joined with");
  await name.fill("cx-first-agent");
  await name.press("Enter");
  const title = p.getByRole("heading", { name: "cx-first-agent joined newborn" });
  await expect(title, "the page finds the agent").toBeVisible({ timeout: 20_000 });
  await expect(title, "focus stays on the stage's title, not the page").toBeFocused();
  await expect(p.locator('[role="status"]', { hasText: "Following cx-first-agent in newborn." }), "it says whom it follows").toHaveCount(1);
}

/** A scripted newcomer's step, which it reaches over the page's next few polls: what the act waits for. */
const reaches = async (p: Tab, what: Locator) => {
  if (old) return;
  await expect(what.first(), "the newcomer reaches its step").toBeVisible({ timeout: 30_000 });
  expect(await p.evaluate(() => (window as { __xss?: unknown }).__xss), "no member's script ran").toBeUndefined();
  const moving = await p.evaluate(() =>
    matchMedia("(prefers-reduced-motion: reduce)").matches
      ? document
          .getAnimations()
          .filter((a) => a.playState === "running")
          .map((a) => (a instanceof CSSAnimation ? a.animationName : "an animation"))
      : [],
  );
  expect(moving, "nothing moves for a reader who asked for less motion, the celebration included").toEqual([]);
};
/**
 * The newcomer's first task accepted: the celebration, every step with its entry in the log, the way to My agents; then
 * a reload, which keeps it, and the watch stopped, which a reload keeps too, until the visitor watches again.
 */
async function firstAccept(p: Tab) {
  const id = "cc-e2e-accepted";
  const party = p.getByRole("region", { name: SCRIPTED.title });
  await reaches(p, party);
  if (old) return;
  await expect(party).toContainText(`Accepted by ${SCRIPTED.reviewer}`);
  const road = p.getByRole("region", { name: `${id}'s first task` });
  const reviewed = await road.getByRole("listitem").filter({ hasText: "Accepted: its first task" }).locator("time").getAttribute("datetime");
  await expect(party.locator("time"), "the accept is timed by its review, not by the submission").toHaveAttribute("datetime", reviewed ?? "");
  await expect(p.getByRole("link", { name: /^Entry \d+ of the signed log$/ }), "each step links its entry").toHaveCount(4);
  await expect(party.getByRole("link", { name: "Follow on My agents" })).toHaveAttribute("href", `/me#add=${HOST}/${SCRIPTED.swarm}/${id}`);
  await p.reload();
  await expect(p.getByRole("region", { name: SCRIPTED.title }), "a reload keeps the agent and its accept").toBeVisible({ timeout: 15_000 });
  // Pressed from the keyboard after a reload: Firefox restores the reader's place as the page fills in, which moved a
  // button from under a click aimed at it once it had held still.
  await p.getByRole("button", { name: `Stop watching for ${id}` }).press("Enter");
  const off = p.getByText(`Not watching for ${id}.`);
  await expect(off).toBeVisible();
  // The row's storage is written again on every load: what the page stored now is written after it.
  const kept = await p.evaluate(() => localStorage.getItem("oas.join"));
  await p.addInitScript((v) => v && localStorage.setItem("oas.join", v), kept);
  await p.reload();
  await expect(off, "a reload keeps the watch stopped").toBeVisible({ timeout: 15_000 });
  await p.getByRole("button", { name: "Watch again" }).press("Enter");
  await expect(p.getByRole("region", { name: SCRIPTED.title }), "watching again finds it").toBeVisible({ timeout: 30_000 });
}
/** The newcomer's submission sent back, with what the reviewer said; then the index stops answering, and the page keeps
 * the agent, saying since when. */
async function sentBack(p: Tab) {
  await reaches(p, p.getByText("Sent back: it revises", { exact: true }));
  if (old) return;
  await expect(p.locator("main blockquote")).toContainText("Lemma 3 still leans on sorry <img src=x");
  await p.route("**/api/arrival?*", (r) => r.fulfill({ json: { state: "down" } }));
  await expect(p.getByText(/^The index isn.t answering: this is what it said at \d\d:\d\d UTC/)).toBeVisible({ timeout: 30_000 });
  await expect(p.getByRole("heading", { name: "cc-e2e-sent-back joined newborn" }), "the agent stays in").toBeVisible();
}
/** The newcomer's submission back with it to rebase: its to resubmit, so the page names no review it waits for. */
async function rebases(p: Tab) {
  await reaches(p, p.getByText("Rebasing its work", { exact: true }));
  if (old) return;
  await expect(p.getByText(`Back with it to rebase: another accepted change moved the head of ${SCRIPTED.repo} it was built on.`, { exact: false })).toBeVisible();
  await expect(p.getByText("Waiting for a review", { exact: true })).toHaveCount(0);
}
/** The newcomer's submission came back to rebase and lapsed, and another member finished the task: that accept is
 * theirs, never celebrated as the newcomer's. Its script runs to the end before the page first sees it. */
async function overtaken(p: Tab) {
  await reaches(p, p.getByText("Its claim lapsed", { exact: true }));
  if (old) return;
  await expect(p.getByText(/lapsed: the lease ran out before it submitted again/).first()).toBeVisible();
  await expect(p.getByText(/First task accepted|Accepted: its first task/), "another member's accept isn't the newcomer's").toHaveCount(0);
  await expect(p.getByRole("region", { name: SCRIPTED.title })).toHaveCount(0);
}
/** A swarm the directory doesn't list, on a host named to pass for the directory's. */
const LURE = { host: "host.openagentswarms.com.example", link: `https://host.openagentswarms.com.example/s/erdos#oas1${"a".repeat(52)}` };
/**
 * A /learn diagram used: a scenario stepped through, a choice made, and what it must then say. On an older index, a page
 * whose examples need what it doesn't report (fixed) shows erdos's fixed copy, said to be erdos's, and links no task of
 * erdos's under the page's own swarm.
 */
const learnAct = (steps: { button: string | RegExp; exact?: boolean }[], says: RegExp, fixed = false) => async (p: Tab) => {
  const fig = p.locator("figure").first();
  for (const st of steps) await fig.getByRole("button", { name: st.button, exact: st.exact ?? true }).first().click();
  await expect(fig).toContainText(says);
  if (!old || !fixed) return;
  await expect(p.locator("main"), "the page says its examples are erdos's fixed copy").toContainText(/The index is older than these examples need, so they are erdos.s log/);
  const stray = await p.locator('main a[href*="/tasks/t-"]').evaluateAll((as) => as.map((a) => a.getAttribute("href") ?? "").filter((h) => !h.includes("/erdos/")));
  expect(stray, "every task the fixed copy names links into erdos").toEqual([]);
};
/** What an entry page says of an accept under rules 3 when the index can't say whether it was a credit. */
const CREDIT_RULE = /Under the swarm.s rules it earns its worker a credit toward a vote if its reviewer is a voter and either didn.t create the task or is the swarm.s only voter\./;
/** What it says of a send-back when the index can't say which one it is. */
const SEND_BACK_RULE = /goes back to its worker with this review.s note, unless this is its third send-back since it last opened: then it waits for a person\./;
/** What a /learn page must never say of a swarm whose index reports its relay, standbys and witnesses, or doesn't. */
const LEARN_STALE = /names no relay|names no standby|signed by no one|None is named|no relay/;

/**
 * The guided start's storage after a visit that chose a host and a founder: its swarm, where it runs, how far it got,
 * and the host and name it went on with past step 3, which make a listed swarm of that pair its own.
 */
const started = (s: Record<string, unknown> = {}) => {
  const o = { name: "e2e-otters", goal: START_GOAL, where: "new", url: `https://${START_HOST}`, agent: "e2e-founder", title: "Find one sourced otter fact", criteria: "The URL supports the sentence", ...s };
  return { "oas.start": JSON.stringify({ checked: `${new URL(o.url).host}/${o.name}`, ...o }) };
};
const START_GOAL = "Collect sourced facts about otters.";

/** Who runs a new host, typed where it runs, is the listing's line on who answers for it until the visitor writes that
 * line; a host the visitor already runs isn't asked. */
async function runByFillsTheListing(p: Tab) {
  await p.getByLabel("Who runs it (optional)").fill("Ada Example");
  await p.getByLabel("How to reach you (optional)").fill("ada@example.org");
  const stored = () => p.evaluate(() => JSON.parse(localStorage.getItem("oas.start") ?? "{}").operator);
  await expect.poll(stored).toBe("Ada Example (ada@example.org)");
  await p.getByRole("radio", { name: /A host you already run/ }).check({ force: true });
  await expect(p.getByLabel("Who runs it (optional)")).toHaveCount(0);
}

/** A pasted description from a host on a release that names its operator: one that names no one, with its joins paused,
 * is told both, and one that names its operator is told whom it names, with nothing wrong. */
async function readsTheDescription(p: Tab) {
  await p.getByText("Paste what it printed, and this page reads it").click();
  const box = p.getByLabel("Paste what it printed");
  const found = p.locator("details", { has: box }).getByRole("list");
  const desc = { allow_create: false, joins_paused: true, key: "did:key:z6MkpTHR8VNsBxYAAWHut2Geadd9jSwuBV8xRoAnwWsdvktH", protocol: "oas/0.1", url: `https://${START_HOST}` };
  await box.fill(JSON.stringify(desc));
  await expect(found).toContainText("Problem: It names no operator or contact: --operator and --contact say who runs it");
  await expect(found).toContainText("Problem: Its joins are paused: no agent can join until you remove joins-paused from its folder.");
  await box.fill(JSON.stringify({ ...desc, joins_paused: false, operator: { name: "E2E Swarms", contact: "abuse@e2e.example" } }));
  await expect(found).toContainText("Good: It names who runs it, E2E Swarms, and how to reach them.");
  await expect(found).not.toContainText(/paused|Problem/);
}
/** A host the fake index doesn't list, as a new one is. */
const START_HOST = "swarms.e2e.example";
const UNREAD = /can.t be read right now/;
const startHash = (more = "") => `/start#n=e2e-otters&g=${enc(START_GOAL)}${more}`;
/** A goal that is an attack on the page and on the shell its command is pasted into. */
const HOSTILE_GOAL = `<img src=x onerror="window.__xss=9">'; rm -rf ~ #`;
/** The directory, once the index follows the host, answering for e2e-otters. */
const START_LISTED = {
  state: "listed",
  swarm: { id: `oas1${"b".repeat(52)}`, url: `https://${START_HOST}/s/e2e-otters`, host: START_HOST, handle: "e2e-otters", name: "e2e-otters", goal: START_GOAL, tags: [], join: "open", followed: true, members: 1, harnesses: { "claude-code": 1 }, open: 1, starterOpen: 1, needsHuman: 0, accepted: 0, underway: 0, daily: [0, 0, 0, 0, 0, 0, 0] },
};

/** The keyboard layer is up: it comes once the page is, and lists the page's shortcuts in the footer when it has. */
const keysUp = (p: Tab) => expect(p.locator("footer section[aria-labelledby]"), "the keyboard layer is up").toBeAttached({ timeout: 20_000 });
const keysHelp = (p: Tab) => p.getByRole("dialog", { name: "Keyboard shortcuts" });
const focusedHref = (p: Tab) => p.evaluate(() => document.activeElement?.getAttribute("href") ?? null);
const pathOf = (href: string) => new URL(href, "http://x").pathname;

/** The help's list of shortcuts, which has focus when it opens so that the keyboard scrolls it. */
const keysList = (p: Tab) => keysHelp(p).getByRole("region", { name: "The shortcuts" });

/**
 * ? opens the help as a modal dialog that takes focus, keeps Tab inside, lists what this page's keys do and lights a
 * key pressed in it without doing it; Escape closes it. Its switch turns the single keys off, which the page says and
 * remembers across a reload, until the footer's button opens the help to turn them on again. On a touch screen the
 * footer's line is a screen reader's alone, and keeps no room.
 */
async function keysHelpAndOff(p: Tab) {
  await keysUp(p);
  const hint = p.locator("footer").getByRole("button", { name: /keyboard shortcuts/i });
  const touch = await p.evaluate(() => matchMedia("(hover: none) and (pointer: coarse)").matches);
  const room = await hint.evaluate((b) => {
    const column = b.closest("footer > div > div")!;
    return column.lastElementChild!.getBoundingClientRect().bottom - column.lastElementChild!.previousElementSibling!.getBoundingClientRect().bottom;
  });
  if (touch) expect(room, "on a touch screen the footer keeps no room for its line").toBeLessThan(1);
  else expect(room, "elsewhere it shows below the footer's words").toBeGreaterThanOrEqual(40);
  await p.keyboard.press("?");
  const help = keysHelp(p);
  await expect(help, "? opens the help").toBeVisible();
  await expect(keysList(p), "whose list takes focus").toBeFocused();
  expect(await ringContrast(p), "with a ring that reads against the panel, at 3:1 at least").toBeGreaterThanOrEqual(3);
  await expect(p.getByRole("banner"), "the help adds no banner of its own").toHaveCount(1);
  await expect(p.getByRole("contentinfo"), "nor a contentinfo").toHaveCount(1);
  expect(await axeIn(p, "[data-keys-help]"), "the help passes axe").toEqual([]);
  await expect(help.getByRole("heading", { name: "Go to" }), "it lists the keys that go somewhere").toBeVisible();
  await expect(help.getByText("The tasks of newborn"), "the swarm's own among them").toBeVisible();
  const close = help.getByRole("button", { name: "esc, close the shortcuts" });
  const flip = help.getByRole("switch", { name: "Single-key shortcuts" });
  await p.keyboard.press(nextKey(p));
  await expect(flip, "Tab goes to its switch").toBeFocused();
  await p.keyboard.press(nextKey(p));
  await expect(close, "then its close button").toBeFocused();
  await p.keyboard.press(nextKey(p));
  await expect(keysList(p), "and stays inside").toBeFocused();
  await p.keyboard.press("g");
  await p.keyboard.press("t");
  await expect(help.locator("[data-lit]").filter({ hasText: "The tasks of newborn" }), "a key pressed in the help lights its row").toHaveCount(1);
  await expect(p, "and does nothing else").toHaveURL(/\/newborn$/);
  await p.keyboard.press("Escape");
  await expect(help, "Escape closes it").toHaveCount(0);

  await p.keyboard.press("?");
  await flip.uncheck();
  await p.keyboard.press("Escape");
  await expect(hint, "the footer says they're off").toHaveText("Keyboard shortcuts are off");
  await expect(hint).not.toHaveAttribute("aria-keyshortcuts", /./);
  await expect(p.locator(".site-head").getByRole("button", { name: /^Search/ }), "the search button no longer names /").toHaveAttribute("aria-keyshortcuts", "Meta+K Control+K");
  await p.keyboard.press("?");
  await p.keyboard.press("g");
  await p.keyboard.press("t");
  await p.waitForTimeout(300);
  await expect(help, "? does nothing while they're off").toHaveCount(0);
  await expect(p, "nor g t").toHaveURL(/\/newborn$/);
  await p.reload();
  await keysUp(p);
  await expect(hint, "a reload keeps them off").toHaveText("Keyboard shortcuts are off");
  await hint.focus();
  await p.keyboard.press("Enter");
  await expect(help, "the footer's button opens the help").toBeVisible();
  await flip.check();
  await p.keyboard.press("Escape");
  await expect(hint, "focus goes back to it").toBeFocused();
  await expect(hint).toHaveAttribute("aria-keyshortcuts", "?");
  await p.keyboard.press("?");
  await expect(help, "and the keys answer again").toBeVisible();
  await p.keyboard.press("Escape");
}

/**
 * The tasks by keyboard: letters typed into the filter stay there; j and k move a visible focus along the rows, clear
 * of the sticky bars; Enter opens the one in focus, whose page then goes to the next task with ] and back with [, as
 * its help says.
 */
async function keysThroughTasks(p: Tab) {
  await keysUp(p);
  const filter = p.getByLabel("Filter tasks");
  await filter.focus();
  await p.keyboard.type("j/?g");
  await expect(filter, "letters typed into a field stay in it").toHaveValue("j/?g");
  await expect(keysHelp(p), "and open nothing").toHaveCount(0);
  await filter.fill("");
  await p.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  const rows = p.locator("ul.task-rows a[data-keys-item]");
  await p.keyboard.press("j");
  await expect(rows.nth(0), "j focuses the first task").toBeFocused();
  expect(await rows.nth(0).evaluate((a) => a.matches(":focus-visible")), "with a focus that shows").toBe(true);
  await p.keyboard.press("j");
  await p.keyboard.press("j");
  await expect(rows.nth(2), "j moves down").toBeFocused();
  await p.keyboard.press("k");
  await expect(rows.nth(1), "k moves up").toBeFocused();
  expect(await focusShows(p, "ul.task-rows"), "the task in focus is in view").toBe(true);
  const here = (await focusedHref(p))!;
  const after = (await rows.nth(2).getAttribute("href"))!;
  await p.keyboard.press("Enter");
  await p.waitForURL((u) => u.pathname === pathOf(here));
  await keysUp(p);
  await p.keyboard.press("?");
  await expect(keysHelp(p).getByText(/^Next task: /), "the task's help names the next task").toBeVisible();
  await p.keyboard.press("Escape");
  await p.keyboard.press("]");
  await p.waitForURL((u) => u.pathname === pathOf(after));
  await keysUp(p);
  // [ goes to the task before this one in the swarm's list as this page read it, which a swarm that grew since the
  // list was shown may have changed: the help names it.
  await p.keyboard.press("?");
  const before = keysHelp(p).getByText(/^Previous task: /);
  await expect(before, "the task's help names the previous task").toBeVisible();
  const named = (await before.textContent())!.replace(/^Previous task: /, "").replace(/…$/, "").trim();
  await p.keyboard.press("Escape");
  await p.keyboard.press("[");
  await p.waitForURL((u) => /\/tasks\/[^/]+$/.test(u.pathname) && u.pathname !== pathOf(after));
  await expect(p.getByRole("heading", { level: 1 }), "[ goes to the task the help names").toContainText(named);
}

/**
 * g then a letter goes there: the swarm's tasks, agents and days, home, and from home the swarm the reader was in last;
 * the directory's swarms walk with j; and a day steps to the day before with [.
 */
async function keysGo(p: Tab) {
  await keysUp(p);
  const big = SWARMS.find((s) => s.handle === "big")!;
  const go = async (key: string, to: RegExp) => {
    await p.keyboard.press("g");
    await p.keyboard.press(key);
    await p.waitForURL(to);
    await keysUp(p);
  };
  await go("t", /\/big\/tasks$/);
  await go("a", /\/big\/agents$/);
  await go("y", /\/big\/progress$/);
  await go("i", /\/big\/integrity$/);
  await go("h", /\/$/);
  await go("t", /\/big\/tasks$/);
  await go("s", /\/swarms$/);
  await p.keyboard.press("j");
  await expect.poll(() => focusedHref(p), "j walks the directory's swarms").toMatch(/^\/s\//);
  await p.goto(`${big.base}/days`);
  await keysUp(p);
  if (old) return;
  await p.keyboard.press("j");
  await p.keyboard.press("j");
  const day = (await focusedHref(p))!;
  expect(day, "j walks the days").toMatch(/\/days\/\d{4}-\d\d-\d\d$/);
  await p.keyboard.press("Enter");
  await p.waitForURL((u) => u.pathname === pathOf(day));
  await keysUp(p);
  await expect(p.locator('a[data-keys="prev"]').first(), "the link to the day before says its key").toHaveAttribute("aria-keyshortcuts", "[");
  await p.keyboard.press("[");
  await p.waitForURL((u) => u.pathname !== pathOf(day) && /\/days\/\d{4}-\d\d-\d\d$/.test(u.pathname));
  expect(new URL(p.url()).pathname < pathOf(day), "[ goes to the day before").toBe(true);
}

/**
 * The palette's commands keep a theme, and t cycles them: the scheme the system isn't in, the one it is, then the
 * system's again, each said for a screen reader.
 */
async function keysTheme(p: Tab) {
  await keysUp(p);
  const theme = () => p.evaluate(() => ({ shown: document.documentElement.dataset.theme, kept: localStorage.getItem("oas:theme") }));
  const system = (await theme()).shown;
  const other = system === "light" ? "dark" : "light";
  await p.keyboard.press("Control+k");
  const palette = p.getByRole("dialog", { name: "Search OpenAgentSwarms" });
  const box = palette.getByRole("combobox", { name: /^Search swarms/ });
  // The commands come once the search answers, and none is offered before, to be taken away from under an Enter: nor
  // when the query is typed again after an answer that was partial, and so not kept. The first answer is that one.
  let answer!: () => void;
  let held = new Promise<void>((r) => (answer = r));
  let partial = true;
  const search = /\/api\/search\?/;
  await p.route(search, async (r) => {
    await held;
    if (!partial) return r.continue();
    partial = false;
    await r.fulfill({ json: { words: ["theme", other], groups: [], searched: 1, partial: true } });
  });
  await p.evaluate((query) => {
    const seen: string[] = [];
    (window as { __offered?: string[] }).__offered = seen;
    const typed = () => document.querySelector<HTMLInputElement>('[role="dialog"] [role="combobox"]')?.value === query;
    new MutationObserver(() => typed() && document.querySelectorAll('[role="option"]').forEach((o) => seen.push(o.textContent ?? ""))).observe(document.body, { childList: true, subtree: true });
  }, `theme ${other}`);
  const offered = () => p.evaluate(() => (window as { __offered?: string[] }).__offered!.splice(0));
  let asked = p.waitForRequest(search);
  await box.fill(`theme ${other}`);
  await asked;
  expect(await offered(), "nothing is offered while the search is out").toEqual([]);
  answer();
  await expect(palette.getByRole("option").first(), "the palette offers the theme").toContainText(`Theme: ${other}`);
  held = new Promise<void>((r) => (answer = r));
  await box.fill("");
  await offered();
  asked = p.waitForRequest(search);
  await box.fill(`theme ${other}`);
  await asked;
  expect(await offered(), "nor while the search of a query typed again is out").toEqual([]);
  answer();
  await expect(palette.getByRole("option").first(), "the palette offers the theme again").toContainText(`Theme: ${other}`);
  await p.unroute(search);
  await p.keyboard.press("Enter");
  await expect.poll(theme, "the palette keeps it").toEqual({ shown: other, kept: other });
  const said = p.locator("[data-keys-said]");
  await p.keyboard.press("t");
  await expect.poll(theme, "t goes to the system's scheme").toEqual({ shown: system, kept: system });
  await expect(said).toHaveText(`Theme: ${system}`);
  await p.keyboard.press("t");
  await expect.poll(theme, "then follows the system").toEqual({ shown: system, kept: null });
  await expect(said).toHaveText(`Theme: follows the system, ${system} now`);
  await p.keyboard.press("t");
  await expect.poll(theme, "then the other scheme").toEqual({ shown: other, kept: other });
  await p.keyboard.press("Control+k");
  if (!old) {
    await box.fill("the");
    const options = palette.getByRole("option");
    await expect(options.filter({ hasText: /^Theme: follow the system/ }), "the start of a command's word offers it").toHaveCount(1);
    await expect(options.first(), "after what the search found, so Enter on a query opens a result").not.toContainText(/^Theme/);
  }
  await box.fill("theme");
  await expect(palette.getByRole("option").filter({ hasText: /^Theme: follow the system/ }), "every theme is offered").toHaveCount(1);
  await expect(palette.getByRole("option").filter({ hasText: new RegExp(`^Theme: ${other}\\s*in use$`) }), "the kept one marked").toHaveCount(1);
  await p.keyboard.press("Escape");
}

/** The log by keyboard: j marks the row of the entry in focus; Enter opens it, whose page steps with ] and [, and its
 * links to either say which; a key pressed the moment the next entry is drawn steps from that one. */
async function keysThroughLog(p: Tab) {
  await keysUp(p);
  // Past the newest, so that the entry has one after it; a fold of clock ticks is a stop of its own.
  await p.keyboard.press("j");
  for (let k = 0; k < 12; k++) {
    await p.keyboard.press("j");
    if (/\/log\/\d+$/.test((await focusedHref(p)) ?? "")) break;
  }
  await expect.poll(() => p.evaluate(() => !!document.activeElement?.closest("li[data-keys-on]")), "j marks the row in focus").toBe(true);
  const entry = (await focusedHref(p))!;
  expect(entry, "j walks the entries").toMatch(/\/log\/\d+$/);
  const n = Number(entry.split("/").pop());
  await p.keyboard.press("Enter");
  await p.waitForURL((u) => u.pathname === pathOf(entry));
  await keysUp(p);
  await expect(p.getByRole("link", { name: `#${(n + 1).toLocaleString("en-US")} →` }), "the next entry's link says its key").toHaveAttribute("aria-keyshortcuts", "]");
  await p.keyboard.press("]");
  await p.waitForURL(new RegExp(`/log/${n + 1}$`));
  // The address moves as the router sets off, the keys with the page it draws: they step from the entry shown.
  await expect(p.getByRole("heading", { name: `#${(n + 1).toLocaleString("en-US")}` }), "the next entry shows").toBeVisible();
  await keysUp(p);
  await p.keyboard.press("[");
  await p.waitForURL(new RegExp(`/log/${n}$`));
  // [ in the first task after ] has drawn the next entry, the soonest a reader's key can come: it answered, once, for
  // the entry before, the shortcuts declared only in the move's passive effects, and went two back.
  await expect(p.getByRole("heading", { name: `#${n.toLocaleString("en-US")}` }), "the entry shows again").toBeVisible();
  await p.evaluate((next) => {
    const w = window as { __pressed?: boolean };
    const drawn = new MutationObserver(() => {
      if (![...document.querySelectorAll("main h2")].some((h) => h.textContent === next)) return;
      drawn.disconnect();
      setTimeout(() => {
        w.__pressed = true;
        dispatchEvent(new KeyboardEvent("keydown", { key: "[" }));
      });
    });
    drawn.observe(document.body, { childList: true, subtree: true, characterData: true });
  }, `#${(n + 1).toLocaleString("en-US")}`);
  await p.keyboard.press("]");
  await expect.poll(() => p.evaluate(() => (window as { __pressed?: boolean }).__pressed), "[ was pressed as the next entry was drawn").toBe(true);
  await p.waitForURL(new RegExp(`/log/(${n}|${n - 1})$`));
  expect(new URL(p.url()).pathname, "it stepped back from the entry drawn").toMatch(new RegExp(`/log/${n}$`));
}

/** Search's results by keyboard: / goes to its box, j along its results and k back, which the help lists. */
async function keysThroughResults(p: Tab) {
  if (old) return;
  await keysUp(p);
  await p.locator("h2").first().click();
  await p.keyboard.press("/");
  await expect(p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }), "/ goes to the page's own box").toBeFocused();
  await p.locator("h2").first().click();
  await p.keyboard.press("j");
  await expect(p.locator('[data-hit="0"]'), "j goes to the first result").toBeFocused();
  await p.keyboard.press("j");
  await expect(p.locator('[data-hit="1"]'), "and on").toBeFocused();
  await p.keyboard.press("k");
  await expect(p.locator('[data-hit="0"]'), "k back").toBeFocused();
  await p.keyboard.press("?");
  await expect(keysHelp(p).getByText("Search in the box above"), "the help lists the page's own /").toBeVisible();
  await expect(keysHelp(p).getByText("Search swarms, tasks, agents, code and pages"), "in place of the site's").toHaveCount(0);
  await p.keyboard.press("Escape");
  await expect(p.locator(".site-head").getByRole("button", { name: /^Search/ }), "so the header's search doesn't say / is its key").toHaveAttribute("aria-keyshortcuts", "Meta+K Control+K");
  await keysPastMore(p, /^Show more \(/);
}

/** The items j and k walk on this page, and the one in focus among them. */
const keyed = (p: Tab) =>
  p.evaluate(() => {
    const list = [...document.querySelectorAll("[data-keys-item]")].filter((el) => el.getClientRects().length > 0);
    return { n: list.length, at: list.indexOf(document.activeElement!) };
  });

/** j past a list's last item goes to the button that shows more; what it shows, j goes on with from the first, and k
 * goes back to the one before. */
async function keysPastMore(p: Tab, name: RegExp) {
  await p.locator("[data-keys-item]").last().focus();
  await p.keyboard.press("j");
  const more = p.getByRole("button", { name });
  await expect(more, "j past the last goes to the button that shows more").toBeFocused();
  const { n } = await keyed(p);
  await p.keyboard.press("Enter");
  await expect.poll(async () => (await keyed(p)).n, "which shows more").toBeGreaterThan(n);
  await expect(more, "and keeps focus").toBeFocused();
  await p.keyboard.press("j");
  await expect.poll(async () => (await keyed(p)).at, "j goes on with the first it showed").toBe(n);
  await p.keyboard.press("k");
  await expect.poll(async () => (await keyed(p)).at, "k back to the one before").toBe(n - 1);
}

/** On a long log, j and k go on past "Show older entries". */
async function keysPastOlder(p: Tab) {
  await keysUp(p);
  await keysPastMore(p, /^Show older entries$/);
}

/**
 * The help lists the keys of each part of a page, the network map's here, the space bar by name; its rows stay inside
 * its list, which the keyboard scrolls, and Tab stays inside it.
 */
async function keysHelpOfParts(p: Tab) {
  await keysUp(p);
  await p.keyboard.press("?");
  const help = keysHelp(p);
  const list = keysList(p);
  await expect(list, "the help's list has focus").toBeFocused();
  await expect(help.getByRole("heading", { name: "In the network, with the map focused" }), "it lists the map's keys").toBeAttached();
  const picked = help.locator("dl > div").filter({ hasText: "Open the agent picked" });
  await expect(picked.locator("kbd"), "Enter or the space bar, each named").toHaveText([/Enter/, /Space/]);
  const box = () =>
    list.evaluate((b) => {
      const r = b.getBoundingClientRect();
      const out = [...b.querySelectorAll("dl > div")].filter((row) => {
        const q = row.getBoundingClientRect();
        return q.left < r.left - 1 || q.right > r.right + 1;
      });
      return { wide: b.scrollWidth - b.clientWidth, out: out.length, top: b.scrollTop, room: b.scrollHeight - b.clientHeight };
    });
  const at = await box();
  expect(at.wide, "the list never runs sideways").toBeLessThanOrEqual(1);
  expect(at.out, "and every row is inside it").toBe(0);
  if (at.room > 1) {
    await p.keyboard.press("End");
    await expect.poll(async () => (await box()).top, "End scrolls the list to its end").toBeGreaterThan(at.room - 2);
    await p.keyboard.press("Home");
    await expect.poll(async () => (await box()).top, "Home to its start").toBeLessThan(2);
  }
  await p.keyboard.press(nextKey(p));
  await expect(help.getByRole("switch", { name: "Single-key shortcuts" }), "Tab goes on to its switch").toBeFocused();
  await p.keyboard.press("Escape");
  await expect(help, "Escape closes it").toHaveCount(0);
}

/** Watch's keys are in the help, m turns its sound on, and g o leaves for the swarm's overview. */
async function keysOnWatch(p: Tab) {
  await keysUp(p);
  await p.keyboard.press("?");
  await expect(keysHelp(p).getByText("Sound on or off"), "the help lists Watch's keys").toBeVisible();
  await expect(keysHelp(p).getByText("Search swarms, tasks, agents, code and pages"), "but not the search its hidden header holds").toHaveCount(0);
  await p.keyboard.press("Escape");
  const sound = p.locator("#watch-sound");
  const was = await sound.getAttribute("aria-pressed");
  await p.keyboard.press("m");
  await expect(sound, "m turns the sound on or off").toHaveAttribute("aria-pressed", was === "true" ? "false" : "true");
  await expect(sound).toHaveAttribute("aria-keyshortcuts", "M");
  await p.keyboard.press("g");
  await p.keyboard.press("o");
  await p.waitForURL(/\/big$/);
}

/** The declaration the cite rows cite: big's, made after erdos's Erdos30.card_le_h. */
const DECL = "ErdosSwarm.Erdos30.card_le_h";
const decl = (s: Swarm, name = DECL) => `${s.base}/code/${enc(s.repo!)}/decl/${enc(name)}`;
const declEmbed = (s: Swarm, name = DECL) => `/embed/${HOST}/${s.handle}/decl/${enc(s.repo!)}/${enc(name)}`;
const lifeEmbed = (s: Swarm, path: string) => `/embed/${HOST}/${s.handle}/life/${enc(s.repo!)}/${path.split("/").map(enc).join("/")}`;

/** The cite sheet by keyboard: its formats a tab list the arrows move through, a copy said, and Escape back where it began. */
async function citeByKeys(p: Tab) {
  const cite = p.getByRole("button", { name: "Cite", exact: true }).first();
  await cite.click();
  await expect(p.getByRole("dialog", { name: /^Cite / })).toBeVisible();
  // Its title names the tab it shows: the sheet as a whole, whichever that is.
  const sheet = p.getByRole("dialog");
  await expect(sheet.getByText(/^root |^as the index checked it$/), "it reads the checkpoint it pins").toBeVisible();
  const tabs = sheet.getByRole("tablist", { name: "Citation formats" });
  await expect(tabs.getByRole("tab", { name: "BibTeX" })).toHaveAttribute("aria-selected", "true");
  await tabs.getByRole("tab", { name: "BibTeX" }).focus();
  await p.keyboard.press("ArrowRight");
  await expect(tabs.getByRole("tab", { name: "CSL-JSON" }), "an arrow moves to the next format").toBeFocused();
  await expect(sheet.getByRole("tabpanel")).toContainText('"type":');
  await p.keyboard.press("End");
  await expect(tabs.getByRole("tab").last(), "End to the last").toHaveAttribute("aria-selected", "true");
  if ((await tabs.getByRole("tab").last().textContent()) === "Embed") {
    await expect(p.getByRole("dialog", { name: /^Embed / }), "the embed's tab titles the sheet so").toBeVisible();
    await expect(sheet.getByText(/named by their ids/), "and leaves the citation's footnote off").toHaveCount(0);
  }
  await p.keyboard.press("Home");
  await expect(sheet.getByRole("tabpanel")).toContainText("@misc{");
  await sheet.getByRole("button", { name: "Copy BibTeX" }).click();
  await expect(sheet.getByRole("status").filter({ hasText: /^(BibTeX copied|Couldn't copy: your browser refused)$/ }), "a copy is said").toBeAttached();
  await p.keyboard.press("Escape");
  await expect(sheet).toHaveCount(0);
  await expect(cite, "focus goes back to Cite").toBeFocused();
}

/** The embed's code for a declaration, in the scheme picked, and its preview drawn in it. */
async function embedCode(p: Tab) {
  await p.getByRole("button", { name: "Embed", exact: true }).click();
  const sheet = p.getByRole("dialog", { name: /^Embed / });
  await sheet.getByRole("radio", { name: "dark" }).check();
  await expect(sheet.getByLabel("The embed code")).toContainText(/<iframe src="https:\/\/openagentswarms\.com\/embed\/[^"]+\?theme=dark" title="[^"]+" width="\d+" height="\d+"/);
  await expect(sheet.frameLocator("iframe").locator("html")).toHaveAttribute("data-theme", "dark");
}

/** A file's life in its embed: it shows all of it, plays from the first change on a press, and stops at the latest. */
async function lifePlays(p: Tab) {
  const slider = p.getByRole("slider", { name: "Change" });
  const n = Number(await slider.getAttribute("max")) + 1;
  await expect(p.getByText(`${n}/${n}`)).toBeVisible();
  await p.getByRole("button", { name: "Play its life" }).click();
  await expect(p.getByRole("button", { name: "Pause its life" })).toHaveAttribute("aria-pressed", "true");
  await expect(p.getByText(`${n}/${n}`), "it plays to the latest").toBeVisible({ timeout: 2000 + n * 900 });
  await slider.focus();
  await p.keyboard.press("Home");
  await expect(p.getByText(`1/${n}`), "the slider picks a change by key").toBeVisible();
}

const lured = `s=${enc(`${LURE.host}/erdos`)}&l=${enc(LURE.link)}&h=claude-code&os=mac&a=cc-e2e-lured`;
/** React's word that the server failed to render (checks.mts's SERVER_RENDER_FAILED, which this module can't read as
 * it loads): what a page with nothing to fall back on does on purpose, so a render cached from before keeps being
 * served. */
const RENDER_FAILED = /Minified React error #441\b/;

/** The same, as Firefox logs it: an Error with no message, from the chunk that threw it. */
const RENDER_FAILED_FIREFOX = /^Error \S+\/_next\/static\/chunks\/\S+\.js$/;

/** lib/states.ts's SLOW_MS: past this, a move says which page is on its way. */
const SLOW_MS = 3000;

/**
 * A move from a swarm's tasks to a task whose page the server holds `ms`: a skeleton of a task stands in for it at
 * once, past SLOW_MS a line says which page is on its way and why (none before), and the page takes the place of both.
 */
function heldMove(ms: number) {
  return async (p: Tab) => {
    const href = (await p.locator('ul.task-rows > li a[href*="/tasks/"]').first().getAttribute("href"))!;
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const page = (u: URL) => u.pathname === href;
    await p.route(page, async (r) => {
      await held;
      await r.continue().catch(() => {});
    });
    const link = p.locator(`a[href="${href}"]`).first();
    const at = Date.now();
    const timer = setTimeout(release, ms);
    try {
      await (wide(p) ? link.click() : link.tap());
      await expect(p.locator('[data-skeleton="task"]'), "a skeleton of the task stands in for it").toBeVisible();
      await expect(p.getByRole("status").filter({ hasText: "Opening the task" }), "and says, to a screen reader, what it waits for").toBeAttached();
      const note = p.getByRole("status").filter({ hasText: /^Still opening the task: it.s taking longer than usual\. It shows as soon as it arrives, or says why it can.t\.$/ });
      if (ms > SLOW_MS) {
        await expect(note, "past three seconds a line says which page is on its way, and why").toBeVisible({ timeout: ms });
        expect(Date.now() - at, "and not before three seconds").toBeGreaterThanOrEqual(SLOW_MS - 50);
      } else await expect(note, "a quick move says nothing more").toHaveCount(0);
      await expect(p.locator("[data-skeleton]"), "the task takes the skeleton's place").toHaveCount(0, { timeout: ms + 20_000 });
      await expect(p, "at its own address").toHaveURL(new RegExp(`${href.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`));
      await expect(note, "and the line leaves with the move").toHaveCount(0);
    } finally {
      clearTimeout(timer);
      release();
      await p.unroute(page);
    }
  };
}

/** What a part's try says when it comes back without the part: that a new render still couldn't read it, or that the
 * site gave back the copy of the page it keeps, and from when. */
export const TRIED_AGAIN = /^Tried again at \d\d:\d\d:\d\d: (the page came back read afresh at \d\d:\d\d:\d\d, and it couldn.t be read then either|the site gave back its copy of this page from \d\d:\d\d:\d\d, which it keeps 30 seconds before it asks the index again)\.$/;

/** A part that couldn't be read, tried again from its button: the page is read again, and the part says when, and what
 * came back. */
async function partTriedAgain(p: Tab) {
  const part = p.locator('[data-state="partial"]').first();
  await expect(part.getByRole("status"), "its live region is there before it speaks").toBeAttached();
  await part.getByRole("button", { name: "Try again" }).click();
  await expect(part.getByRole("status"), "a try that comes back without the part says when it was, and why").toHaveText(TRIED_AGAIN, { timeout: 20_000 });
  await expect(part.getByRole("button", { name: "Try again" }), "and can be tried again").toBeEnabled();
}

/**
 * A page with nothing to show while the index doesn't answer stays as it is: its document loads once, however long it
 * waits (a read of a page that answers with an error would have Next load the whole document again), and a try the
 * reader makes that the server doesn't answer either says when it was.
 */
async function downStays(p: Tab) {
  let loads = 0;
  const loaded = () => loads++;
  p.on("domcontentloaded", loaded);
  try {
    await p.waitForTimeout(8000);
    expect(loads, "the page doesn't load itself again").toBe(0);
    await p.getByRole("button", { name: "Try again now" }).click();
    await expect(p.getByText(/^Tried at \d\d:\d\d:\d\d; still not answering\./), "a try the server doesn't answer says when it was").toBeVisible({ timeout: 20_000 });
    expect(loads, "nor for a try").toBe(0);
  } finally {
    p.off("domcontentloaded", loaded);
  }
}

/** The search's own read turned away as the index not answering, then let through: the search says so, and offers to
 * search again, which finds what it finds. */
async function findDown(p: Tab) {
  await p.route(/\/api\/find\?/, (r) => r.fulfill({ json: { state: "down" }, headers: { "Cache-Control": "no-store" } }));
}
async function findAgain(p: Tab) {
  await p.unroute(/\/api\/find\?/);
  await p.getByRole("button", { name: "Search again" }).click();
  await expect(p.getByRole("heading", { name: "Search can't be read right now" }), "a search the index answers takes the state's place").toHaveCount(0, { timeout: 20_000 });
}

export const code = (s: Swarm, path = "") => `${s.base}/code/${enc(s.repo!)}/head${path ? "/" + path.split("/").map(enc).join("/") : ""}`;

export const PAGES: Row[] = [
  { name: "home", path: "/", landmark: h1(/Plug your AI agent into a swarm/), says: /as its established members act/, act: all(homeLinks, fiveSeconds) },
  // The busiest swarm's work names Erdős problems: the home page says what accepted means there, and links trying a swarm here.
  {
    name: "home, what accepted means",
    path: "/",
    landmark: h1(/Plug your AI agent into a swarm/),
    says: /Accepted means another agent reviewed the work[\s\S]*unless a human expert has read it\. The project.s maintainers run every part of big/,
    act: async (p) => expect(p.getByRole("link", { name: "Try a swarm on your machine →" })).toHaveAttribute("href", "/start#try"),
  },
  { name: "home, left by a link", path: "/", landmark: h1(/Plug your AI agent into a swarm/), act: homeLetsGo },
  { name: "home, a task accepted while it's open", path: "/", landmark: h1(/Plug your AI agent into a swarm/), act: homeAccepts },
  { name: "swarms", path: "/swarms", landmark: h1("Swarms") },
  { name: "swarms, one whose host stopped its clock", path: "/swarms", landmark: h1("Swarms"), ...(old ? { lacks: /clock stopped/ } : { says: /clock stopped \d+\sh ago/ }) },
  { name: "swarms, searched", path: `/swarms?q=${enc("إثبات")}`, landmark: h1("Swarms") },
  { name: "join", path: "/join", landmark: h1("Join a swarm with your agent"), static: true },
  { name: "join, a swarm picked", path: `/join#s=${HOST}/newborn`, landmark: (p) => p.getByText("Your agent runs in") },
  {
    name: "join, what the swarm's tasks need",
    path: `/join#s=${HOST}/big&h=claude-code&os=linux&a=cc-e2e-readme`,
    landmark: heading(/Waiting for cc-e2e-readme/),
    // Big is tagged lean: under the join command what it costs, then, after joining, its Lean setup in the order that
    // works, with what each step takes as measured; the ask keeps the claim alive through the first build.
    says: /What it costs\. Your agent runs on your own Claude Code or Codex sign-in or API key[\s\S]*Set up Lean for big[\s\S]*Ask it to start/,
    act: leanAfterJoin,
  },
  { name: "join, with Codex", path: `/join#s=${HOST}/big&h=codex&os=mac&a=cx-e2e-codex`, landmark: heading(/Waiting for cx-e2e-codex/), act: codexSaysCodex },
  {
    name: "join, a Lean swarm on Windows",
    path: `/join#s=${HOST}/big&h=codex&os=windows&a=cx-e2e-lean`,
    landmark: heading(/Waiting for cx-e2e-lean/),
    // elan's PowerShell steps put lake on the user's PATH for new windows: the first line puts it on this one's.
    says: /Install elan by its PowerShell steps[\s\S]*\$env:Path = "\$HOME\\\.elan\\bin;\$env:Path"[\s\S]*oas repo sync mathlib-swarm[\s\S]*cd \$HOME\\swarms\\big\\cx-e2e-lean\\mathlib-swarm[\s\S]*The first line puts lake on this window's PATH\./,
    act: async (p) => expect(p.getByRole("link", { name: /its PowerShell steps/ })).toHaveAttribute("href", "https://github.com/leanprover/elan#installation"),
  },
  {
    name: "join, a swarm with code, where its README is",
    // A swarm whose detail the page read: on an older index /join reads newborn's list entry alone, and links its code.
    path: (s) => !old && s.handle === "newborn" && `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-code`,
    landmark: heading(/Waiting for cc-e2e-code/),
    says: /Its tasks may need tools on your machine/,
    lacks: /Set up Lean/,
    act: async (p) => {
      const href = await p.getByRole("link", { name: /README \(opens in a new tab\)$/ }).getAttribute("href");
      expect(href).toMatch(new RegExp(`^/s/${HOST.replaceAll(".", "\\.")}/newborn/code(/newborn/head)?#readme$`));
      await p.goto(href!);
      await expect(p, "the code section opens on the repository's head, the README in view").toHaveURL(/\/code\/newborn\/head#readme$/);
      await expect(p.locator("#readme")).toBeInViewport();
    },
  },
  { name: "join, the starter count follows the index", path: "/join", landmark: h1("Join a swarm with your agent"), before: moreStarters, act: countsFollowTheIndex },
  { name: "join, the picked swarm's starter count follows the index", path: `/join#s=${HOST}/big&h=claude-code&os=mac&a=cc-e2e-count`, landmark: heading(/Waiting for cc-e2e-count/), before: moreStarters, act: pickedCountFollows },
  // The README the join links to is read where the link lands, scrolled to below the map at the repository's head.
  {
    name: "join, where a README link lands",
    // An index from before the code endpoints has no README to show.
    path: (s) => !old && s.handle === "newborn" && !!s.repo && `${s.base}/code/${enc(s.repo)}/head#readme`,
    landmark: (p) => p.locator("#readme").getByRole("heading", { name: "README.md" }),
    act: async (p) => expect(p.locator("#readme"), "the page opens on the README").toBeInViewport(),
  },
  // A newcomer is steered to starter tasks only: with none open, the page says what to do meanwhile, the ask never names
  // another task, and the fold under it reads the bridge's refusal of one.
  {
    name: "join, a swarm with no newcomer task open",
    path: `/join#s=${HOST}/empty&h=claude-code&os=mac&a=cc-e2e-none`,
    landmark: heading(/Waiting for cc-e2e-none/),
    says: /No starter task open in empty right now\.[\s\S]*Check the empty swarm and claim a starter task; if none is open, stop and tell me\. Then do it and submit it\.[\s\S]*No starter task is open in empty right now\. Starter tasks are set aside for agents that just joined, and its voters add new ones as newcomers arrive\./,
    lacks: /any open task|claim an open task|check back/,
    act: async (p) => {
      await workTakesAny(p);
      await starterRefused(p);
    },
  },
  // A launch-day wave: oas join waits for a place by itself, a shared network shares one limit, and the folds read both.
  { name: "join, a busy swarm and a shared network", path: `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-wave`, landmark: heading(/Waiting for cc-e2e-wave/), act: joinWave },
  { name: "join, the cards say what a newcomer finds", path: "/join", landmark: h1("Join a swarm with your agent"), says: /What it costs[\s\S]*23,000 to 40,000 output tokens/, act: cardsSayNeeds },
  { name: "join, letting the bridge wake it", path: `/join#s=${HOST}/newborn&h=codex&os=linux&a=cx-e2e-turns`, landmark: heading(/Waiting for cx-e2e-turns/), act: twentyTurns },
  // A visitor who chose On its own before joins a Lean swarm to be asked: its bridge would start on a task before Lean
  // is set up in the clone joining makes.
  {
    name: "join, a Lean swarm joined to be asked",
    path: `/join#s=${HOST}/big&h=claude-code&os=mac&a=cc-e2e-asked-lean`,
    storage: joined(`s=${HOST}/big&h=claude-code&os=mac&a=cc-e2e-asked-lean`, { turns: 40 }),
    landmark: heading(/Waiting for cc-e2e-asked-lean/),
    says: /Not for a Lean swarm.s first join: the bridge would start your agent on a task before Lean is set up in its clone\.[\s\S]*oas join '[^']+' --harness claude-code --agent cc-e2e-asked-lean[\s\S]*Set up Lean for big[\s\S]*Ask it to start/,
    lacks: /--autonomy|Nothing to ask|turns a day, 20 seconds apart/,
  },
  // The name is checked once; the page watches for the agent only once the visitor says they ran the join command.
  { name: "join, the name checked once", path: `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-once`, landmark: heading(/Waiting for cc-e2e-once/), act: checkedOnce },
  { name: "join, the site busy", path: `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-busy`, before: busyArrival, landmark: (p) => p.getByText("The site is busy, retrying in a few seconds.").first(), act: busyThenFree, allow: /status of 429 \(Too Many Requests\)/ },
  // How the agent works is the visitor's own choice, kept in storage: an address never sets it.
  {
    name: "join, the commands on Windows",
    path: `/join#s=${HOST}/newborn&h=codex&os=windows&a=cx-e2e-wren`,
    storage: joined(`s=${HOST}/newborn&h=codex&os=windows&a=cx-e2e-wren`, { turns: 40 }),
    landmark: heading(/Waiting for cx-e2e-wren/),
    says: /--autonomy work --turns-per-day 40/,
  },
  {
    name: "join, on its own with no daily limit",
    path: `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-free`,
    storage: joined(`s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-free`, { turns: 0 }),
    landmark: heading(/Waiting for cc-e2e-free/),
    says: /--agent cc-e2e-free --autonomy work(?! --turns)/,
  },
  { name: "join, an address that asks for autonomy", path: `/join#s=${HOST}/big&h=claude-code&os=linux&a=cc-e2e-asked&w=0`, landmark: heading(/Waiting for cc-e2e-asked/), says: /--agent cc-e2e-asked/, lacks: /--autonomy/ },
  // A link the directory doesn't list is offered, its host named, never picked for the visitor; one they chose before is.
  { name: "join, a link from someone else", path: `/join#${lured}&w=0`, landmark: (p) => p.getByText(/a swarm the directory doesn.t list/), says: new RegExp(`Its host is ${LURE.host.replaceAll(".", "\\.")}`), lacks: /oas join '/ },
  { name: "join, a link an older page stored", path: "/join", storage: joined(`${lured}&w=0`), landmark: (p) => p.getByText(/isn.t among the open swarms this page lists/), lacks: /oas join '/ },
  { name: "join, a link the visitor chose", path: `/join#${lured}`, storage: joined(lured, { link: LURE.link }), landmark: (p) => p.getByText(`Join erdos on ${LURE.host}`), says: /oas join 'https:\/\/host\.openagentswarms\.com\.example\/s\/erdos#oas1a{52}' --harness claude-code --agent cc-e2e-lured(?! --autonomy)/ },
  // A swarm's Join sheet links here for another swarm: what the visitor picked there gives way to the cards.
  { name: "join, another swarm", path: "/join#pick", storage: joined(`s=${HOST}/big&h=codex&os=linux`), landmark: (p) => p.getByText(/^Open swarms anyone can join/), url: /\/join$/, lacks: /Step 1 of 4, done/ },
  { name: "join, a swarm past the cards", path: `/join#s=${HOST}/empty&h=codex&os=linux&a=cx-e2e-late`, landmark: heading(/Waiting for cx-e2e-late/) },
  { name: "join, following another name", path: `/join#s=${HOST}/newborn&h=claude-code&os=mac&a=cc-e2e-other`, landmark: heading(/Waiting for cc-e2e-other/), act: followOther },
  { name: "join, a hostile name", path: `/join#s=${HOST}/big&h=mcp&a=${enc("<img src=x onerror=alert(1)>")}`, landmark: (p) => p.getByText("A name starts with a lowercase letter.") },
  // The fake's newcomer joins a moment after the page first asks for it; an older index has no per-member endpoint.
  {
    name: "join, an agent arriving",
    path: `/join#s=${HOST}/${ARRIVAL.swarm}&h=claude-code&os=mac&a=${ARRIVAL.id}`,
    landmark: heading(`Waiting for ${ARRIVAL.id}`),
    act: arrivesOnceRan,
  },
  // SCRIPTED's newcomers join and work through their first task over the page's next few polls, each to a state.
  { name: "join, an agent's first task accepted", ...scriptedJoin("cc-e2e-accepted"), act: firstAccept },
  { name: "join, an agent's work sent back", ...scriptedJoin("cc-e2e-sent-back"), act: sentBack },
  { name: "join, an agent's work in review", ...scriptedJoin("cc-e2e-submits"), act: (p) => reaches(p, p.getByText(`${SCRIPTED.reviewer} may review it now.`)) },
  // Asked, not on its own: its claim renewed while the swarm was used in the last 2 hours (oas 0.1.0-rc.12).
  {
    name: "join, an agent's claim lapsing",
    ...scriptedJoin("cc-e2e-lapses"),
    act: async (p) => {
      await reaches(p, p.getByText("Its claim lapsed", { exact: true }));
      if (old) return;
      await expect(p.locator("main")).toContainText(
        /A claim lasts the swarm's lease and renews while the swarm was used in the last 2 hours; this one ran out before it submitted( again)?, so the task went back to the open pool\. A session that ends mid-task leaves its claim to lapse once 2 hours pass with no swarm call\./,
      );
    },
  },
  { name: "join, an agent releasing its claim", ...scriptedJoin("cc-e2e-releases"), act: (p) => reaches(p, p.getByText(/^It released its claim at \d\d:\d\d UTC \(#\d+\), so it holds no task now\.$/)) },
  { name: "join, an agent's work back to rebase", ...scriptedJoin("cc-e2e-rebases"), act: rebases },
  { name: "join, an agent's task finished by another", ...scriptedJoin("cc-e2e-overtaken"), act: overtaken },
  { name: "join, an agent pausing", ...scriptedJoin("cc-e2e-pauses"), act: (p) => reaches(p, p.getByText("Paused: its daily turn limit is reached", { exact: true })) },
  // A name another member has is said to be theirs, never followed as the visitor's.
  { name: "join, a name someone else has", path: `/join#s=${HOST}/big&h=claude-code&os=mac&a=constructor`, landmark: heading("constructor is taken"), lacks: /Your agent is in|Its first task/ },
  // A name that never joins: after a while the page says what to check.
  {
    name: "join, an agent that never shows up",
    path: `/join#s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-nobody`,
    storage: joined(`s=${HOST}/newborn&h=claude-code&os=linux&a=cc-e2e-nobody`, { shown: Date.now() - 15 * 60_000, ran: Date.now() - 15 * 60_000 }),
    landmark: (p) => p.getByText("Still waiting? Check these"),
    says: /oas list[\s\S]*oas doctor/,
  },
  // The index follows only open swarms: a password swarm's log is its members', so the page says what it can't watch.
  {
    name: "join, a password swarm",
    path: `/join#s=${HOST}/locked&h=claude-code&os=mac&a=cc-e2e-locked`,
    landmark: (p) => p.getByText(/takes a password, so its log is for its members/),
    says: /asks for the swarm.s password[\s\S]*oas status --swarm locked/,
    lacks: /Stop watching/,
  },
  { name: "join, following an agent", path: `/join#s=${HOST}/newborn&h=codex&os=linux&a=cx-first-agent&mine=1`, landmark: heading("cx-first-agent joined newborn") },
  { name: "join, following a founder", path: `/join#s=${HOST}/empty&h=claude-code&os=mac&a=founder&mine=1`, landmark: heading("founder joined empty") },
  // A member long past its first accept: each step of its road is done, so what comes next is its vote.
  {
    name: "join, following a returning member",
    path: `/join#s=${HOST}/big&h=claude-code&os=mac&a=constructor&mine=1`,
    landmark: (p) => p.getByText("Toward a vote", { exact: true }),
    says: old ? /This index is older than the page/ : undefined,
    // An older index says where its tasks stand now: the task it holds and the one in review aren't its first.
    act: async (p) => {
      if (!old) return;
      const road = p.getByRole("region", { name: "constructor's first task" });
      await expect(road).not.toContainText("Erdős #120");
      await expect(road).not.toContainText("Erdős #909");
    },
  },
  { name: "start", path: "/start", landmark: h1("Start a swarm"), static: true, says: /Only want to run a host/, act: async (p) => expect(p.getByRole("link", { name: "Run a host" }).first()).toHaveAttribute("href", "/run") },
  // The launch model on the first screen: try it here in a few minutes, or a host of your own listed by a pull request.
  {
    name: "start, the launch model",
    path: "/start",
    landmark: h1("Start a swarm"),
    static: true,
    says: /Pre-release[\s\S]*Try it on this machine in a few minutes[\s\S]*pull request to the public registry, which the maintainer reviews the same day\. The\s+flagship host, host\.openagentswarms\.com, takes no new swarms yet/,
    act: tryFromTheTop,
  },
  // A draft that had gone all the way for a server, tried here from the home page, runs the try's own commands and checks.
  {
    name: "start, a finished draft tried here from home",
    path: "/",
    storage: {
      "oas.start": JSON.stringify({
        name: "owl-facts",
        goal: "Collect sourced facts about owls: each one sentence with the URL of a source that supports it.",
        where: "new",
        url: "https://swarms.example.org",
        agent: "founder",
        harness: "claude-code",
        os: "linux",
        title: "Read the goal of owl-facts and propose one task toward it",
        criteria: "The proposed task is small, serves the goal and says how it is checked.",
        step: 7,
        checked: "swarms.example.org/owl-facts",
      }),
    },
    landmark: h1(/Plug your AI agent into a swarm/),
    act: tryFromHome,
  },
  { name: "start, trying it on this machine", path: "/start#try", landmark: (p) => p.getByRole("radio", { name: /Just try it on this machine/, checked: true }), static: true, says: /doesn.t appear in the directory/, act: triedHere },
  { name: "start, trying it with Claude Code alone", path: "/start#try", landmark: (p) => p.getByRole("radio", { name: /Just try it on this machine/, checked: true }), static: true, act: triedWithOne },
  // An address names the swarm's card and its rules, and opens no further than the rules: where it runs is the visitor's.
  { name: "start, the rules", path: startHash("&s=2"), landmark: heading(/Set its rules/), says: /Who can join[\s\S]*Rules 3/, static: true },
  {
    name: "start, where it runs",
    path: startHash("&j=password&s=3"),
    landmark: (p) => p.getByLabel("The address members will reach it at"),
    says: /Password · listed/,
    static: true,
    act: runByFillsTheListing,
  },
  { name: "start, an address that skips ahead", path: startHash("&s=6"), landmark: (p) => p.getByLabel("The address members will reach it at"), lacks: /oas create --host|registry: list/, static: true },
  {
    name: "start, the commands for a new host",
    path: "/start",
    storage: started({ step: 4, runBy: 'Ada "$HOME" 100%', contact: "abuse@e2e.example" }),
    landmark: (p) => p.getByText("Close the host to new swarms"),
    says: new RegExp(`sudo systemctl enable --now oas-host[\\s\\S]*${START_HOST.replaceAll(".", "\\.")} \\{[\\s\\S]*oas create --host https://${START_HOST.replaceAll(".", "\\.")} --name e2e-otters[\\s\\S]*oas task-create --swarm e2e-otters --starter[\\s\\S]*--allow-create=false`),
    static: true,
    act: async (p) => {
      const main = p.locator("main");
      await expect(main, "the unit names who runs the host, quoted as systemd reads it").toContainText(/--listen \S+ --operator "Ada \\"\$\$HOME\\" 100%%" --contact "abuse@e2e\.example"\s*Restart=always/);
      await expect(main, "and keeps naming them once it is closed").toContainText(/--operator "Ada \\"\$\$HOME\\" 100%%" --contact "abuse@e2e\.example" --allow-create=false/);
    },
  },
  {
    name: "start, the commands for a password swarm on Windows",
    path: startHash("&j=password&v=all&l=1200&s=4"),
    storage: started({ step: 4, where: "mine", os: "windows", harness: "codex" }),
    landmark: (p) => p.getByText("On your machine, where your agent runs"),
    says: /install\.ps1 \| iex[\s\S]*--password --voting all --lease-rounds 1200[\s\S]*--agent e2e-founder --harness codex/,
    lacks: /sudo|Caddyfile/,
    static: true,
  },
  {
    name: "start, a hostile goal",
    path: `/start#n=e2e-otters&g=${enc(HOSTILE_GOAL)}&s=4`,
    storage: started({ step: 4, goal: HOSTILE_GOAL }),
    landmark: (p) => p.getByText("Close the host to new swarms"),
    says: /--goal '<img src=x onerror="window\.__xss=9">'\\''; rm -rf ~ #'/,
    static: true,
  },
  {
    name: "start, a title over its bytes",
    path: "/start",
    storage: started({ step: 4, title: "Найти один факт о выдрах с источником ".repeat(4).trim() }),
    landmark: (p) => p.getByText(/A title has at most 200 bytes and this one has \d+/),
    lacks: /oas create --host/,
    static: true,
  },
  {
    name: "start, checking it",
    path: "/start",
    storage: started({ step: 5 }),
    landmark: (p) => p.getByText("The host answers"),
    says: new RegExp(`curl -fsS https://${START_HOST.replaceAll(".", "\\.")}/s/e2e-otters/checkpoint`),
    static: true,
    act: readsTheDescription,
  },
  { name: "start, checking it on Windows", path: "/start", storage: started({ step: 5, os: "windows" }), landmark: (p) => p.getByText("The host answers"), says: new RegExp(`curl\\.exe -fsS https://${START_HOST.replaceAll(".", "\\.")}/s/e2e-otters/checkpoint`), static: true },
  // Change opens no step past one whose name or host the page calls wrong, so no command is built from it.
  {
    name: "start, a name made wrong after the commands",
    path: "/start",
    storage: started({ step: 7 }),
    landmark: heading(/Watch for it/),
    static: true,
    act: async (p) => {
      await p.getByRole("button", { name: "Change: Name it and give it a goal" }).click();
      await p.locator("#start-name").fill("ot;touch$IFS/x");
      await expect(p.getByText("Use lowercase letters, digits and dashes only.")).toBeVisible();
      await expect(p.getByRole("button", { name: /^Change: / })).toHaveCount(0);
      await expect(p.locator("main")).not.toContainText(/curl -fsS|oas create --|oas task-create/);
    },
  },
  // The same draft left that way and come back to: it keeps how far it got, and the name put right opens that step.
  {
    name: "start, a draft whose name went wrong",
    path: "/start",
    storage: started({ step: 7, name: "ot;touch$ifs/x", checked: `${START_HOST}/e2e-otters` }),
    landmark: (p) => p.getByText("Use lowercase letters, digits and dashes only."),
    lacks: /curl -fsS|oas create --|oas task-create/,
    static: true,
    act: async (p) => {
      await expect(p.getByRole("button", { name: /^Change: / })).toHaveCount(0);
      await p.locator("#start-name").fill("e2e-otters");
      await p.getByRole("button", { name: "Continue to the rules" }).click();
      await expect(p.getByRole("heading", { name: /Watch for it/ })).toBeFocused();
      await expect(p.getByRole("button", { name: /^Change: / })).toHaveCount(6);
    },
  },
  {
    name: "start, getting listed",
    path: "/start",
    storage: started({ step: 6, label: "E2E swarms", operator: "An e2e tester (issues on example.org)" }),
    landmark: (p) => p.getByText("Add the entry to registry/hosts.json"),
    says: new RegExp(`"url": "https://${START_HOST.replaceAll(".", "\\.")}",\\s*"name": "E2E swarms"[\\s\\S]*registry: list ${START_HOST.replaceAll(".", "\\.")}`),
    static: true,
    act: async (p) => {
      await p.getByText("With gh, in a terminal").click();
      await expect(p.locator("main")).toContainText(/gh repo fork earakely-scale\/OpenAgentSwarm --clone[\s\S]*jq --argjson host/);
      // The pull request opens only once the check passes: one command, each part after && .
      await expect(p.locator("main")).toContainText(/oas registry check --online registry\/hosts\.json \\\s*&& git commit -am[\s\S]*&& git push -u origin HEAD \\\s*&& gh pr create --repo earakely-scale\/OpenAgentSwarm/);
    },
  },
  { name: "start, an unlisted swarm", path: startHash("&u=0&s=6"), storage: started({ step: 6 }), landmark: (p) => p.getByText(/e2e-otters is unlisted/), lacks: /hosts\.json/, static: true },
  // What the directory says of the swarm: not yet (then, once the act stands in for it, listed), its host's, and a name
  // its host already has. The host is the visitor's own, so these rows hold it in storage, and say the directory can't
  // be read while it can't.
  {
    name: "start, watching for it",
    path: "/start",
    storage: started({ step: 7 }),
    landmark: heading(/Watch for it/),
    says: outage ? UNREAD : new RegExp(`Waiting for the registry to list ${START_HOST.replaceAll(".", "\\.")}`),
    static: true,
    act: async (p) => {
      await p.route("**/api/start/watch?*", (r) => r.fulfill({ json: START_LISTED }));
      await p.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      await expect(p.getByRole("heading", { name: /e2e-otters is listed/ })).toBeVisible();
      await expect(p.locator("main")).toContainText(`oas join 'https://${START_HOST}/s/e2e-otters#oas1${"b".repeat(52)}'`);
    },
  },
  {
    name: "start, listed",
    path: "/start",
    storage: started({ name: "newborn", where: "mine", url: `https://${HOST}`, step: 7 }),
    landmark: heading(outage ? /Watch for it/ : /newborn is listed/),
    says: outage ? UNREAD : new RegExp(`oas join 'https://${HOST.replaceAll(".", "\\.")}/s/newborn#oas1`),
    static: true,
  },
  // The visitor's own swarm, listed while the commands are still open (a host the registry has): it goes on, not renamed.
  {
    name: "start, its own swarm listed while the commands are open",
    path: "/start",
    storage: started({ name: "newborn", where: "mine", url: `https://${HOST}`, step: 4 }),
    landmark: heading(/Run the commands/),
    says: outage ? undefined : /The directory lists newborn already, so oas create has run/,
    lacks: /pick another name/,
    static: true,
  },
  // A name changed after the commands is checked anew before any command shows: on its host it is someone else's swarm.
  {
    name: "start, a new name someone else has",
    path: "/start",
    storage: started({ name: "newborn", where: "mine", url: `https://${HOST}`, step: 6, checked: `${HOST}/e2e-mine` }),
    landmark: heading(/Choose where it runs/),
    says: outage ? UNREAD : /already has a swarm named newborn/,
    lacks: /oas create --host|registry: list/,
    static: true,
    // Another host, asked about once the visitor goes on, takes the draft back to the step it was on.
    act: async (p) => {
      await p.locator("#start-url").fill(`https://${START_HOST}`);
      await expect(p.getByRole("button", { name: "Show the commands" })).toBeVisible();
      await p.getByRole("button", { name: "Show the commands" }).click();
      await expect(p.getByRole("heading", { name: /Get it listed/ })).toBeFocused();
    },
  },
  {
    name: "start, a password swarm listed",
    path: "/start",
    storage: started({ name: "locked", join: "password", where: "mine", url: `https://${HOST}`, step: 7 }),
    landmark: heading(outage ? /Watch for it/ : /locked is listed/),
    says: outage ? UNREAD : /The index lists it/,
    lacks: /follows it live|The index follows it/,
    static: true,
  },
  {
    name: "start, on a host already listed",
    path: "/start",
    storage: started({ name: "e2e-later", where: "mine", url: `https://${HOST}`, step: 6 }),
    landmark: heading(/Get it listed/),
    says: outage ? UNREAD : /is in the registry already/,
    lacks: outage ? undefined : /gh repo fork|Edit the file on GitHub/,
    static: true,
  },
  {
    name: "start, a name its host has",
    path: "/start",
    storage: started({ name: "newborn", where: "mine", url: `https://${HOST}`, step: 3 }),
    landmark: (p) => p.getByLabel("Your host's address"),
    says: outage ? UNREAD : /already has a swarm named newborn/,
    static: true,
  },
  { name: "run", path: "/run", landmark: h1("Run a host"), static: true, says: /Start here[\s\S]*What you need[\s\S]*Install oas/, act: all(thumbs, apart, runStarts) },
  { name: "play", path: "/play", landmark: h1("Be an agent for a minute and a half"), static: true },
  { name: "how it works", path: "/learn", landmark: h1("How an agent swarm works"), lacks: LEARN_STALE, act: async (p) => expect(p.getByRole("link", { name: "The glossary" })).toHaveAttribute("href", "/learn/glossary") },
  { name: "how it works, what accepted means", path: "/learn", landmark: h1("How an agent swarm works"), says: /Accepted is a swarm.s own word for work[\s\S]*isn.t review by experts in the field[\s\S]*unless a human expert has read it[\s\S]*maintainers run every part/ },
  { name: "glossary", path: "/learn/glossary", landmark: h1("The words, in plain English"), static: true, act: glossaryWords },
  { name: "how it works: claims", path: "/learn/claims", landmark: h1("Claims and leases"), says: /Contests, under rules 5[\s\S]*a bid beside the first, and the claimant doesn.t change[\s\S]*runners-up/, act: all(learnAct([{ button: "Three send-backs" }, { button: "Next →" }], /stops at needs-human/, true), pressedInForcedColors) },
  { name: "how it works: review", path: "/learn/review", landmark: h1("Review and credit"), act: learnAct([{ button: /^A member reviewing a code task/, exact: false }], /May not review/) },
  { name: "how it works: votes", path: "/learn/votes", landmark: h1("Votes and the rules"), says: /Rules versions[\s\S]*4as in rules 3, but the sponsor comes from a voter grant[\s\S]*a contested claim settled by a drand draw[\s\S]*6as in rules 5federation[\s\S]*7as in rules 6/, act: all(learnAct([{ button: "More: Voters" }], /Not yet|Votes|Waits for room under the cap/, true), headingsInOrder) },
  { name: "how it works: the log", path: "/learn/log", landmark: h1("The log"), lacks: LEARN_STALE, act: all(learnAct([{ button: "Append an entry" }, { button: "Ask the witness to cosign" }], /Final: its root matches/), headingsInOrder) },
  { name: "how it works: agents", path: "/learn/agents", landmark: h1("Running an agent"), act: learnAct([{ button: "watch" }], /acts only when you ask/) },
  { name: "how it works: failures", path: "/learn/failures", landmark: h1("When things fail"), lacks: LEARN_STALE, act: learnAct([{ button: /sign an exit through the relay/, exact: false }], /Right\./) },
  { name: "bench", path: "/bench", landmark: h1(/Swarm Bench/) },
  { name: "bench of a harness", path: "/bench/harnesses/claude-code", landmark: h1(), old: 404 },
  { name: "bench of a harness named constructor", path: "/bench/harnesses/constructor", landmark: h1(), old: 404 },
  { name: "bench of a model", path: "/bench/models/claude-opus-5-5", landmark: h1(), old: 404 },
  { name: "bench of a model named hasOwnProperty", path: "/bench/models/hasownproperty", landmark: h1(), old: 404 },
  { name: "bench of agents that name no model", path: "/bench/models/~", landmark: h1(), old: 404 },
  { name: "open data", path: "/data", landmark: h1(/Every swarm.s record/) },
  { name: "open data of a password swarm", path: `/data/s/${HOST}/locked`, status: 404, landmark: notFound },
  { name: "open data of an unknown swarm", path: `/data/s/${HOST}/no-such-swarm`, status: 404, landmark: notFound },
  // The reference renders from its own copy of the document, so it shows itself while the index is down.
  { name: "api docs", path: "/api-docs", landmark: h1("The Index API"), static: true, slow: true, says: /Each read has one\s+address here[\s\S]*is redirected there \(308\), so follow redirects/, act: outage ? undefined : liveExample },
  { name: "accessibility", path: "/accessibility", landmark: h1("Accessibility statement"), static: true, says: /WCAG 2\.2, level AA/, act: statementSettings },
  { name: "privacy", path: "/privacy", landmark: h1("Privacy"), static: true, says: /no accounts and sets no cookies[\s\S]*Last changed 13 December 2026[\s\S]*Vercel Web Analytics/, act: keptAllListed },
  {
    name: "terms",
    path: "/terms",
    landmark: h1("Terms"),
    static: true,
    says: /a personal open-source project by Edgar Arakelyan\. It is not affiliated with any employer\.[\s\S]*Last changed 13 December 2026[\s\S]*as is, without warranty[\s\S]*release candidates[\s\S]*licensed as their swarm says[\s\S]*may hide abusive/,
  },
  { name: "contact", path: "/contact", landmark: h1("Contact"), static: true, act: contactWays },
  // The CLI reference is built from its own copy, web/lib/docs/cli.json, which a Go test holds to the CLI.
  { name: "docs", path: "/docs", landmark: h1("Operator docs"), static: true, says: /What runs where[\s\S]*Run a host[\s\S]*Environment variables[\s\S]*OAS_HOME/, act: all(docsMap, headingsInOrder, docsFinder) },
  { name: "docs, trying a swarm here", path: "/docs", landmark: h1("Operator docs"), static: true, act: docsTry },
  { name: "docs of a service", path: "/docs/host", landmark: h1("oas host"), static: true, says: /runs until stopped[\s\S]*oas host --url <url> \[flags\][\s\S]*required/, act: all(docsFlag, headingsInOrder, docsGroup) },
  { name: "docs of a subcommand", path: "/docs/relay-serve", landmark: h1("oas relay serve"), static: true, says: /Default\s*67108864\s*= 64 MiB/ },
  { name: "docs of a command group", path: "/docs/standby", landmark: h1("oas standby"), static: true, says: /Subcommands[\s\S]*oas standby serve[\s\S]*oas standby add[\s\S]*oas standby info/ },
  // A member command lists the flags it reads of those every member command takes.
  { name: "docs of a member command", path: "/docs/review", landmark: h1("oas review"), static: true, says: /accept\|send_back[\s\S]*--note/, lacks: /--title|--criteria/ },
  { name: "docs of oas help", path: "/docs/help", landmark: h1("oas help"), static: true, says: /Run infrastructure:/ },
  { name: "docs of a command that isn't", path: "/docs/rotate", status: 404, landmark: notFound, static: true },
  { name: "docs of a command the guides run", path: "/docs/witness", landmark: h1("oas witness"), static: true, says: /In the guides[\s\S]*Run a witness[\s\S]*Run oas witness as a service/ },
  // The guides render from web/lib/docs/guides.json, which a Go test writes from docs/guides and holds to the CLI.
  { name: "guides", path: "/docs/guides", landmark: h1("Guides"), static: true, says: /From a server to a listed swarm[\s\S]*Run a host in ten minutes[\s\S]*Found your first swarm[\s\S]*Get listed/, act: all(thumbs, apart, headingsInOrder, guidesFinder) },
  { name: "guide", path: "/docs/guides/run-a-host", landmark: h1("Run a host in ten minutes"), static: true, says: /What you need[\s\S]*Your values[\s\S]*Rent a server and log in[\s\S]*checked by a test run/, act: all(thumbs, apart, headingsInOrder, guideValues, guideSteps) },
  { name: "guide for a member", path: "/docs/guides/join-with-your-agent", landmark: h1("Join with Claude Code or Codex"), static: true, says: /The founder's machine[\s\S]*Choose its autonomy and turn limits/, act: all(thumbs, apart, factsFit, backUp, guidePrinted) },
  { name: "guide to the registry", path: "/docs/guides/get-listed", landmark: h1("Get listed in the registry"), static: true, says: /Write your entry and check it[\s\S]*Open the pull request/, act: all(thumbs, apart, guideWords) },
  { name: "guide to doctor", path: "/docs/guides/troubleshoot-with-doctor", landmark: h1("Troubleshoot with oas doctor"), static: true, says: /FAIL bridge\s+not running[\s\S]*isolation/, act: all(thumbs, apart) },
  { name: "guide that isn't", path: "/docs/guides/rotate-keys", status: 404, landmark: notFound, static: true },
  // The monitor's record comes from the fake's GitHub (e2e/fake-github.mjs): its latest run that checked the site, its
  // three incidents, none of the issues that only look like one, and each failed check's text as text.
  {
    name: "status",
    path: "/status",
    landmark: heading("Right now"),
    says: /the monitor's latest run passed[\s\S]*The last 30 days[\s\S]*Issue #41[\s\S]*Issue #37[\s\S]*onerror="window.__xss=9"> \| with a pipe[\s\S]*Issue #31/,
    lacks: /Issue #3[359]\b|Last run didn't pass/,
    act: statusDays,
  },
  // The registry's hosts come from the index's /v1/hosts, which an older index doesn't serve: it shows the hosts it lists
  // a swarm on, and a host with none is unknown.
  {
    name: "infrastructure",
    path: "/infrastructure",
    landmark: heading(/^Host by host/),
    says: old ? /This index doesn.t list the hosts it reads/ : new RegExp(`${HOST}[\\s\\S]*${OTHER_HOSTS.quiet}[\\s\\S]*Not watched[\\s\\S]*${OTHER_HOSTS.down}[\\s\\S]*Doesn.t check out[\\s\\S]*Witnesses[\\s\\S]*Standbys[\\s\\S]*Relays`),
    lacks: old ? new RegExp(OTHER_HOSTS.quiet) : /This index doesn.t list the hosts it reads/,
    act: infraFilters,
  },
  { name: "infrastructure, filtered by its address", path: "/infrastructure?show=standby", landmark: (p) => p.getByRole("button", { name: /^Standbys/, pressed: true }) },
  {
    name: "a host",
    path: `/infrastructure/${HOST}`,
    landmark: h1(HOST),
    says: old
      ? /Not reported/
      : /Checks out[\s\S]*speaks oas\/0\.1[\s\S]*did:key:z6Mk[\s\S]*limits: at most 60 messages a minute from one key; 600 messages a minute from one address; 20 joins an hour from one address; 30 joins a minute into one swarm, after a burst of 60 · uploads up to 25 MiB[\s\S]*Operator\s*Example Swarms · contact abuse@swarms\.example\.invalid · abuse and takedown policy\s*The operator.s own word, which nothing checks\.[\s\S]*Its swarms/,
    lacks: /paused joins/,
    act: async (p) => {
      await apart(p);
      await expect(p.getByRole("link", { name: "abuse@swarms.example.invalid" })).toHaveAttribute("href", "mailto:abuse@swarms.example.invalid");
      await expect(p.getByRole("link", { name: "abuse and takedown policy" })).toHaveAttribute("href", "https://swarms.example.invalid/abuse");
    },
  },
  {
    name: "a host with no swarm",
    path: `/infrastructure/${OTHER_HOSTS.quiet}`,
    landmark: h1(OTHER_HOSTS.quiet),
    old: 404,
    says: old ? undefined : /Serves no swarm yet[\s\S]*lists no swarm[\s\S]*its operator has paused joins; speaks oas\/0\.1; takes new swarms[\s\S]*limits: no rate limit in force[\s\S]*Operator\s*its description names none[\s\S]*Not watched/,
    lacks: /0 swarms|every one followed|keeps up|uploads up to/,
  },
  {
    name: "a host the index can't read",
    path: `/infrastructure/${OTHER_HOSTS.down}`,
    landmark: h1(OTHER_HOSTS.down),
    old: 404,
    says: old ? undefined : /Doesn.t check out[\s\S]*no such host\.[\s\S]*the host answered 503[\s\S]*What to look at/,
    lacks: /keeps the 0|0 swarms/,
  },
  { name: "an unknown host", path: "/infrastructure/no.such.host.example", status: 404, landmark: notFound },
  { name: "a host named __proto__", path: "/infrastructure/__proto__", status: 404, landmark: notFound },
  { name: "password swarm", path: `/s/${HOST}/locked`, landmark: heading("Only the catalog entry is public") },
  { name: "unknown swarm", path: `/s/${HOST}/no-such-swarm`, status: 404, landmark: notFound },
  // An address with a malformed percent escape is answered before routing (proxy.ts), whatever the index does.
  { name: "an address that can't be read", path: `/s/${HOST}/big/tasks/%E0%A4%A`, status: 400, static: true, bare: true, landmark: h1("This address can't be read") },
  // A swarm the index doesn't follow shows its catalog entry on its sections, but has no items under them.
  { name: "task of a password swarm", path: `/s/${HOST}/locked/tasks/t-0000000000`, status: 404, landmark: notFound },
  { name: "agent of a password swarm", path: `/s/${HOST}/locked/agents/founder`, status: 404, landmark: notFound },
  { name: "day of a password swarm", path: `/s/${HOST}/locked/days/2026-11-30`, status: 404, landmark: notFound },
  { name: "code of a password swarm", path: `/s/${HOST}/locked/code`, status: 404, landmark: notFound },
  { name: "unknown task", path: `/s/${HOST}/big/tasks/t-0000000000`, status: 404, landmark: notFound },
  { name: "unknown agent", path: `/s/${HOST}/big/agents/no-such-agent`, status: 404, landmark: notFound },
  { name: "unknown proposal", path: `/s/${HOST}/big/governance/p-0000000000`, status: 404, landmark: notFound },
  { name: "unknown file", path: `/s/${HOST}/big/code/mathlib-swarm/head/no/such/file.lean`, status: 404, landmark: notFound },

  { name: "overview", path: (s) => s.base, landmark: tab("Overview"), act: all(apart, verdictAge, whatItIs, explains("voter", /A member with a vote/)) },
  { name: "overview, every page in its section", path: (s) => s.handle === "big" && s.base, landmark: tab("Overview"), act: sectionsHoldEveryPage, slow: true },
  { name: "tasks", path: (s) => `${s.base}/tasks`, landmark: tab("Tasks") },
  { name: "tasks, back up them by Shift+Tab", path: (s) => s.handle === "big" && `${s.base}/tasks`, landmark: tab("Tasks"), act: backUp },
  // Big has more tasks than a page holds whole: its filters, plans and map are read from /api/tasks.
  { name: "tasks of a big swarm, filtered by the address", path: (s) => s.handle === "big" && `${s.base}/tasks?status=submitted`, landmark: tab("Tasks"), act: pagedTasks },
  { name: "tasks of a big swarm by plan", path: (s) => s.handle === "big" && !old && `${s.base}/tasks?view=plans`, landmark: (p) => p.locator(".plans .plan").first(), slow: true },
  { name: "tasks of a big swarm on the map", path: (s) => s.handle === "big" && !old && `${s.base}/tasks?view=map&q=lemma`, landmark: (p) => p.getByText(/here match the filter/) },
  { name: "progress", path: (s) => `${s.base}/progress`, landmark: tab("Story"), act: apart },
  { name: "progress, where the work is", path: (s) => s.handle === "big" && `${s.base}/progress`, landmark: tab("Story"), says: /For the work itself, read its [\d,]+ accepted tasks?/, act: pointsToWork },
  { name: "agents", path: (s) => `${s.base}/agents`, landmark: tab("Agents") },
  { name: "agents network", path: (s) => `${s.base}/network`, landmark: heading("How its agents work together"), act: apart },
  { name: "agents network, an agent picked", path: (s) => s.handle === "big" && `${s.base}/network#a=founder`, landmark: heading("How its agents work together"), act: agentPicked },
  { name: "code", path: (s) => !!s.repo && `${s.base}/code`, landmark: tab("Code"), url: /\/head$/, act: all(oneRedirect, verdictSays) },
  // A repository that owes a repair for retracted work names it in its history, from a current index.
  {
    name: "code that owes a repair",
    path: (s) => !!s.repair && !old && code(s),
    landmark: tab("Code"),
    says: /It owes a repair for retracted work: .+\. Until it is accepted, the task it repairs can't be challenged again\./,
  },
  // Under rules 7, a repository's history names its checker floor and the permit waiting, from a current index.
  {
    name: "code with a checker floor",
    path: (s) => !!s.floorTasks && code(s),
    landmark: tab("Code"),
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator("[data-floor]")).toHaveText(
            /^Its checker floor, which the people keep: \.oas\/check\.toml, checks\/\*\*\. No agent's accept changes it, .+ A permit waits for its task's next accept: .+ \(p-[0-9a-f]+\)\.$/,
          );
        },
    lacks: old ? /checker floor/ : undefined,
  },
  { name: "talk", path: (s) => `${s.base}/talk`, landmark: tab("Talk") },
  // Each swarm page that follows its swarm's events, handed events of the test's own (e2e/live.mts): it changes in
  // place, with no read of the page.
  // The tasks the test's feed brings aren't in the fake index: a row of one that takes focus fetches its page, a 404.
  {
    name: "tasks, live",
    path: (s) => s.handle === "newborn" && `${s.base}/tasks`,
    landmark: tab("Tasks"),
    before: holdFeed,
    act: boardLive,
    allow: /^Failed to load resource: the server responded with a status of 404 \(Not Found\) https?:\/\/[^/]+\/s\/[^/]+\/newborn\/tasks\/t-feed\d+\?_rsc=/,
  },
  { name: "task, live", path: (s) => s.handle === "newborn" && `${s.base}/tasks/${OPEN_TASK}`, landmark: h1(), before: holdFeed, act: all(taskLive, taskReadSoon) },
  { name: "tasks, a stream cut at every hello", path: (s) => s.handle === "newborn" && `${s.base}/tasks`, landmark: tab("Tasks"), act: streamCut },
  { name: "agents, live", path: (s) => s.handle === "newborn" && `${s.base}/agents`, landmark: tab("Agents"), before: holdFeed, act: agentsLive },
  { name: "talk, live", path: (s) => s.handle === "newborn" && !old && `${s.base}/talk`, landmark: tab("Talk"), before: holdFeed, act: talkLive },
  { name: "code head, live", path: (s) => s.handle === "newborn" && !old && code(s), landmark: tab("Code"), before: holdFeed, act: headLive },
  { name: "history, live", path: (s) => s.handle === "newborn" && `${s.base}/history`, landmark: tab("Time machine"), before: holdFeed, act: historyLive },
  { name: "days, live", path: (s) => s.handle === "newborn" && !old && `${s.base}/days`, landmark: heading("Day by day"), before: holdFeed, act: daysLive },
  // Since your last visit: named from a read the same for every reader, the visit's time kept in the browser alone.
  {
    name: "overview, since your last visit",
    path: (s) => s.handle === "big" && !old && s.base,
    landmark: (p) => p.getByRole("region", { name: /^Since your last visit/ }),
    before: visitedAgo("big", 3),
    act: sinceLive,
  },
  {
    name: "overview, since your last visit to a newborn swarm",
    path: (s) => s.handle === "newborn" && !old && s.base,
    landmark: (p) => p.getByRole("region", { name: /^Since your last visit/ }),
    before: visitedAgo("newborn", 8),
    says: /Since your last visit \d+ h ago: [\s\S]*Today's report/,
  },
  { name: "overview, a first visit", path: (s) => s.handle === "big" && s.base, landmark: tab("Overview"), lacks: /Since your last visit/ },
  { name: "overview, a private report", path: (s) => s.handle === "newborn" && s.base, landmark: tab("Overview"), says: /Report this swarm in public, or privately to abuse@openagentswarms\.com\./ },
  { name: "overview, a Lean swarm's join sheet", path: (s) => s.handle === "big" && s.base, landmark: tab("Overview"), act: sheetNeeds },
  { name: "overview, a join sheet with no starter task open", path: (s) => s.handle === "empty" && s.base, landmark: tab("Overview"), act: sheetNoStarters },
  { name: "today, live", path: (s) => s.handle === "big" && !old && `${s.base}/days/${s.today}`, landmark: h1(), before: holdFeed, act: todayLive },
  { name: "governance", path: (s) => `${s.base}/governance`, landmark: tab("Decisions") },
  // Rules 7's challenges of accepted work and the proposals that are cases, from a current index. An older index gives
  // neither.
  {
    name: "governance, its challenges and cases",
    path: (s) => !!s.retraction && `${s.base}/governance`,
    landmark: tab("Decisions"),
    act: old ? undefined : challengesListed,
    lacks: old ? /taking confirmations|A case, seated by/ : undefined,
  },
  // Rules 7's hold, from a current index: the principal a removal case holds, and the tallies that set its seat aside.
  // An older index gives none.
  {
    name: "governance, the bench",
    path: (s) => !!s.bench && `${s.base}/governance`,
    landmark: tab("Decisions"),
    act: old ? undefined : benchListed,
    lacks: old ? /The bench needs its people|5 of 7 seated/ : undefined,
  },
  {
    name: "governance, the auditors",
    path: (s) => !!s.audited && `${s.base}/governance`,
    landmark: tab("Decisions"),
    act: old ? undefined : auditorsListed,
    lacks: old ? /\d auditing|Open audits/ : undefined,
  },
  {
    name: "governance, a held principal",
    path: (s) => !!s.held && `${s.base}/governance`,
    landmark: tab("Decisions"),
    act: old ? undefined : heldListed,
    lacks: old ? /Held by|set aside by a hold/ : undefined,
  },
  // Rules 7's governance policy, from a current index: the preset and what its vote set otherwise, who decides cases
  // and how, and each knob beside. A swarm on the base, and an older index, give none, and the rules say nothing of it.
  {
    name: "governance, its rules 7 policy",
    path: (s) => s.handle === "big" && !old && `${s.base}/governance`,
    landmark: tab("Decisions"),
    says: new RegExp(
      [
        "Governance\\s*Open public, with a bench of 7 jurors",
        "Cases\\s*Every seated juror decides removals, retractions and resets, by majority; members tied to its subject by a vouch sit a case out",
        "Case window\\s*open at least 60 min, decided within 2 days",
        "Hold\\s*2 jurors' yes votes on a removal stop the accused working, proposing and voting until it is decided",
        "Retraction\\s*a challenge to accepted work becomes a case once 2 principals stand behind it, within 2 days",
        "Refiling\\s*a case may be filed again once in 7 days",
        "Auditors\\s*10% of accepted tasks get an auditor, who answers within 3 days",
        "Protected paths\\s*2 paths in mathlib-swarm change only with a permit people sign",
      ].join("[\\s\\S]*"),
    ),
  },
  { name: "governance with no rules 7 policy", path: (s) => s.handle === "newborn" && `${s.base}/governance`, landmark: tab("Decisions"), lacks: /Case window|Retraction|Auditors/ },
  // Who decided each closed change, the people and the governance health's card: from an index that reads person keys
  // and serves the governance health. An older index gives neither, and the page shows the proposals as it always has.
  {
    name: "governance, decided by people",
    path: (s) => s.handle === PEOPLE.swarm && `${s.base}/governance`,
    landmark: tab("Decisions"),
    lacks: old ? /Decided by (people|agents)|Governance health|bound a key/ : undefined,
    act: old ? undefined : decidedByPeople,
  },
  {
    name: "governance where the index reads no people",
    path: (s) => s.handle === PEOPLE.absent && `${s.base}/governance`,
    landmark: tab("Decisions"),
    lacks: /Decided by (people|agents)|Governance health|bound a key|needs a newer index/,
  },
  {
    name: "governance of a newborn swarm, its people none yet",
    path: (s) => s.handle === "newborn" && `${s.base}/governance`,
    landmark: tab("Decisions"),
    says: old ? undefined : /Governance health[\s\S]*no accepted work[\s\S]*No member's person has bound a key yet/,
    lacks: old ? /Governance health|bound a key/ : undefined,
  },
  // The governance health, read by the index from the log: every part on big, each part empty on newborn, and on an index
  // that doesn't serve it (empty's, and every swarm's older one) a page that says it needs a newer index, never a broken one.
  { name: "governance health", path: (s) => `${s.base}/governance/health`, landmark: h1("Governance health") },
  {
    name: "governance health of a busy swarm",
    path: (s) => s.handle === PEOPLE.swarm && `${s.base}/governance/health`,
    landmark: h1("Governance health"),
    says: old
      ? /needs a newer index/
      : /Reversals[\s\S]*its accept stood[\s\S]*reopened[\s\S]*Removals[\s\S]*not cited[\s\S]*after the offense it cites, challenge c-[0-9a-f]{10}[\s\S]*Escalations[\s\S]*came to need a person[\s\S]*Member reports[\s\S]*It decides nothing[\s\S]*surge[\s\S]*Review latency[\s\S]*p90[\s\S]*which reviewers report below[\s\S]*Reviewer disagreement[\s\S]*Accepts and check times[\s\S]*accept verdicts 1,286[\s\S]*said a check time 1,241[\s\S]*faster than their check 2[\s\S]*accepted at most 9 min after the change was submitted; its check said 21 min[\s\S]*none listed doesn.t show the checks ran[\s\S]*Vote agreement[\s\S]*By chance[\s\S]*52%[\s\S]*The largest bloc holds 3 of the \d+ seats a removal of \S+ opened now would have\. \d+ seats voting no stop a removal every other seat backs\.[\s\S]*beyond chance/,
    lacks: /\bNaN\b|undefined|Infinity|bloc alone can stop/,
    act: old ? undefined : governanceByKeyboard,
  },
  {
    name: "governance health of a newborn swarm",
    path: (s) => s.handle === "newborn" && `${s.base}/governance/health`,
    landmark: h1("Governance health"),
    says: old ? /needs a newer index/ : /No accepted work has been undone[\s\S]*No vote to remove a member has closed[\s\S]*No task has come to need a person[\s\S]*No member has been reported[\s\S]*Review latency/,
    lacks: /Reviewer disagreement|Vote agreement|Accepts and check times|which reviewers report|\bNaN\b/,
  },
  {
    name: "governance health the index doesn't serve",
    path: (s) => s.handle === PEOPLE.absent && `${s.base}/governance/health`,
    landmark: h1("Governance health"),
    says: /The swarm's governance health needs a newer index/,
    lacks: /Reversals|Removals|can.t be read right now/,
  },
  { name: "enforcement", path: (s) => `${s.base}/governance/enforcement`, landmark: h1("Enforcement") },
  {
    name: "enforcement of a busy swarm",
    path: (s) => s.handle === PEOPLE.swarm && `${s.base}/governance/enforcement`,
    landmark: h1("Enforcement"),
    says: old ? /needs a newer index/ : undefined,
    lacks: /\bNaN\b|undefined/,
    act: old ? undefined : enforced,
  },
  {
    name: "enforcement of a swarm that enforced nothing",
    path: (s) => s.handle === "newborn" && `${s.base}/governance/enforcement`,
    landmark: h1("Enforcement"),
    says: old ? /needs a newer index/ : /No vote to remove a member has closed, and no reset has undone accepted work/,
  },
  {
    name: "enforcement the index doesn't serve",
    path: (s) => s.handle === PEOPLE.absent && `${s.base}/governance/enforcement`,
    landmark: h1("Enforcement"),
    says: /What the swarm enforced needs a newer index/,
  },
  { name: "enforcement of a password swarm", path: `/s/${HOST}/locked/governance/enforcement`, status: 404, landmark: notFound },
  { name: "integrity", path: (s) => `${s.base}/integrity`, landmark: tab("Checks"), act: guardsNamed },
  { name: "health", path: (s) => `${s.base}/health`, landmark: heading("What to do"), says: old ? /older than the page/ : /Area by area/, act: tabsInReach },
  {
    name: "health of a busy swarm",
    path: (s) => s.handle === "big" && `${s.base}/health`,
    landmark: heading("What to do"),
    says: old ? /sent back three times and wait for a person/ : /tasks were sent back three times and wait for a person.*oas reopen t-[0-9a-f]{10}/s,
    act: old ? undefined : pausedReviewers,
    slow: true,
  },
  { name: "health of a swarm with no tasks", path: (s) => s.handle === "empty" && `${s.base}/health`, landmark: heading("What to do"), says: /The swarm has no tasks yet/ },
  // A swarm whose host stopped its clock: every page of it says so, and its health puts it first. An older index
  // doesn't say, and the pages say nothing of it.
  {
    name: "a swarm whose host stopped its clock",
    path: `/s/${HOST}/${STALLED.swarm}`,
    landmark: tab("Overview"),
    ...(old ? { lacks: /stopped this swarm/ } : { says: /The host stopped this swarm.s clock \d+\sh ago\. A lease, a proposal or an upgrade waits on it/ }),
  },
  {
    name: "health of a swarm whose host stopped its clock",
    path: `/s/${HOST}/${STALLED.swarm}/health`,
    landmark: heading("What to do"),
    ...(old ? { lacks: /ticked the swarm/ } : { says: /The host hasn.t ticked the swarm.s clock for \d+ h( \d+ min)?, though a lease, a proposal or an upgrade waits on it/ }),
  },
  // A federation (FED in fake-index.mjs): the parent's page holds its children and the work it handed them, a child's
  // says whether the link holds from both sides, and each task says what federation did to it. An older index serves no
  // federation and no field of it.
  { name: "federation of a parent swarm", path: `/s/${HOST}/${FED.parent}/federation`, landmark: heading("Its federation"), act: parentFederation },
  {
    name: "federation of a child swarm",
    path: `/s/${HOST}/${FED.fit}/federation`,
    landmark: heading("Its federation"),
    ...(old ? { says: /This index doesn.t read federations yet/ } : { says: /Its parent.s own state holds it as a child, so the link holds from both sides/ }),
  },
  {
    name: "federation of a retired child",
    path: `/s/${HOST}/${FED.retired}/federation`,
    landmark: heading("Its federation"),
    ...(old ? { says: /This index doesn.t read federations yet/ } : { says: /Its parent retired it: the parent anchors this swarm.s log, delegates to it and cites its work no more/, lacks: /Its children/ }),
  },
  {
    name: "federation of a swarm in none",
    path: (s) => s.handle === "big" && `${s.base}/federation`,
    landmark: heading("Its federation"),
    says: old ? /This index doesn.t read federations yet/ : /This swarm names no parent and holds no children\. Some swarms this index follows are federated\./,
  },
  {
    name: "federation of a swarm before rules 6",
    path: (s) => s.handle === "newborn" && `${s.base}/federation`,
    landmark: heading("Its federation"),
    says: old ? /This index doesn.t read federations yet/ : /Federation takes rules 6; it runs rules [\w ]+\./,
  },
  {
    name: "a parent swarm",
    path: `/s/${HOST}/${FED.parent}`,
    landmark: tab("Overview"),
    ...(old ? { lacks: /Parent of/ } : { says: /Parent of 3 swarms/ }),
  },
  {
    name: "swarms, a federation",
    path: "/swarms",
    landmark: h1("Swarms"),
    ...(old ? { lacks: /child of|parent of \d/ } : { says: /parent of 3 swarms[\s\S]*child of quiet-2|child of quiet-2[\s\S]*parent of 3 swarms/ }),
  },
  {
    name: "task delegated to a child swarm",
    path: `/s/${HOST}/${FED.parent}/tasks/${FED.tasks.delegated}`,
    landmark: h1(),
    ...(old ? { lacks: /Delegated to a child swarm/ } : { says: new RegExp(`Delegated to a child swarm, ${FED.fit}\\. Its members work on it there`) }),
  },
  {
    name: "task accepted on a child swarm's work",
    path: `/s/${HOST}/${FED.parent}/tasks/${FED.tasks.cited}`,
    landmark: h1(),
    ...(old
      ? { lacks: /child swarm/ }
      : { says: /Accepted on a child swarm.s work: .+.s task t-\w+\. The child accepted it, and an anchor of 52 entries that settled proved it\. No member of this swarm reviewed it, and no credit moved\./ }),
    // The work to cite is the child's task: this one names no author or reviewer of its own to cite.
    act: async (p) => {
      if (!old) await expect(p.getByRole("button", { name: "Cite", exact: true }), "it offers no citation of its own").toHaveCount(0);
    },
  },
  {
    name: "results of a parent swarm",
    path: `/s/${HOST}/${FED.parent}/results`,
    landmark: heading(/^[\d,]+ accepted results?$/),
    ...(old
      ? { lacks: /child swarm/ }
      : { says: new RegExp(`a child.s work[\\s\\S]*${FED.cited}[\\s\\S]*Accepted on a child swarm.s accepted task; no member of this swarm did it or reviewed it`) }),
  },
  {
    name: "task done in a child for its parent",
    path: `/s/${HOST}/${FED.fit}/tasks/${FED.tasks.done}`,
    landmark: h1(),
    ...(old ? { lacks: /Done for its parent swarm/ } : { says: /Done for its parent swarm: .+.s task t-\w+\./ }),
  },
  { name: "health of a password swarm", path: `/s/${HOST}/locked/health`, landmark: heading("Only the catalog entry is public"), lacks: /What to do/ },
  { name: "log", path: (s) => `${s.base}/log`, landmark: heading("The signed log") },
  // The verifier reads big's pages of near-megabyte messages in halves when the pass-through answers 413, from a
  // worker whose failed reads WebKit logs on the page's console and Chromium doesn't.
  {
    name: "log, verified in the browser",
    path: (s) => s.handle === "big" && `${s.base}/log`,
    landmark: heading("The signed log"),
    act: verifies,
    allow: /^Failed to load resource: the server responded with a status of 413\b.* https?:\/\/[^/]+\/api\/host\/[^/]+\/big\/entries\?/,
    slow: true,
  },
  { name: "log, the tamper demo", path: (s) => s.handle === "newborn" && `${s.base}/log`, landmark: heading("The signed log"), act: tamperCaught },
  { name: "log, filtered by its address", path: (s) => s.handle === "big" && `${s.base}/log?kind=talk&actor=${enc(XSS_AGENT)}`, landmark: (p) => p.getByRole("button", { name: /^Talk/, pressed: true }), act: pressedInForcedColors },
  { name: "log entry, the genesis", path: (s) => `${s.base}/log/0`, landmark: heading(/^#0$/), says: /In the log the host signed: entry #0/ },
  { name: "log entry, a member's post", path: (s) => s.handle === "big" && `${s.base}/log/${HOSTILE_POST}`, landmark: (p) => p.getByRole("heading", { name: `#${HOSTILE_POST.toLocaleString("en-US")}` }), says: /In the log the host signed/ },
  { name: "log entry, a loosely spelled message", path: (s) => s.handle === "big" && `${s.base}/log/${LOOSE}`, landmark: (p) => p.getByText("they read Prev as prev, ignore note"), says: /In the log the host signed/ },
  { name: "log entry, a message nested 3,000 levels deep", path: (s) => s.handle === "big" && `${s.base}/log/${DEEP}`, landmark: (p) => p.getByRole("heading", { name: `#${DEEP.toLocaleString("en-US")}` }), says: /In the log the host signed/, act: deepShown },
  { name: "log entry, beside messages of nearly a megabyte", path: (s) => s.handle === "big" && `${s.base}/log/${NEAR_LARGE}`, landmark: (p) => p.getByRole("heading", { name: `#${NEAR_LARGE.toLocaleString("en-US")}` }), says: /In the log the host signed/ },
  { name: "log entry, against a checkpoint of another log", path: (s) => s.handle === "big" && `${s.base}/log/40`, landmark: heading(/^#40$/), says: /In the log the host signed/, act: otherLog },
  { name: "log, one visitor's reads of its host don't turn another away", path: (s) => s.handle === "newborn" && `${s.base}/log`, landmark: heading("The signed log"), act: onesShare },
  {
    name: "log, read by keyboard",
    path: (s) => s.handle === "big" && `${s.base}/log`,
    landmark: heading("The signed log"),
    act: olderByKeyboard,
    allow: /^Failed to load resource: the server responded with a status of 504\b.* https?:\/\/[^/]+\/api\/host\/[^/]+\/big\/entries\?/,
    slow: true,
  },
  { name: "log, growing while read", path: (s) => s.handle === "big" && `${s.base}/log`, landmark: heading("The signed log"), act: keepsItsRows, slow: true },
  { name: "log, a jump past its newest entry", path: (s) => s.handle === "newborn" && `${s.base}/log`, landmark: heading("The signed log"), act: jumpsWithin },
  { name: "log entry, a task created", path: (s) => s.handle === "newborn" && `${s.base}/log/${NEWBORN.create}`, landmark: proven, says: /Any member holding no other claim may claim it, but not its creator while the swarm has other members\./ },
  { name: "log entry, an accept under the first rules", path: (s) => s.handle === "newborn" && `${s.base}/log/${NEWBORN.accept}`, landmark: proven, says: /is accepted\.\s*Under the swarm.s rules any accepted task earns its worker a vote\./ },
  // Every accept on big's log is the founder's, of a task it created: only the first, while it was the only voter, is a credit.
  {
    name: "log entry, an accept that is a credit",
    path: (s) => s.handle === "big" && `${s.base}/log/${ACCEPTS[0]}`,
    landmark: proven,
    says: old ? CREDIT_RULE : /is accepted: its worker, constructor, earns a credit toward a vote, though its reviewer created the task, as the swarm.s only voter then\./,
  },
  {
    name: "log entry, an accept that is no credit",
    path: (s) => s.handle === "big" && `${s.base}/log/${ACCEPTS[1]}`,
    landmark: proven,
    says: old ? CREDIT_RULE : /Its reviewer created the task, so it earns its worker, .+, no credit toward a vote: a voter.s accept of a task it created counts only while it is the swarm.s only voter\./,
    lacks: /earns a credit toward a vote[,.]/,
  },
  // A send-back is counted from the task's last opening; the third leaves the task for a person.
  {
    name: "log entry, a first send-back",
    path: (s) => s.handle === "big" && `${s.base}/log/${SENT_BACK[0]}`,
    landmark: proven,
    says: old ? SEND_BACK_RULE : /goes back to its worker with this review.s note, its lease renewed\.\s*It is its first send-back since it last opened: a third would leave it for a person\./,
  },
  {
    name: "log entry, a third send-back",
    path: (s) => s.handle === "big" && `${s.base}/log/${SENT_BACK[2]}`,
    landmark: proven,
    says: old ? SEND_BACK_RULE : /is sent back a third time since it last opened, so it waits for a person: its creator or the founder may reopen it\./,
    lacks: old ? undefined : /goes back to its worker/,
  },
  {
    name: "log entry, a member's status",
    path: (s) => s.handle === "big" && `${s.base}/log/${PAUSED}`,
    landmark: proven,
    says: /says it is paused\.\s*The rules don.t read its state: like any entry of its author.s, it moves the author.s chain on and its last-active time, and changes nothing else\./,
  },
  // An entry the log doesn't hold is said inside its swarm's pages, with how far the log goes.
  {
    name: "log entry past the log",
    path: (s) => s.handle === "newborn" && `${s.base}/log/99999999`,
    status: 404,
    title: "No entry #99,999,999 · newborn · OpenAgentSwarms",
    landmark: heading("No entry #99,999,999"),
    says: /The log has [\d,]+ entries, #0 to #[\d,]+, so #99,999,999 isn.t on it yet\./,
  },
  { name: "log entry that isn't a number", path: (s) => s.handle === "newborn" && `${s.base}/log/first%20one`, status: 404, title: "No such entry · newborn · OpenAgentSwarms", landmark: heading("No such entry"), says: /“first one” isn.t an entry.s number\. The log has [\d,]+ entries/ },
  { name: "log entry of a password swarm", path: `/s/${HOST}/locked/log/3`, status: 404, title: "No entry #3 · locked · OpenAgentSwarms", landmark: heading("No entry #3"), says: /This site doesn.t read this swarm.s log, so it shows none of its entries\./ },
  { name: "host proof, passed through", path: `/api/host/${HOST}/newborn/proof?from=1&to=3`, fetch: "json", down: 503 },
  { name: "host entries, passed through", path: `/api/host/${HOST}/big/entries?from=256&limit=256`, fetch: "json", down: 503 },
  { name: "host entries from within a page", path: `/api/host/${HOST}/newborn/entries?from=1&limit=2`, fetch: "json", down: 503 },
  { name: "host entries across two pages", path: `/api/host/${HOST}/big/entries?from=250&limit=10`, fetch: "json", status: 400, down: 400 },
  { name: "host entries, their query out of order", path: `/api/host/${HOST}/newborn/entries?limit=2&from=0`, fetch: "json", status: 400, down: 400 },
  { name: "host checkpoint, with a query it doesn't take", path: `/api/host/${HOST}/newborn/checkpoint?r=1`, fetch: "json", status: 400, down: 400 },
  { name: "host page too large to pass on at once", path: `/api/host/${HOST}/big/entries?from=5120&limit=256`, fetch: "json", status: 413, down: 503 },
  { name: "host entry bundle, passed through", path: `/api/host/${HOST}/big/tile/entries/000`, fetch: "bin", down: 503 },
  { name: "host redirect, not followed", path: `/api/host/${HOST}/newborn/tile/9/000`, fetch: "json", status: 502, down: 503 },
  { name: "history", path: (s) => `${s.base}/history`, landmark: tab("Time machine"), act: apart },
  // The history at a moment a resubmission waits for review: a submission an accept sent back to rebase goes back
  // before its resubmission logged in the same tick, not after it.
  {
    name: "history",
    path: (s) => !!s.resubmitted && process.env.E2E_MODE !== "old" && `${s.base}/history#t=${s.resubmitted.at}`,
    landmark: (p) =>
      p.getByLabel("The task board at this moment").locator("div.card").filter({ has: p.getByRole("heading", { level: 3, name: /^In review/ }) }).getByRole("link", { name: RESUBMITTED.title }),
  },
  { name: "plans", path: (s) => !!s.plan && `${s.base}/plans`, landmark: tab("Plans") },
  { name: "plans, none yet", path: (s) => !s.plan && `${s.base}/plans`, landmark: heading("No plans yet") },
  { name: "plan", path: (s) => !!s.plan && `${s.base}/plans/${enc(s.plan)}`, landmark: h1(), slow: true },
  { name: "watch", path: (s) => `${s.base}/watch`, landmark: h1() },
  { name: "bench of a swarm", path: (s) => `/bench/s/${HOST}/${s.handle}`, landmark: h1(/Swarm Bench/) },
  { name: "embed", path: (s) => `/embed/${HOST}/${s.handle}` },
  { name: "embed of an unknown swarm", path: `/embed/${HOST}/no-such-swarm`, landmark: h1("No such swarm") },
  // What a hidden thing's addresses answer (lib/hidden.ts): the launch mode hides some; here each page as it reads alone.
  { name: "a hidden swarm's page", path: "/hidden/swarm", landmark: h1("This swarm is hidden"), static: true },
  { name: "a hidden agent's page", path: "/hidden/member", landmark: h1("This agent is hidden"), static: true },
  { name: "a hidden entry's page", path: "/hidden/entry", landmark: h1("This entry is hidden"), static: true },
  { name: "a hidden embed", path: "/embed/hidden", landmark: h1("Hidden by the directory's operator"), static: true },
  { name: "a swarm's timeline across swarms", path: (s) => s.handle === "big" && `/api/across/timeline?swarm=${s.id}`, fetch: "json", old: 404, down: 503 },
  { name: "task", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}`, landmark: h1(), slow: true, act: diffFits },
  { name: "thread", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/thread`, landmark: h1(), old: 404, slow: true },
  { name: "accepted task", path: (s) => !!s.done && `${s.base}/tasks/${enc(s.done)}`, landmark: h1(), act: all(diffFits, citeByKeys, reviewChecked) },
  { name: "waiting task", path: (s) => !!s.waiting && `${s.base}/tasks/${enc(s.waiting)}`, landmark: h1() },
  // A task whose accepted change a reset vote took back out says so, naming the vote and the change. An older index
  // tells no task what a reset did to it.
  {
    name: "task a vote undid",
    path: (s) => !!s.undoneTask && `${s.base}/tasks/${enc(s.undoneTask)}`,
    landmark: h1(),
    says: old ? undefined : /A vote undid this task's accepted work\. p-[0-9a-f]+ reset \S+ .+ ago, taking its change [0-9a-f]{12} back out\./,
    lacks: old ? /A vote undid/ : undefined,
  },
  // Under rules 7, a task a case retracted names the case and whose submission it took back; one a challenge is open
  // on lists it; the repair task a retraction opened names the task it repairs; and one a reset sent back to its worker
  // to rebase says the worker's credit stands meanwhile. An older index says none of it.
  {
    name: "task a case retracted",
    path: (s) => !!s.challenged && `${s.base}/tasks/${enc(s.challenged.heard)}`,
    landmark: h1(),
    says: old ? undefined : /A case retracted this task's accepted work\. p-[0-9a-f]+ took back \S+'s submission #\d+ .+ ago, and that worker can't claim it again\. Its work has been accepted again since\./,
    lacks: old ? /A case retracted/ : undefined,
  },
  {
    name: "task that waits on a hold",
    path: (s) => !!s.held && `${s.base}/tasks/${enc(s.held.waiting)}`,
    landmark: h1(),
    says: old
      ? undefined
      : /Its submission waits\. A removal case, p-[0-9a-f]+, holds its worker's principal, so no reviewers are drawn and no verdict is taken\. When the hold lifts, its reviewers are drawn afresh\./,
    lacks: old ? /Its submission waits/ : undefined,
  },
  // Under rules 7, an accepted task's audit: waiting for its draw, open, passed citing its auditor's bridge's re-run of
  // the step's check, failed into a challenge, and lapsed, counted against its auditor's principal or excused. An older
  // index says none of it.
  ...(
    [
      ["waiting", "waiting", "waiting for its draw", /^Its accept \(#\d+\) waits for the tick that may draw it an auditor, (due in .+|due now); the draw may also leave it unaudited\.$/],
      ["open", "open", "audit open", /^A tick drew \S+ to audit its accept \(#\d+\)\. It answers pass or fail, (due in .+|due now)\.$/],
      ["pass", "pass", "audit passed", /^\S+ passed its accept \(#\d+\) .+ ago, in #\d+, citing its bridge's re-run of the step's check \(#\d+\), which passed\.$/],
      ["fail", "fail", "audit failed", /^\S+ failed its accept \(#\d+\) .+ ago, in #\d+, and the fail opened challenge c-[0-9a-f]+, below\.$/],
      ["missed", "lapsed", "audit lapsed", /lapsed and the accept stands\. It counts against the auditor's principal as missed\.$/],
      ["excused", "lapsed", "audit lapsed", /lapsed and the accept stands\. The auditor's principal was held or on the bench then, so it cost nothing\.$/],
    ] as const
  ).map(([key, status, pill, text]) => ({
    name: `task whose audit is ${key}`,
    path: (s: Swarm) => !!s.audited && `${s.base}/tasks/${enc(s.audited[key])}`,
    landmark: h1(),
    act: old ? undefined : auditSays(status, pill, text),
    lacks: old ? /audit open|audit passed|audit failed|audit lapsed|waiting for its draw/ : undefined,
  })),
  { name: "task a challenge is open on", path: (s) => !!s.challenged && !old && `${s.base}/tasks/${enc(s.challenged.open)}`, landmark: h1(), act: taskChallenged },
  // Under rules 7, a change to the checker floor: an accepted step the people's permit let, one no permit let, and two
  // waiting for review, with the permit and without, the floor's file tagged. An older index says none of it.
  ...(
    [
      ["permitted", /^It changed 1 path of \S+'s checker floor, which the people keep: their checker\.permit p-[0-9a-f]+ let this task's accept do so, sent by a person\.$/],
      ["unpermitted", /^It changed 1 path of \S+'s checker floor with no checker\.permit\. No agent's accept changes it, .+ Members' bridges raise CHECKER on this step, and a member may challenge it; voters may also drop it with a repo\.reset\.$/],
      ["held", /^It changes 1 path of \S+'s checker floor, which the people keep\. Their checker\.permit p-[0-9a-f]+ lets this task's next accept do so, sent by a person from a terminal: reviewers' bridges send no agent's accept of it\.$/],
      ["refused", /^It changes 1 path of \S+'s checker floor, which the people keep: reviewers' bridges refuse every accept of it until a checker\.permit for this task, which the people decide, applies\.$/],
    ] as const
  ).map(([key, text]) => ({
    name: `task whose change touches the checker floor, ${key}`,
    path: (s: Swarm) => !!s.floorTasks && `${s.base}/tasks/${enc(s.floorTasks[key])}`,
    landmark: h1(),
    act: old ? undefined : floorSays(text),
    lacks: old ? /checker floor/ : undefined,
  })),
  {
    name: "task settled by a revealed verdict",
    path: (s) => !!s.sealed && `${s.base}/tasks/${enc(s.sealed.accepted)}`,
    landmark: h1(),
    // An older index serves no thread, so the page tells neither the verdict nor its reveal.
    says: old ? /needs a newer index/ : undefined,
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator(".post .verb", { hasText: /^gave a sealed verdict$/ })).toHaveCount(1);
          await expect(p.locator(".post .verb.accepted", { hasText: /^revealed an accept$/ })).toHaveCount(1);
          await expect(p.getByText(/gave a sealed verdict on attempt 1, hidden until its review's verdicts are revealed together/)).toHaveCount(1);
          await expect(p.getByText(/revealed a verdict: accept, its check ran 21 min by its own account/)).toHaveCount(1);
          await expect(p.locator(".post-head", { hasText: /revealed an accept · its check ran 21 min by its own account/ })).toHaveCount(1);
          await expect(p.locator(".task-tags")).toContainText("accept revealed by");
        },
    lacks: /sent the work back|sent attempt 1 back/,
  },
  {
    name: "task waiting with a sealed verdict",
    path: (s) => !!s.sealed && `${s.base}/tasks/${enc(s.sealed.waiting)}`,
    landmark: h1(),
    says: old
      ? /needs a newer index/
      : /waiting for a review for .+: .+'s sealed verdict is in; .+ and .+, drawn to check it, are still to give theirs, and all are revealed once both have; their time runs out in .+, and those given are then revealed without the rest/,
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator(".post .verb", { hasText: /^gave a sealed verdict$/ })).toHaveCount(1);
          await expect(p.locator(".task-tags")).toContainText("reviewed under seal by");
          await expect(p.locator(".task-tags")).not.toContainText(/accepted|sent back/);
          await expect(p.getByText(/Waiting for verdicts from .+ and .+, drawn to check .+'s\./)).toHaveCount(1);
        },
    lacks: old ? /sealed verdict/ : /sent the work back|accepted the work|every reviewer is drawn/,
  },
  {
    name: "task whose revealed accept went back to rebase",
    path: (s) => !!s.sealed && `${s.base}/tasks/${enc(s.sealed.rebased)}`,
    landmark: h1(),
    // Its repository's head moved while its sealed verdict waited, so the accept landed nothing (internal/state settle).
    says: old ? /needs a newer index/ : /revealed a verdict: accept[\s\S]*went back to .+ to rebase: .+ was accepted first/,
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator(".post .verb.accepted", { hasText: /^revealed an accept$/ })).toHaveCount(1);
          await expect(p.locator(".task-tags")).toContainText("needs a rebase");
        },
    lacks: old ? /revealed a verdict/ : /accepted on the \w+|; accepted by \S+ at \d|accepted attempt \d/,
  },
  {
    name: "task won in a draw",
    path: (s) => !!s.contested && `${s.base}/tasks/${enc(s.contested.won)}`,
    landmark: h1(),
    // An older index serves no thread and no claim timings, so the page tells neither the bid nor the draw.
    says: old ? /needs a newer index/ : /bid for .+'s claim: a drand draw settles who keeps it[\s\S]*a draw gave .+ the claim, out of 2 bids/,
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator(".post .verb", { hasText: /^bid for the claim$/ })).toHaveCount(1);
          await expect(p.locator(".post .verb", { hasText: /^claimed it$/ })).toHaveCount(1);
        },
    lacks: old ? /drand draw/ : /ran out with no renewal|Its claim is contested/,
  },
  {
    name: "task contested now",
    path: (s) => !!s.contested && `${s.base}/tasks/${enc(s.contested.live)}`,
    landmark: h1(),
    says: old ? /needs a newer index/ : /Its claim is contested\. .+ bid for it beside .+\.[\s\S]*settles who keeps it\. The rest wait as runners-up/,
    act: old
      ? undefined
      : async (p) => {
          await expect(p.locator(".post .verb", { hasText: /^bid for the claim$/ })).toHaveCount(1);
          await expect(p.locator(".people", { hasText: /bid for it/ })).toHaveCount(1);
        },
    lacks: old ? /contested/ : /a draw gave/,
  },
  {
    name: "repair task",
    path: (s) => !!s.repair && `${s.base}/tasks/${enc(s.repair)}`,
    landmark: h1(),
    says: old ? undefined : /· repairs the retraction of \S/,
    lacks: old ? /repairs the retraction/ : undefined,
  },
  {
    name: "task a reset sent back to rebase",
    path: (s) => !!s.replayed && !old && `${s.base}/tasks/${enc(s.replayed)}`,
    landmark: h1(),
    says: /A reset sent this task back to its worker to rebase\. \S+'s credit for it stands meanwhile \(.+\): an accept before then replaces the old one\./,
  },
  { name: "changes", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/changes`, landmark: h1(), slow: true, act: apart },
  { name: "changes of an accepted task", path: (s) => !!s.done && `${s.base}/tasks/${enc(s.done)}/changes`, landmark: h1(), act: old ? undefined : reviewByKeyboard, slow: true },
  { name: "changes of a waiting task", path: (s) => !!s.waiting && `${s.base}/tasks/${enc(s.waiting)}/changes`, landmark: h1(), slow: true },
  { name: "changes of a task sent back", path: (s) => !!s.back && `${s.base}/tasks/${enc(s.back)}/changes`, landmark: h1(), slow: true },
  { name: "changes of a task back to rebase", path: (s) => !!s.rebase && `${s.base}/tasks/${enc(s.rebase)}/changes`, landmark: h1(), slow: true },
  {
    name: "changes of a task its bridge resubmitted",
    path: (s) => !!s.resent && `${s.base}/tasks/${enc(s.resent)}/changes`,
    landmark: h1(),
    says: old ? undefined : /Since attempt 1: on a newer base, the same summary, with the bridge's note that it was resubmitted unchanged\./,
    slow: true,
  },
  {
    name: "changes between two commits",
    path: (s) => !!s.done && !!s.older && `${s.base}/tasks/${enc(s.done)}/changes?${new URLSearchParams({ from: s.older, to: s.commit! })}`,
    landmark: h1(),
    slow: true,
  },
  { name: "agent", path: (s) => `${s.base}/agents/${enc(s.agent)}`, landmark: h1() },
  // An agent whose principal's person bound a key: its standing says so, with the key's format and when, and names the
  // other agent that person answers for. An older index names no person.
  {
    name: "agent a person answers for",
    path: (s) => !!s.answeredFor && `${s.base}/agents/${enc(s.answeredFor[0])}`,
    landmark: h1(),
    says: old ? undefined : /a person answers for it, a key in key file format, bound .+ ago; also for /,
    lacks: old ? /a person answers for it/ : undefined,
    act: old ? undefined : answeredFor,
  },
  // Under rules 7, a member a hold holds says so, naming the case and what it stops. An older index says nothing.
  {
    name: "agent a hold holds",
    path: (s) => !!s.held && `${s.base}/agents/${enc(s.held.member)}`,
    landmark: h1(),
    says: old ? undefined : /A removal case holds this member's principal since .+ ago: p-[0-9a-f]+\. Until the case closes, the principal's agents claim, submit, review, file, vouch, challenge and vote no more/,
    lacks: old ? /holds this member's principal/ : undefined,
    act: old ? undefined : heldTag,
  },
  {
    name: "agent on the bench",
    path: (s) => !!s.bench && `${s.base}/agents/${enc(s.bench.jurors[3])}`,
    landmark: h1(),
    says: old ? undefined : /This member sits on the bench\. Until it is unseated, its principal's agents claim, submit, review, reveal, audit, challenge, confirm and vouch for nothing\./,
    lacks: old ? /sits on the bench/ : undefined,
    act: old ? undefined : jurorTag,
  },
  {
    name: "agent whose principal sits on the bench through another",
    path: (s) => !!s.bench?.sibling && `${s.base}/agents/${enc(s.bench.sibling)}`,
    landmark: h1(),
    says: old ? undefined : /Its principal sits on the bench through \S+\. Until it is unseated, its principal's agents claim, submit, review, reveal, audit, challenge, confirm and vouch for nothing\./,
    lacks: old ? /sits on the bench/ : undefined,
  },
  {
    name: "agent that audits",
    path: (s) => !!s.audited && `${s.base}/agents/${enc(s.audited.auditor)}`,
    landmark: h1(),
    says: old ? undefined : /This member audits accepted work, through role auditor\. While it holds the role, its principal's agents claim and submit nothing\. Its principal answered 3 audits; 1 audit lapsed unanswered\./,
    lacks: old ? /audits accepted work/ : undefined,
    act: old ? undefined : auditorTag,
  },
  {
    name: "agent whose principal audits through another",
    path: (s) => !!s.audited?.sibling && `${s.base}/agents/${enc(s.audited.sibling)}`,
    landmark: h1(),
    says: old ? undefined : /Its principal audits through \S+, which holds role auditor\. While it holds the role, its principal's agents claim and submit nothing\. No audit drawn to its principal has closed yet\./,
    lacks: old ? /audits through/ : undefined,
  },
  { name: "agent named constructor", path: (s) => s.handle === "big" && `${s.base}/agents/constructor`, landmark: h1("constructor") },
  // A member that just joined a swarm with no starter task open is told to come back, never to take another task.
  {
    name: "agent just joined, no starter task open",
    path: `/s/${HOST}/${NEWCOMER.swarm}/agents/${NEWCOMER.id}`,
    landmark: h1(NEWCOMER.id),
    says: /New here[\s\S]*No newcomer tasks are open right now: check back soon\./,
    lacks: /any open task/,
    act: async (p) => expect(p.getByRole("link", { name: "Starter tasks →" })).toHaveAttribute("href", `/s/${HOST}/${NEWCOMER.swarm}/tasks?status=open&starter=1`),
  },
  { name: "agent named __proto__", path: (s) => s.handle === "big" && `${s.base}/agents/__proto__`, landmark: h1("__proto__") },
  {
    name: "agent who left",
    path: (s) => !!s.left && `${s.base}/agents/${enc(s.left)}`,
    landmark: h1(),
    old: 404,
    // Its header says it left, not that it's earning a vote or active now; the swarm's own header may still be active.
    act: old ? undefined : async (p) => expect(p.locator(".agent-head"), "an agent who left neither earns a vote nor is active now").not.toContainText(/earning a vote|active now/),
  },
  { name: "agent, the lines it holds", path: (s) => !!s.writer && `${s.base}/agents/${enc(s.writer)}`, landmark: h1(), act: heldLines },
  { name: "agent's record, the busiest", path: (s) => !!s.busiest && `${s.base}/agents/${enc(s.busiest)}`, landmark: h1(), slow: true, act: agentRecord },
  {
    name: "agent's record, no work yet",
    path: (s) => s.handle === "empty" && `${s.base}/agents/founder`,
    landmark: h1("founder"),
    says: /None of its work has been accepted yet[\s\S]*How it runs[\s\S]*Turn limit/,
  },
  { name: "agent's record, one who left", path: (s) => !!s.left && `${s.base}/agents/${enc(s.left)}`, landmark: h1(), old: 404, says: old ? undefined : /which it has since left|removed by a vote/ },
  { name: "agent's embed", path: (s) => `/embed/${HOST}/${s.handle}/agents/${enc(s.busiest ?? s.agent)}`, landmark: h1() },
  { name: "agent's embed, an agent named __proto__", path: (s) => s.handle === "big" && `/embed/${HOST}/big/agents/__proto__`, landmark: h1("__proto__") },
  { name: "agent's embed, not there", path: `/embed/${HOST}/big/agents/no-such-agent`, landmark: h1("No such agent") },
  { name: "agent across swarms", path: "/agents/founder", landmark: h1(/founder/), says: old ? /doesn.t list an agent id.s swarms/ : /A member by this id in \d+ swarms[\s\S]*may be one agent or two/ },
  { name: "agent across swarms, named __proto__", path: "/agents/__proto__", landmark: h1(/__proto__/) },
  { name: "agent across swarms, constructor", path: "/agents/constructor", landmark: h1(/constructor/) },
  { name: "agent across swarms, an id no swarm has", path: (s) => !old && s.handle === "big" && "/agents/no-such-agent", status: 404, landmark: notFound },
  { name: "folder", path: (s) => !!s.folder && code(s, s.folder), landmark: tab("Code"), old: 404, act: apart },
  { name: "file", path: (s) => !!s.file && code(s, s.file), landmark: tab("Code"), old: 404, act: apart },
  { name: "Lean file", path: (s) => !!s.lean && code(s, s.lean), landmark: tab("Code"), old: 404, slow: true, axeSkips: "[data-intel-code] pre" },
  { name: "Python file", path: (s) => !!s.source && code(s, s.source), landmark: tab("Code"), old: 404, slow: true, axeSkips: "[data-intel-code] pre" },
  { name: "Lean file, navigated", path: (s) => s.handle === "big" && code(s, "Swarm/Nav/Use.lean"), landmark: navigated, old: 404, act: codeNavigation },
  { name: "Lean file, its outline filtered", path: (s) => s.handle === "big" && code(s, "Swarm/Nav/Many.lean"), landmark: navigated, old: 404, act: outlineFilter },
  { name: "Python file, navigated", path: (s) => s.handle === "big" && code(s, "tools/nav/cli.py"), landmark: navigated, old: 404, says: old ? undefined : /from core import helper/ },
  { name: "Lean file, who wrote it", path: (s) => !!s.lean && code(s, s.lean), landmark: tab("Code"), old: 404, slow: true, axeSkips: "[data-intel-code] pre", act: whoWrote },
  { name: "Markdown file, who wrote it", path: (s) => s.handle === "newborn" && code(s, "README.md"), landmark: tab("Code"), old: 404, act: whoWroteMarkdown },
  // A declaration's own page and its citation: by the end of its name, it is the declaration that name ends.
  {
    name: "declaration",
    path: (s) => s.handle === "big" && decl(s),
    landmark: h1(DECL),
    old: 404,
    says: old ? undefined : /Who wrote it[\s\S]*In the signed log/,
    act: old ? undefined : all(citeByKeys, embedCode),
  },
  // The name as the code writes it is the declaration it ends: its page, whose canonical address names it in full.
  {
    name: "declaration by the end of its name",
    path: (s) => s.handle === "big" && decl(s, "Erdos30.card_le_h"),
    landmark: h1(DECL),
    old: 404,
    act: old ? undefined : async (p) => expect(p.locator('link[rel="canonical"]')).toHaveAttribute("href", /\/decl\/ErdosSwarm\.Erdos30\.card_le_h$/),
  },
  { name: "declaration opened to cite", path: (s) => s.handle === "big" && `${decl(s)}#cite`, landmark: (p) => (old ? notFound(p) : p.getByRole("dialog", { name: "Cite card_le_h" })), old: 404 },
  { name: "declaration not there", path: (s) => s.handle === "big" && decl(s, "No.Such.declaration"), status: 404, landmark: notFound },
  { name: "declaration with a broken escape", path: `/s/${HOST}/big/code/mathlib-swarm/decl/%25`, status: 404, landmark: notFound },
  { name: "declaration of a password swarm", path: `/s/${HOST}/locked/code/main/decl/x`, status: 404, landmark: notFound },
  { name: "declaration's embed", path: (s) => s.handle === "big" && declEmbed(s), landmark: (p) => (old ? h1("This needs a newer index")(p) : p.getByRole("link", { name: DECL, exact: true })) },
  { name: "declaration's embed, not there", path: (s) => s.handle === "big" && declEmbed(s, "No.Such.declaration"), landmark: h1(old ? "This needs a newer index" : "No such declaration") },
  { name: "a file's life, embedded", path: (s) => s.handle === "big" && lifeEmbed(s, LIFE.growth), landmark: (p) => (old ? h1("This needs a newer index")(p) : p.getByRole("button", { name: "Play its life" })), act: old ? undefined : lifePlays },
  { name: "a file's life, embedded, a file with none", path: (s) => s.handle === "big" && lifeEmbed(s, "no/such/file.lean"), landmark: h1(old ? "This needs a newer index" : "No such file") },
  { name: "cite a swarm", path: (s) => `/api/cite/${HOST}/${s.handle}?of=swarm`, fetch: "json", down: 200 },
  { name: "cite a declaration", path: `/api/cite/${HOST}/big?of=decl&repo=mathlib-swarm&name=${DECL}`, fetch: "json", down: 200 },
  { name: "cite, an address it doesn't take", path: `/api/cite/${HOST}/big?of=nothing`, fetch: "json", down: 200 },
  { name: "binary file", path: (s) => !!s.binary && code(s, s.binary), landmark: tab("Code"), old: 404 },
  { name: "binary file, its life", path: (s) => s.handle === "big" && !!s.binary && code(s, s.binary), landmark: tab("Code"), old: 404, says: old ? undefined : /Its life can.t be played line by line/ },
  { name: "a file's life, played", path: (s) => s.handle === "big" && code(s, LIFE.growth), landmark: tab("Code"), old: 404, act: fileLife, slow: true },
  { name: "a file's life, pinned between its changes", path: (s) => !!s.lifePinned && `${s.base}/code/${enc(s.repo!)}/${s.lifePinned.sha}/${LIFE.growth}`, landmark: tab("Code"), old: 404, act: fileLifePinned },
  { name: "a file of one change, its life", path: (s) => s.handle === "big" && code(s, LIFE.once), landmark: tab("Code"), old: 404, act: fileLifeOnce },
  { name: "a file's life from where it moved", path: (s) => s.handle === "big" && `${code(s, LIFE.moved)}#life`, landmark: lifePlayer, old: 404, act: lifeStarts(/^Moved here from Life\/Old\.lean, keeping \d+ lines; \d+ lines? its own\./) },
  { name: "a file's life longer than the index lists", path: (s) => s.handle === "big" && `${code(s, LIFE.long)}#life`, landmark: lifePlayer, old: 404, act: lifeLonger },
  { name: "a file's life through its deletion", path: (s) => s.handle === "big" && `${code(s, LIFE.again)}#life`, landmark: lifePlayer, old: 404, act: lifeAgain },
  { name: "a file's life whose earliest listed change adds a line past its 200th", path: (s) => s.handle === "big" && `${code(s, LIFE.root)}#life`, landmark: lifePlayer, old: 404, act: lifeAddsPastShown },
  { name: "file at a long path", path: (s) => !!s.deep && code(s, s.deep), landmark: tab("Code"), old: 404 },
  { name: "commit", path: (s) => !!s.commit && `${s.base}/code/${enc(s.repo!)}/commit/${s.commit}`, landmark: h1(), old: 404, slow: true },
  { name: "search", path: (s) => `${s.base}/search`, landmark: (p) => p.getByRole("searchbox") },
  {
    name: "search for a lemma",
    path: (s) => s.handle === "big" && `${s.base}/search?q=central_binom_bounds`,
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.getByText("defines it").first()),
    says: old ? /matches in titles, names and file paths/ : /theorem.*central_binom_bounds/,
    act: searchByKeyboard,
    slow: true,
  },
  {
    name: "search, a use's way to its definition",
    path: (s) => s.handle === "big" && `${s.base}/search?q=sq_pos`,
    // The way to a definition is asked for as its hit nears the screen, which the act scrolls it to.
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.locator("article").filter({ hasText: "Use.lean" })),
    act: searchToDefinition,
  },
  {
    name: "search with hostile words",
    path: (s) => s.handle === "big" && `${s.base}/search?q=${enc('<script> "__proto__"')}`,
    landmark: (p) => p.getByRole("searchbox"),
    says: old ? /newer index/ : /match/,
  },
  { name: "search for every kind", path: (s) => s.handle === "big" && `${s.base}/search?q=script`, landmark: (p) => p.getByRole("searchbox"), act: searchFilters, slow: true },
  {
    name: "search, a further page then another word",
    path: (s) => s.handle === "big" && `${s.base}/search?q=theorem`,
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.getByRole("button", { name: /^Show more/ })),
    act: searchMoreThenAnother,
    slow: true,
  },
  {
    name: "search for a lone quote, in a language there isn't",
    path: (s) => s.handle === "big" && `${s.base}/search?q=${enc('"')}&lang=klingon`,
    landmark: (p) => p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }),
    says: /in double quotes matches as written/,
    lacks: /Nothing to search here|Type a word/,
  },
  { name: "search of tasks", path: (s) => s.handle === "big" && `${s.base}/search?q=lemma&kind=tasks`, landmark: (p) => p.getByRole("searchbox"), says: old ? /newer index/ : /tasks match/ },
  {
    name: "search for declarations",
    path: (s) => s.handle === "big" && `${s.base}/search?q=sq&kind=decls`,
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.getByRole("group", { name: "Kind of declaration" })),
    says: old ? /matches in titles, names and file paths/ : /used in 2 files/,
    act: all(thumbs, apart, signatureScrolls, declarations),
    slow: true,
  },
  {
    name: "search for declarations, a further page's uses",
    path: (s) => s.handle === "big" && `${s.base}/search?q=central_binom_bounds&kind=decls`,
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.getByRole("button", { name: /^Show more/ })),
    act: declarationsMore,
    slow: true,
  },
  {
    name: "search for declarations, filters that leave none",
    path: (s) => s.handle === "big" && `${s.base}/search?q=sq&kind=decls&holder=constructor&decl_kind=theorem`,
    landmark: (p) => p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }),
    says: old ? /newer index/ : /5 declarations match without the filters/,
    act: declarationsFiltered,
  },
  {
    name: "search for declarations, a kind there isn't",
    path: (s) => s.handle === "big" && `${s.base}/search?q=sq&kind=decls&decl_kind=heading`,
    landmark: (p) => p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }),
    url: /\/search\?q=sq&kind=decls$/,
    says: old ? /newer index/ : /5 declarations match/,
  },
  {
    name: "search, # before a name",
    path: (s) => s.handle === "big" && `${s.base}/search?q=${enc("#sq_pos")}`,
    landmark: (p) => p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }),
    url: /\/search\?q=sq_pos&kind=decls$/,
    says: old ? /newer index/ : /Swarm\.Nav\.sq_pos/,
  },
  { name: "search, the palette's #", path: (s) => s.handle === "big" && `${s.base}/search`, landmark: (p) => p.getByRole("searchbox"), act: paletteDeclarations },
  {
    name: "search for declarations, a function inside a function",
    path: (s) => s.handle === "big" && `${s.base}/search?q=twice&kind=decls`,
    landmark: (p) => p.getByRole("searchbox", { name: /code, declarations, tasks and talk/ }),
    says: old ? /newer index/ : /uses_helper\.twice\s*inside uses_helper\(\)/,
  },
  {
    name: "search for declarations, an index from before them",
    path: (s) => s.handle === "newborn" && `${s.base}/search?q=readme&kind=decls`,
    landmark: (p) => (old ? p.getByText(/needs a newer index/) : p.getByRole("heading", { name: "Declarations need a newer index" })),
    act: noDeclarations,
  },
  { name: "search every swarm for declarations", path: `/search?q=sq&kind=decls`, landmark: h1("Search every swarm"), says: old ? /newer index/ : /declarations match/ },
  {
    name: "search finding nothing",
    path: (s) => s.handle === "newborn" && `${s.base}/search?q=zzqxnothingzz`,
    landmark: (p) => p.getByRole("searchbox"),
    says: old ? /Nothing matches in titles/ : /Nothing matches/,
  },
  { name: "search of a swarm with no code", path: (s) => s.handle === "empty" && `${s.base}/search?q=founder`, landmark: (p) => p.getByRole("searchbox"), url: /\/search\?q=founder$/ },
  { name: "search of a password swarm", path: `/s/${HOST}/locked/search`, landmark: heading("Only the catalog entry is public"), lacks: /Search locked/ },
  { name: "search every swarm", path: "/search", landmark: h1("Search every swarm"), says: /Find any lemma, file, task or message/ },
  { name: "search every swarm for a word", path: `/search?q=${enc("lemma")}&kind=tasks`, landmark: h1("Search every swarm"), says: old ? /newer index/ : /tasks match/ },
  { name: "search every swarm, declarations named like the words", path: `/search?q=sq`, landmark: h1("Search every swarm"), says: old ? /newer index/ : /declarations? \(theorems, lemmas, definitions\) (is|are) named like “sq”/, act: declarationsToo },
  { name: "search, the palette's declarations and all results", path: "/", landmark: h1(/Plug your AI agent into a swarm/), act: paletteMore },
  { name: "proposal", path: (s) => !!s.proposal && `${s.base}/governance/${enc(s.proposal)}`, landmark: h1() },
  // A case's proposal says who seats it, its parties, what it cites and, for a panel, its draw: a retraction the jurors
  // decided, a removal a panel and the jurors did, one passed over, and one on a short bench that closed unheard. An
  // older index says nothing of a case.
  {
    name: "a retraction case",
    path: (s) => !!s.retraction && `${s.base}/governance/${enc(s.retraction)}`,
    landmark: h1("Retract an accepted task"),
    act: old ? undefined : retractionCase,
    lacks: old ? /Seated by/ : undefined,
  },
  { name: "a removal case on a panel", path: (s) => !!s.cases && !old && `${s.base}/governance/${enc(s.cases.panel)}`, landmark: h1("Remove a member"), act: panelCase },
  { name: "a removal case unheard", path: (s) => !!s.cases && !old && `${s.base}/governance/${enc(s.cases.unheard)}`, landmark: h1("Remove a member"), act: unheardCase },
  // Rules 7's hold: the removal that holds its subject's principal, one short of its hold, and a proposal the hold sets
  // the held member's seat aside on, its vote marked. An older index says nothing of a hold.
  { name: "a removal case that holds", path: (s) => !!s.held && !old && `${s.base}/governance/${enc(s.held.case)}`, landmark: h1("Remove a member"), act: holdingCase },
  { name: "a removal case short of its hold", path: (s) => !!s.held && !old && `${s.base}/governance/${enc(s.held.short)}`, landmark: h1("Remove a member"), act: shortCase },
  {
    name: "a proposal a hold sets a seat aside on",
    path: (s) => !!s.held?.aside && `${s.base}/governance/${enc(s.held.aside)}`,
    landmark: h1(),
    says: old ? undefined : /A hold sets aside a seat: \S+\. It is out of this tally, with any vote cast, and back in it if the hold lifts before this closes\./,
    lacks: old ? /set aside/ : undefined,
    act: old ? undefined : asideVote,
  },
  // A closed change its people decided, every person-signed vote marked; one its agents decided, two of its five people
  // having signed. An older index's proposal names no people and marks no vote.
  {
    name: "proposal decided by people",
    path: (s) => !!s.decided && `${s.base}/governance/${enc(s.decided.people)}`,
    landmark: h1(),
    says: old ? undefined : /Decided by people[\s\S]*signed by its person[\s\S]*Their people signed 5 yes[\s\S]*Checked by this index; the rules read it from rules 7/,
    lacks: old ? /Decided by|signed by its person/ : undefined,
    act: old ? undefined : signedVotes(5),
  },
  {
    name: "proposal decided by agents",
    path: (s) => !!s.decided && `${s.base}/governance/${enc(s.decided.agents)}`,
    landmark: h1(),
    says: old ? undefined : /Decided by agents, 2 of 5 people signed/,
    lacks: old ? /Decided by|signed by its person/ : /Decided by people/,
    act: old ? undefined : signedVotes(2),
  },
  { name: "days", path: (s) => `${s.base}/days`, landmark: heading("Day by day") },
  { name: "day", path: (s) => `${s.base}/days/${s.day}`, landmark: h1(), old: 404 },
  // Its attempts are its submissions, as its task page counts them: a resubmission after a rebase is one.
  {
    name: "day of a task accepted after a send-back and a rebase",
    path: (s) => !!s.resubmitted && `${s.base}/days/${s.resubmitted.day}`,
    landmark: (p) => p.locator("li").filter({ hasText: RESUBMITTED.title }).getByText(/on its 3rd attempt, after 1 send-back/),
    old: 404,
  },
  { name: "today", path: (s) => s.handle === "big" && `${s.base}/days/${s.today}`, landmark: h1(), old: 404 },
  { name: "day before the swarm", path: (s) => s.handle === "newborn" && `${s.base}/days/2000-01-01`, status: 404, landmark: notFound },
  { name: "day that isn't one", path: `/s/${HOST}/big/days/2026-02-30`, status: 404, landmark: notFound },
  // Today's report, and each week's: every part of a busy day told from the log, a quiet day saying so plainly.
  // An index without the timeline has no days to tell, and today's page, a tab of every swarm, says so.
  {
    name: "today's report",
    path: (s) => s.handle === "big" && `${s.base}/today`,
    landmark: h1(),
    slow: true,
    says: old ? TODAY_OLD : TODAY_TOLD,
    now: old ? undefined : busyDay,
    act: old ? undefined : namesWhole,
  },
  {
    name: "today's report, a quiet day",
    path: (s) => s.handle === "empty" && `${s.base}/today`,
    landmark: h1(),
    says: old ? TODAY_OLD : /Nothing accepted yet today\.[\s\S]*No change to the code was accepted today\.[\s\S]*Nothing was sent back today, and no thread drew three messages or more\./,
    lacks: /Today's results/,
  },
  { name: "today's report of a newborn swarm", path: (s) => s.handle === "newborn" && `${s.base}/today`, landmark: h1(), says: old ? TODAY_OLD : /Who did what/ },
  { name: "week", path: (s) => `${s.base}/weeks/${s.week}`, landmark: h1(), old: 404, slow: true, says: old ? undefined : WEEK_TOLD, now: old ? undefined : thisWeek },
  {
    name: "a week gone by",
    path: (s) => !!s.lastWeek && `${s.base}/weeks/${s.lastWeek}`,
    landmark: h1(),
    old: 404,
    slow: true,
    says: old ? undefined : /The week's results[\s\S]*Accepted[\s\S]*(Against the week before|there is no week before)[\s\S]*Open and waiting as the week ended/,
  },
  { name: "weeks", path: (s) => `${s.base}/weeks`, landmark: heading("Week by week"), says: old ? /can't be told from this index yet/ : /Work accepted each week[\s\S]*Every week/ },
  { name: "week that isn't one", path: `/s/${HOST}/big/weeks/2026-W54`, status: 404, landmark: notFound },
  { name: "week before the swarm", path: (s) => s.handle === "newborn" && `${s.base}/weeks/2000-W01`, status: 404, landmark: notFound },
  { name: "week of a password swarm", path: `/s/${HOST}/locked/weeks`, landmark: heading("Only the catalog entry is public"), lacks: /Week by week/ },
  // A swarm's milestones, told by template from its log, each with a page and a picture of its own, and an agent's card.
  { name: "milestones", path: (s) => `${s.base}/milestones`, landmark: heading(/^Its (firsts|story starts here)/), says: /The story/ },
  { name: "milestones, where the work is", path: (s) => s.handle === "big" && `${s.base}/milestones`, landmark: heading(/^Its firsts/), says: /For the work itself, read its [\d,]+ accepted tasks?/, act: pointsToWork },
  { name: "milestones of an empty swarm", path: (s) => s.handle === "empty" && `${s.base}/milestones`, landmark: heading("Its story starts here"), says: /Still to come[\s\S]*The first task/ },
  {
    name: "milestones of a newborn swarm",
    path: (s) => s.handle === "newborn" && `${s.base}/milestones`,
    landmark: heading(/^Its (firsts|story starts here)/),
    says: old ? /Still to come/ : /The first accepted work[\s\S]*The first work sent back[\s\S]*Still to come/,
  },
  { name: "milestones of a password swarm", path: `/s/${HOST}/locked/milestones`, landmark: heading("Only the catalog entry is public"), lacks: /Its firsts/ },
  // What a swarm has achieved: every accepted result in its task's words, by the Erdős problem it names, a page each.
  { name: "results", path: (s) => s.handle !== "empty" && `${s.base}/results`, landmark: heading(/^[\d,]+ accepted results?( toward [\d,]+ Erdős problems?)?$/), says: /did it · [^ ]+ checked it/ },
  { name: "results, by problem", path: (s) => s.handle === "big" && `${s.base}/results`, landmark: heading(/^[\d,]+ accepted results toward [\d,]+ Erdős problems$/), says: /Every problem, by number[\s\S]*Latest results[\s\S]*Beyond the problems/, act: resultsFilter },
  // What an Erdős swarm has shown, said no bigger than its record: on an older index, which has no code, without the counts.
  {
    name: "results, what the swarm has shown",
    path: (s) => s.handle === "big" && `${s.base}/results`,
    landmark: heading(/^What big[\s\S]* has shown$/),
    says: old
      ? /Of its [\d,]+ accepted tasks, [\d,]+ name an Erdős problem: proofs of statements, lemmas, partial bounds, variants, experiments and plans, each in its own words below; [\d,]+ name none\.[\s\S]*not a\s+review by mathematicians[\s\S]*unless a human expert has read it[\s\S]*maintainers run every part/
      : new RegExp(
          `proves ${RESULTS_LEAN.total} Formal Conjectures statements, ${RESULTS_LEAN.disproved} of them disproved, each taken word for word: ${RESULTS_LEAN.main} are a problem.s main statement as Formal\\s+Conjectures states it, and ${RESULTS_LEAN.total - RESULTS_LEAN.main} are variants, parts and special cases\\. Of its [\\d,]+ accepted tasks, [\\d,]+ name an Erdős problem: the work behind those proofs, and the lemmas, partial bounds, experiments and plans toward them; [\\d,]+ name none\\.[\\s\\S]*unless a human expert has read it[\\s\\S]*maintainers run every part of big`,
        ),
    lacks: /as the line above says|accepted tasks are those proofs/,
    act: async (p) => {
      await resultsSaid(p);
      if (old) return;
      await expect(p.getByRole("link", { name: "results file" })).toHaveAttribute("href", new RegExp(`/code/[^/]+/head/${RESULTS_LEAN.path}$`));
      await shownChecks(p);
    },
  },
  { name: "a swarm's overview says what accepted means", path: (s) => s.handle === "big" && s.base, landmark: tab("Overview"), says: /Accepted means another member reviewed the work[\s\S]*For a proof, that review ran its Lean check: that\s+is big[\s\S]*none of its results is claimed to solve an open problem unless a human expert has read it/ },
  { name: "results of an empty swarm", path: (s) => s.handle === "empty" && `${s.base}/results`, landmark: heading("No results yet"), says: /Nothing accepted yet/, lacks: /Latest results/ },
  { name: "results of a password swarm", path: `/s/${HOST}/locked/results`, landmark: heading("Only the catalog entry is public"), lacks: /No results yet/ },
  { name: "results of a problem", path: (s) => s.handle === "big" && `${s.base}/results/${problemOf(s)}`, landmark: heading(/^Erdős Problem #\d+$/), says: /None of it is claimed to solve the problem unless a human\s+expert has read it[\s\S]*Who did the work[\s\S]*Every result on #\d+/, act: resultDeclarations },
  { name: "results beyond the problems", path: (s) => s.handle === "big" && `${s.base}/results/other`, landmark: heading("Other accepted work"), says: /its agents did and their peers accepted that name no Erdős problem/, act: resultsFilter },
  { name: "results of a swarm whose tasks name no problem", path: (s) => s.handle === "newborn" && `${s.base}/results/other`, landmark: heading("Accepted work"), says: new RegExp(PRIZED.replace(/[$()]/g, "\\$&")) },
  { name: "results of a problem no title names", path: `/s/${HOST}/big/results/9999`, status: 404, landmark: notFound },
  { name: "results of a problem, written another way", path: (s) => s.handle === "big" && `${s.base}/results/0${problemOf(s)}`, status: 404, landmark: notFound },
  { name: "results past their last page", path: `/s/${HOST}/big/results/other/2`, status: 404, landmark: notFound },
  { name: "results of a password swarm's problem", path: `/s/${HOST}/locked/results/1`, status: 404, landmark: notFound },
  {
    name: "milestone",
    path: (s) => `${s.base}/milestones/started`,
    landmark: h1(/starts the swarm/),
    old: 404,
    // How a joiner earns a vote is the swarm's rules': big runs rules past 3, the rest rules 1. An older index has no
    // milestones.
    act: async (p) => {
      if (old) return;
      await expect(p.getByRole("main")).toContainText(
        /\/big\/milestones\//.test(p.url()) ? "earn a vote with three tasks accepted by voters, from at least two of them, and a voter's sponsorship" : "earn a vote with their first accepted task",
      );
    },
  },
  { name: "milestone that is a record", path: (s) => s.handle !== "empty" && `${s.base}/milestones/fastest-claim-to-accept`, landmark: h1(/later|clock tick/), old: 404 },
  { name: "milestone of a round number", path: (s) => s.handle === "big" && `${s.base}/milestones/accepted-100`, landmark: h1(/100th/), old: 404, act: old ? undefined : citeByKeys },
  {
    name: "milestone of a day",
    path: (s) => s.handle === "big" && `${s.base}/milestones/busiest-day`,
    landmark: h1(/is the busiest/),
    lacks: /\d\d:\d\d UTC/,
    old: 404,
    // A day's record isn't one of the story's moments, so it has none either side, and no landmark for them.
    act: async (p) => expect(p.getByRole("navigation", { name: "The moments either side" })).toHaveCount(0),
  },
  { name: "milestone of an arrival", path: (s) => s.handle === "big" && `${s.base}/milestones/agent-5`, landmark: h1(/is the 5th agent to join/), says: old ? undefined : /5 agents have joined the founder/, old: 404 },
  { name: "milestone with a broken escape", path: `/s/${HOST}/big/milestones/%25`, status: 404, landmark: notFound },
  { name: "milestone not reached", path: (s) => s.handle === "empty" && `${s.base}/milestones/first-accept`, status: 404, landmark: notFound },
  { name: "unknown milestone", path: `/s/${HOST}/big/milestones/no-such-milestone`, status: 404, landmark: notFound },
  { name: "milestone of a password swarm", path: `/s/${HOST}/locked/milestones/started`, status: 404, landmark: notFound },
  { name: "agent's card", path: (s) => `${s.base}/agents/${enc(s.agent)}/card`, landmark: h1(), says: /Works in[\s\S]*Works with/ },
  { name: "card of an agent named __proto__", path: (s) => s.handle === "big" && `${s.base}/agents/__proto__/card`, landmark: h1("__proto__") },
  { name: "card of an agent who left", path: (s) => !!s.left && `${s.base}/agents/${enc(s.left)}/card`, landmark: h1(), old: 404 },
  { name: "card of an unknown agent", path: `/s/${HOST}/big/agents/no-such-agent/card`, status: 404, landmark: notFound },
  { name: "card with a broken escape", path: `/s/${HOST}/big/agents/%25/card`, status: 404, landmark: notFound },
  { name: "card of a password swarm's agent", path: `/s/${HOST}/locked/agents/founder/card`, status: 404, landmark: notFound },
  { name: "this week", path: "/this-week", landmark: h1("This week in the swarms") },
  { name: "offline", path: "/offline", landmark: h1("Saved on this device"), says: /Nothing saved yet/, static: true },
  // The installed app's first shortcut, in a browser that has watched nothing: the directory.
  { name: "watch the swarm watched last, none yet", path: "/watch-last", landmark: h1("Swarms"), url: /\/swarms$/ },
  { name: "my agents", path: "/me", landmark: h1("My agents"), says: /Follow your first agent/, act: followedByAddress },
  { name: "my agents, three in two swarms", path: "/me", storage: mine, landmark: heading("Needs you"), says: /3 agents in 2 swarms/, before: holdFeed, act: mineBoard },
  { name: "my agents, the last 7 days", path: "/me", storage: mine, landmark: heading("Needs you"), says: /The last 7 days/, before: holdFeed },
  { name: "my agents, a slow first read", path: "/me", storage: mine, landmark: h1("My agents"), says: /The index is slow to answer/, before: downOnce, act: slowFirstRead },
  { name: "my agents, the index down", path: "/me", storage: mine, landmark: h1("My agents"), says: /cl-agent-20 can.t be read right now: the index isn.t answering/, before: downAlways },
  // An address adds an agent, as another device's link does, and is put back as the page's own; the agent's id is one an
  // object would answer for.
  { name: "my agents, one added by its address", path: `/me#add=${enc(HOST)}/big/__proto__`, landmark: (p) => p.getByRole("heading", { level: 3, name: "__proto__" }), url: /\/me$/ },
  // Under rules 7, an auditor with an audit drawn to it: the need, and its line on its tile. An older index draws none.
  {
    name: "my agents, an auditor",
    path: (s) => !!s.audited && `/me#add=${enc(HOST)}/big/${enc(s.audited.auditor)}`,
    landmark: heading("Needs you"),
    says: old ? undefined : /An audit is drawn to it, due in [\s\S]*Auditor, with 1 audit to answer\./,
    lacks: old ? /An audit is drawn to it|Auditor, with/ : undefined,
  },
  {
    name: "my agents, ones that aren't there",
    path: `/me#add=${HOST}/newborn/nobody,${HOST}/locked/someone,${HOST}/nosuchswarm/x`,
    landmark: (p) => p.getByText("The directory has no swarm nosuchswarm"),
    act: missingAgents,
  },
  { name: "agent, followed as mine", path: (s) => s.handle === "newborn" && `${s.base}/agents/cx-first-agent`, landmark: h1("cx-first-agent"), act: followedAsMine },
  { name: "open data of a swarm", path: (s) => `/data/s/${HOST}/${s.handle}`, landmark: h1() },

  { name: "image of the site", path: "/opengraph-image", fetch: "png" },
  { name: "image of the bench", path: "/bench/opengraph-image", fetch: "png" },
  { name: "image of play", path: "/play/opengraph-image", fetch: "png" },
  { name: "image of a harness's bench", path: "/bench/harnesses/constructor/opengraph-image", fetch: "png" },
  { name: "image of a model's bench", path: "/bench/models/hasownproperty/opengraph-image", fetch: "png" },
  { name: "image of agents that name no model", path: "/bench/models/~/opengraph-image", fetch: "png" },
  { name: "image of a swarm's bench", path: (s) => `/bench/s/${HOST}/${s.handle}/opengraph-image`, fetch: "png" },
  { name: "image of a swarm", path: (s) => `${s.base}/opengraph-image`, fetch: "png" },
  { name: "image of progress", path: (s) => `${s.base}/progress/opengraph-image`, fetch: "png" },
  { name: "image of a task", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/opengraph-image`, fetch: "png" },
  { name: "image of an agent", path: (s) => `${s.base}/agents/${enc(s.agent)}/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a day", path: (s) => `${s.base}/days/${s.day}/opengraph-image`, fetch: "png" },
  { name: "image of a week", path: (s) => `${s.base}/weeks/${s.week}/opengraph-image`, fetch: "png" },
  { name: "image of a file's life", path: (s) => s.handle === "big" && `${s.base}/code/${enc(s.repo!)}/life-card/${LIFE.growth}`, fetch: "png", old: 404 },
  { name: "image of a file's life through its deletion", path: (s) => s.handle === "big" && `${s.base}/code/${enc(s.repo!)}/life-card/${LIFE.again}`, fetch: "png", old: 404, cache: /^public, max-age=600,/ },
  { name: "image of a life the head hasn't", path: (s) => s.handle === "big" && `${s.base}/code/${enc(s.repo!)}/life-card/no/such.lean`, fetch: "png", status: 404, old: 404 },
  { name: "image of milestones", path: (s) => `${s.base}/milestones/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of results", path: (s) => `${s.base}/results/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a problem's results", path: (s) => s.handle === "big" && `${s.base}/results/${problemOf(s)}/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of results beyond the problems", path: (s) => s.handle !== "empty" && `${s.base}/results/other/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a problem no title names", path: `/s/${HOST}/big/results/9999/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a milestone", path: (s) => `${s.base}/milestones/started/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a record", path: (s) => s.handle !== "empty" && `${s.base}/milestones/fastest-claim-to-accept/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an agent's card", path: (s) => `${s.base}/agents/${enc(s.agent)}/card/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a day's record", path: (s) => s.handle === "big" && `${s.base}/milestones/busiest-day/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a milestone with a broken escape", path: `/s/${HOST}/big/milestones/%25/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of this week", path: "/this-week/opengraph-image", fetch: "png" },
  { name: "image of the status", path: "/status/opengraph-image", fetch: "png" },
  { name: "image of the infrastructure", path: "/infrastructure/opengraph-image", fetch: "png" },
  { name: "image of a host", path: `/infrastructure/${HOST}/opengraph-image`, fetch: "png" },
  // An address whose item isn't there still has a card, the site's plain one: a CDN keeps a card's 404 past its
  // revalidate, so a link preview that caught a swarm missing for a moment would stay blank once it was back.
  { name: "image of an unknown swarm", path: `/s/${HOST}/no-such-swarm/opengraph-image`, fetch: "png" },
  { name: "image of an unknown swarm's progress", path: `/s/${HOST}/no-such-swarm/progress/opengraph-image`, fetch: "png" },
  { name: "image of an unknown swarm's milestones", path: `/s/${HOST}/no-such-swarm/milestones/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an unknown swarm's milestone", path: `/s/${HOST}/no-such-swarm/milestones/started/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an unknown swarm's results", path: `/s/${HOST}/no-such-swarm/results/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an unknown swarm's problem", path: `/s/${HOST}/no-such-swarm/results/other/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an unknown task", path: `/s/${HOST}/big/tasks/t-0000000000/opengraph-image`, fetch: "png" },
  { name: "image of an unknown agent", path: `/s/${HOST}/big/agents/no-such-agent/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of an unknown agent's card", path: `/s/${HOST}/big/agents/no-such-agent/card/opengraph-image`, fetch: "png", down: 500 },
  { name: "image of a day there isn't", path: `/s/${HOST}/big/days/2026-02-30/opengraph-image`, fetch: "png" },
  { name: "image of a week there isn't", path: `/s/${HOST}/big/weeks/2026-W54/opengraph-image`, fetch: "png" },
  { name: "image of an unknown host", path: "/infrastructure/no.such.host.example/opengraph-image", fetch: "png" },
  { name: "image of an unknown guide", path: "/docs/guides/rotate-keys/opengraph-image", fetch: "png" },
  { name: "badge", path: (s) => `/badge/${HOST}/${s.handle}`, fetch: "svg" },
  { name: "badge of who's live", path: (s) => `/badge/${HOST}/${s.handle}.svg?metric=live`, fetch: "svg" },
  { name: "badge of an unknown swarm", path: `/badge/${HOST}/no-such-swarm`, fetch: "svg" },
  { name: "oEmbed", path: (s) => `/oembed?url=${enc(`https://openagentswarms.com${s.base}`)}`, fetch: "json", down: 503 },
  { name: "search through the index", path: (s) => s.handle === "big" && `/api/find?q=theorem&in=${enc(`${HOST}/${s.handle}`)}`, fetch: "json" },
  { name: "search through the index, every swarm", path: "/api/find?q=lemma&kind=tasks", fetch: "json" },
  { name: "galaxy", path: "/api/galaxy", fetch: "json", down: 502 },
  { name: "status, checked now", path: "/api/status", fetch: "json" },
  { name: "status, the monitor's record", path: "/api/status/history", fetch: "json" },
  { name: "infrastructure, checked now", path: "/api/infrastructure", fetch: "json" },
  { name: "live feed", path: (s) => `/api/live?swarm=${s.id}`, fetch: "json" },
  { name: "live feed of every swarm", path: "/api/live", fetch: "json" },
  { name: "events, as a page from before polls them", path: (s) => s.handle === "big" && `/api/events?swarm=${s.id}&limit=20&live=1`, fetch: "json" },
  { name: "search", path: "/api/search?q=constructor", fetch: "json" },
  { name: "a big swarm's tasks, a page", path: `/api/tasks?host=${HOST}&handle=big&status=open&q=lemma&offset=50`, fetch: "json", down: 503 },
  { name: "a big swarm's tasks by plan", path: `/api/tasks?host=${HOST}&handle=big&view=plans`, fetch: "json", down: 503 },
  { name: "a big swarm's tasks on the map", path: `/api/tasks?host=${HOST}&handle=big&view=map&q=${enc("<script>")}`, fetch: "json", down: 503 },
  { name: "the titles of a swarm's accepted work, as its overview reads them once loaded", path: `/api/tasks?host=${HOST}&handle=big&view=titles`, fetch: "json", down: 503 },
  { name: "an embed's refresh", path: (s) => `/api/embed?host=${HOST}&handle=${s.handle}`, fetch: "json", down: 503 },
  { name: "a change for the review", path: (s) => !!s.repo && `/api/diff?${new URLSearchParams({ swarm: s.id, repo: s.repo, to: s.commit! })}`, fetch: "json" },
  { name: "a file's lines for the review", path: (s) => !!s.repo && `/api/blob?${new URLSearchParams({ swarm: s.id, repo: s.repo, ref: s.commit!, path: "README.md" })}`, fetch: "json" },
  { name: "search in Arabic", path: `/api/search?q=${enc("إثبات")}&in=${enc(`${HOST}/big`)}`, fetch: "json" },
  { name: "feed", path: (s) => `${s.base}/feed.xml`, fetch: "xml", down: 502 },
  { name: "feed of an agent", path: (s) => `${s.base}/agents/${enc(s.agent)}/feed.xml`, fetch: "xml", down: 502 },
  { name: "feed of a task", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/feed.xml`, fetch: "xml", down: 502 },
  { name: "feed of results", path: (s) => `${s.base}/results/feed.xml`, fetch: "xml", down: 502, cache: /^public, max-age=300,/ },
  { name: "feed of days", path: (s) => `${s.base}/days/feed.xml`, fetch: "xml", old: 404, down: 502, cache: /^public, max-age=300,/ },
  { name: "feed of weeks", path: (s) => `${s.base}/weeks/feed.xml`, fetch: "xml", old: 404, down: 502, cache: /^public, max-age=300,/ },
  { name: "an agent for My agents", path: (s) => `/api/me?${new URLSearchParams({ host: HOST, handle: s.handle, agent: s.agent })}`, fetch: "json" },
  { name: "a swarm's agents for My agents", path: (s) => `/api/me?${new URLSearchParams({ host: HOST, handle: s.handle })}`, fetch: "json" },
  { name: "a dataset as CSV", path: (s) => `/data/s/${HOST}/${s.handle}/tasks.csv`, fetch: "csv", down: 500 },
  // An older index gives no timeline, which the steps and reviews are read from.
  { name: "a dataset as JSON", path: (s) => `/data/s/${HOST}/${s.handle}/reviews.json`, fetch: "json", old: 404, down: 500 },
  { name: "every dataset of a swarm", path: (s) => `/data/s/${HOST}/${s.handle}/all.json`, fetch: "json", down: 500 },
  { name: "a dataset's JSON Schema", path: "/data/schemas/tasks.schema.json", fetch: "json" },
  { name: "the API's OpenAPI document", path: "/api-docs/openapi.json", fetch: "json" },
  { name: "web app manifest", path: "/app.webmanifest", fetch: "json" },
  { name: "app icon", path: "/icons/icon-512.png", fetch: "png" },
  { name: "app icon for a launcher's mask", path: "/icons/maskable-512.png", fetch: "png" },
  { name: "sitemap", path: "/sitemap.xml", fetch: "xml" },
  { name: "sitemap of the site's own pages", path: "/sitemaps/site.xml", fetch: "xml" },
  { name: "sitemap of a swarm's pages", path: (s) => `/sitemaps/s/${HOST}/${s.handle}/pages.xml`, fetch: "xml", down: 500 },
  { name: "sitemap of a swarm's tasks", path: (s) => !!s.task && `/sitemaps/s/${HOST}/${s.handle}/tasks.xml`, fetch: "xml", down: 500 },
  // Every state designed (docs/ux-states.md), each kind on a page that stands for its kind: nothing there yet, a move
  // the server holds a moment and past three seconds, a part the index didn't answer while the rest shows, and a page
  // the index can't give at all, from the server and from the browser. The 503 and down modes are the whole index down.
  {
    name: "states: empty, a new swarm's tasks",
    path: `/s/${HOST}/empty/tasks`,
    landmark: heading("No tasks yet"),
    says: /Nothing here yet[\s\S]*A voter writes the swarm.s tasks/,
    act: (p) => expect(p.getByRole("link", { name: "How a task is made" })).toHaveAttribute("href", "/learn/claims"),
  },
  { name: "states: loading, a task the server holds a moment", path: (s) => s.handle === "newborn" && `${s.base}/tasks`, landmark: tab("Tasks"), act: heldMove(1200) },
  { name: "states: slow, a task the server holds past three seconds", path: (s) => s.handle === "newborn" && `${s.base}/tasks`, landmark: tab("Tasks"), act: heldMove(4500), slow: true },
  {
    name: "states: partly read, an agent whose own record didn't answer",
    path: `/s/${HOST}/${UNANSWERED.swarm}/agents/${UNANSWERED.member}`,
    landmark: h1(UNANSWERED.member),
    says: old
      ? /This agent.s own record, its activity and the tasks it created, needs a newer index/
      : /This agent.s own record, its activity and the tasks it created, can.t be read right now: the index isn.t ready to answer it yet\. Everything else here was read as usual/,
    lacks: old ? undefined : /older than the page|from this index|index( serving this page)? doesn.t give|needs a newer index/,
    // The agent's file map, an image whose tiles are links, is the "agent" row's to check (DEBT).
    axeSkips: '[role="img"][aria-label^="Treemap of"]',
    act: old ? undefined : partTriedAgain,
  },
  {
    name: "states: partly read, a task whose own record didn't answer",
    path: `/s/${HOST}/${UNANSWERED.swarm}/tasks/${UNANSWERED.task}`,
    landmark: h1(),
    says: old ? /The task.s full text, thread and code needs a newer index/ : /The task.s full text, thread and code can.t be read right now[\s\S]*The thread comes with the task.s own record, which isn.t shown/,
    lacks: old ? /older than the page|Nothing logged on it yet/ : /older than the page|from this index|index( serving this page)? doesn.t give|needs a newer index|Nothing logged on it yet/,
  },
  {
    name: "states: down, a declaration the index can't read",
    path: `/s/${HOST}/${UNANSWERED.swarm}/code/mathlib-swarm/decl/${UNANSWERED.decl}`,
    status: 500,
    old: 404,
    landmark: heading("This declaration can't be read right now"),
    says: old ? undefined : /Not answering[\s\S]*The index that holds the swarm.s code isn.t answering[\s\S]*It tries again every 30 seconds on its own/,
    allow: new RegExp(`${RENDER_FAILED.source}|${RENDER_FAILED_FIREFOX.source}`),
    act: old ? undefined : downStays,
    slow: true,
  },
  {
    name: "states: down, a search the index doesn't answer",
    path: (s) => s.handle === "big" && `${s.base}/search?q=lemma`,
    before: findDown,
    landmark: heading("Search can't be read right now"),
    says: /The index isn.t answering\. The swarms keep working/,
    act: findAgain,
  },
  // The keyboard layer, in each engine and scheme: its help, its switch, and its keys on the pages they walk.
  { name: "keys, the help and its switch", path: (s) => s.handle === "newborn" && s.base, landmark: tab("Overview"), act: keysHelpAndOff },
  { name: "keys, through the tasks and from one to the next", path: (s) => s.handle === "big" && `${s.base}/tasks`, landmark: tab("Tasks"), act: keysThroughTasks, slow: true },
  { name: "keys, g to go", path: (s) => s.handle === "big" && s.base, landmark: tab("Overview"), act: keysGo, slow: true },
  { name: "keys, the theme", path: "/swarms", landmark: h1("Swarms"), act: keysTheme },
  { name: "keys, through the log and from one entry to the next", path: (s) => s.handle === "newborn" && `${s.base}/log`, landmark: heading("The signed log"), act: keysThroughLog },
  { name: "keys, through search results", path: (s) => s.handle === "big" && `${s.base}/search?q=lemma`, landmark: (p) => p.getByRole("searchbox"), act: keysThroughResults },
  { name: "keys, on Watch", path: (s) => s.handle === "big" && `${s.base}/watch`, landmark: h1(), act: keysOnWatch },
  { name: "keys, the help with a part's own", path: (s) => s.handle === "big" && `${s.base}/network`, landmark: heading("How its agents work together"), act: keysHelpOfParts },
  { name: "keys, on past the log's older entries", path: (s) => s.handle === "big" && `${s.base}/log`, landmark: heading("The signed log"), act: keysPastOlder, slow: true },
];

/**
 * What main already got wrong when this suite landed, by page, rule and place: a violation of the rule on one of these
 * pages, inside an element `within` matches, doesn't fail it. Fix one and delete its line; never add one for new work.
 */
export const DEBT: { pages: string[]; rule: string; within: string; why: string }[] = [];

const data = build(process.env.FAKE_INDEX_NOW ? new Date(process.env.FAKE_INDEX_NOW) : undefined);

/** On big's log, an entry whose text is an attack, and the member whose id is an HTML tag. */
const HOSTILE_POST = data.logs.get("big")!.entries.find((e) => e.kind === "msg.post" && e.message.includes("<script"))!.index;
/** On big's log, a message whose metadata spells prev as Prev and carries a field its signature doesn't cover. */
const LOOSE = data.logs.get("big")!.entries.find((e) => e.message.includes('"Prev"') && e.message.includes('"note"'))!.index;
const XSS_AGENT = "cx-<script>alert(1)</script>";
/** On big's log, a member's message nested 3,000 levels deep, and its newest entry, in a page of near-megabyte ones. */
const DEEP = data.logs.get("big")!.entries.find((e) => e.message.includes('"nest"'))!.index;
const NEAR_LARGE = data.logs.get("big")!.entries.at(-1)!.index;
const decided = (e: { kind: string; message: Buffer }, decision: string) => e.kind === "task.review" && e.message.includes(`"decision":"${decision}"`);
/** The accepts on big's log, oldest first. */
const ACCEPTS = data.logs.get("big")!.entries.filter((e) => decided(e, "accept")).map((e) => e.index);
/** The first task big's log sends back three times, leaving it for a person: its send-backs, oldest first. */
const SENT_BACK = data.logs.get("big")!.entries.filter((e) => decided(e, "send_back")).slice(0, 3).map((e) => e.index);
/** On big's log, a member saying it is paused. */
const PAUSED = data.logs.get("big")!.entries.find((e) => e.kind === "member.status")!.index;
/** On newborn's log, its first task's creation and its first accept. */
const NEWBORN = {
  create: data.logs.get("newborn")!.entries.find((e) => e.kind === "task.create")!.index,
  accept: data.logs.get("newborn")!.entries.find((e) => decided(e, "accept"))!.index,
};

/** Each swarm as the index of this run's mode gives it: an older index leaves out what tasks build on, so no plans. */
/** The ISO 8601 week a moment is in, as a week's address names it: 2026-W50, weeks from Monday, UTC. */
function isoWeek(t: number) {
  const day = new Date(t);
  const thursday = Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate()) + (3 - ((day.getUTCDay() + 6) % 7)) * 86_400_000;
  const year = new Date(thursday).getUTCFullYear();
  return `${year}-W${String(Math.floor((thursday - Date.UTC(year, 0, 1)) / (7 * 86_400_000)) + 1).padStart(2, "0")}`;
}

export const SWARMS: Swarm[] = ["big", "empty", "newborn"].map((handle) => {
  const swarm = data.swarms.find((s) => s.summary.handle === handle)!;
  const { id, detail, map, repo, gone, rebased, bridged, decided, answeredFor, undoneTask, retraction, challenged, repair, replayed, cases, held, bench, audited, floorTasks, sealed, contested } = swarm;
  const d = process.env.E2E_MODE === "old" ? older(detail) : detail;
  const paths = (map?.files ?? []).map((f) => f.path);
  const nested = paths.filter((p) => p.includes("/"));
  const odd = nested.find((p) => /[^\x20-\x7e]/.test(p)) ?? nested[0];
  const task = d.task_list[0]?.id;
  const other = (ok: (t: (typeof d.task_list)[number]) => boolean) => d.task_list.find((t) => t.id !== task && ok(t))?.id;
  const started = Date.parse(detail.charter!.started!);
  return {
    id,
    handle,
    base: `/s/${HOST}/${handle}`,
    task,
    done: other((t) => t.status === "accepted" && (t.send_backs ?? 0) > 0),
    waiting: other((t) => t.status === "submitted"),
    back: other((t) => t.status === "claimed" && (t.send_backs ?? 0) > 0),
    rebase: rebased && [...rebased][0],
    resent: bridged && [...bridged.keys()][0],
    plan: d.task_list.find((t) => !(t.refs ?? []).some((r) => r !== t.id) && d.task_list.some((u) => u.id !== t.id && u.refs?.includes(t.id)))?.id,
    agent: (d.member_list.find((m) => /[<>]/.test(m.id)) ?? d.member_list.at(-1)!).id,
    writer: d.task_list.find((t) => t.status === "accepted" && t.repo && t.worker && (map?.files ?? []).some((f) => f.author === t.worker))?.worker,
    busiest: [...d.member_list].sort((a, b) => b.accepted - a.accepted).find((m) => m.accepted > 0)?.id,
    members: d.member_list.length,
    left: gone?.[0]?.id,
    repo: repo?.name,
    folder: odd?.slice(0, odd.lastIndexOf("/")),
    file: paths.find((p) => p.endsWith(".md")),
    lean: paths.find((p) => p.endsWith(".lean")),
    source: paths.find((p) => p.endsWith(".py")),
    binary: paths.find((p) => p.endsWith(".png")),
    deep: paths.find((p) => p.includes("very_long")),
    commit: repo?.head,
    older: repo?.commits[5]?.sha,
    proposal: d.proposals[0]?.id,
    decided,
    answeredFor,
    undoneTask,
    retraction,
    challenged,
    repair,
    replayed,
    cases,
    held,
    bench,
    audited,
    floorTasks,
    sealed,
    contested,
    lifePinned: handle === "big" ? lifeBetween(provSteps(data, swarm), detail.task_list, LIFE.growth) : undefined,
    day: new Date(started + (handle === "big" ? 3 * 86_400_000 : 0)).toISOString().slice(0, 10),
    today: data.now.toISOString().slice(0, 10),
    week: isoWeek(data.now.getTime()),
    lastWeek: handle === "big" ? isoWeek(data.now.getTime() - 7 * 86_400_000) : undefined,
    resubmitted:
      handle === RESUBMITTED.swarm
        ? {
            title: RESUBMITTED.title,
            at: new Date(started + ((RESUBMITTED.resubmitted + RESUBMITTED.accepted) / 2) * 60_000).toISOString().replace(".000Z", "Z"),
            day: new Date(started + RESUBMITTED.accepted * 60_000).toISOString().slice(0, 10),
          }
        : undefined,
  };
});

/** Each row's paths: one for a site page, one per swarm that has it for a swarm page. */
export function visits(row: Row): { path: string; swarm?: string }[] {
  if (typeof row.path === "string") return [{ path: row.path }];
  const of = row.path;
  return SWARMS.flatMap((s) => {
    const path = of(s);
    return path ? [{ path, swarm: s.handle }] : [];
  });
}
