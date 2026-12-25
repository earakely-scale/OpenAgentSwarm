import { existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Locator, type Page, type TestInfo } from "@playwright/test";
import { build, FED, HOST, RESUBMITTED, SCRIPTED, UNREAD } from "./fake-index.mjs";
import { LIFE } from "./fake-life.mjs";
import { SWARMS } from "./pages.mts";

/**
 * Key page states, each a screenshot compared with its baseline (e2e/visual/<project>/<name>-<platform>.png), in every
 * engine and size the site serves: what no assertion sees, a card that overflows, a column that wraps, a font that
 * didn't load. Run by e2e/run.mjs's visual mode, where the site's clock and the fake index's are the same fixed moment,
 * and the browser's is fixed to it here, so every "3 h ago", every today and every week is the same on every run.
 */

const NOW = process.env.FAKE_INDEX_NOW;
if (!NOW || process.env.E2E_MODE !== "visual") throw new Error("run the visual spec through e2e/run.mjs visual, which fixes the site's clock");
const now = Date.parse(NOW);

const [big, empty, newborn] = ["big", "empty", "newborn"].map((h) => SWARMS.find((s) => s.handle === h)!);
const data = build(new Date(now));
const decided = (e: { kind: string; message: Buffer }) => e.kind === "task.review" && e.message.includes('"decision":"accept"');
const newbornAccept = data.logs.get("newborn")!.entries.find(decided)!.index;
const enc = encodeURIComponent;
const code = (s: typeof big, path = "") => `${s.base}/code/${enc(s.repo!)}/head${path ? "/" + path.split("/").map(enc).join("/") : ""}`;
const h1 = (name?: string | RegExp) => (p: Page) => p.getByRole("heading", { level: 1, name });
const heading = (name: string | RegExp) => (p: Page) => p.getByRole("heading", { name });
/** A file's outline list, whose marked declaration follows the reader's place (see the file state). */
const outline = (p: Page) => [p.getByRole("navigation", { name: "Outline" }).locator("ol")];
const wide = (p: Page) => p.viewportSize()!.width >= 1000;
/** The summary of who wrote a file, which comes once the page is idle and moves the code below it down: a state that
 * points at a name waits for it first, or the name moves out from under the pointer in some runs and not others. */
const whoWrote = (p: Page) => expect(p.getByRole("button", { name: "Who wrote this" })).toBeVisible();

type State = {
  name: string;
  path: string;
  /** What the state needs before the page opens. */
  before?: (p: Page) => Promise<void>;
  /** What shows once the page is the state to compare. */
  ready?: (p: Page) => Locator;
  /** What makes the state, after `ready`. */
  act?: (p: Page) => Promise<void>;
  storage?: Record<string, string>;
  /** Regions that differ from run to run for reasons of the run, not of the layout, painted over: why is said beside
   * each. Relative times and the live regions (Watch, the live feeds) need none, every clock being stopped at one
   * moment and the fake index logging nothing new; nor do the canvases: under reduced motion the network and the
   * code's growth settle to one still frame, and the galaxy, the one WebGL canvas, never starts. */
  mask?: (p: Page) => Locator[];
  /** Pixels a state may differ by, for an edge the engine anti-aliases a little differently from run to run: why is
   * said beside each. Every other state is exact. */
  tolerate?: number;
  /** A page taller than this many CSS pixels is compared down to it (the default is two screens: CAP). */
  height?: number;
  /** Where it holds, only the screen the state is made in is compared, the view neither scrolled nor resized: a card
   * or a sheet over the page, placed in the view, which a scroll closes or moves and a taller view moves. */
  screen?: (p: Page) => boolean;
  slow?: true;
  /** The scheme the browser asks for; the config's dark when not given. */
  scheme?: "light";
  /** A move under way, its page held by the server: the network never goes quiet and the page says it's busy, by
   * design, so only the fonts and two frames are waited for, and the screen it's in compared. */
  pending?: true;
};

/**
 * How much of a long page is compared, in CSS pixels, at a desktop's width and a phone's: about two screens, past which
 * a list goes on as it began, and the baselines stay a few hundred kilobytes each.
 */
const CAP = { wide: 1800, narrow: 2400 };

/** The guided join watching one of the fake index's scripted newcomers, whose commands showed ten minutes before now. */
const ACCEPTED = "cc-e2e-accepted";
const watching = `s=${HOST}/${SCRIPTED.swarm}&h=claude-code&os=mac&a=${ACCEPTED}`;
const scripted = SWARMS.find((s) => s.handle === SCRIPTED.swarm)!;

/** On /me: three agents in two swarms, followed before a visit nine hours before now. */
const before = now - 9 * 3_600_000;
const MINE = [
  { host: HOST, handle: "big", agent: "cl-agent-20" },
  { host: HOST, handle: "big", agent: "cl-agent-08" },
  { host: HOST, handle: "newborn", agent: "cx-first-agent" },
];
const mine = { "oas:me": JSON.stringify({ v: 1, notify: true, agents: MINE.map((f) => ({ ...f, added: before })), visit: { since: before, last: before } }) };

/** On big's overview: a reader whose last visit ended three hours before now. */
const visited = { [`oas:last-visit:${big.id}`]: JSON.stringify({ v: 2, since: null, last: now - 3 * 3_600_000 }) };

/** A reader's values in the member's guide, by the example each replaces. */
const GUIDE_VALUES = { "swarms.example.org": "swarms.otters.example", "otter-facts": "river-otters", "cx-otter": "cc-otter", "t-5d1e08b2f4": "t-0a1b2c3d4e" };

const STATES: State[] = [
  { name: "home", path: "/", ready: h1(/Plug your AI agent into a swarm/), height: 4000 },
  { name: "swarms", path: "/swarms", ready: h1("Swarms") },
  { name: "overview-big", path: big.base, ready: h1() },
  { name: "overview-empty", path: empty.base, ready: h1() },
  { name: "overview-newborn", path: newborn.base, ready: h1() },
  { name: "watch", path: `${big.base}/watch`, ready: h1() },
  { name: "history-at-a-moment", path: `${newborn.base}/history#t=${newborn.resubmitted!.at}`, ready: (p) => p.getByLabel("The task board at this moment").getByRole("link", { name: RESUBMITTED.title }) },
  { name: "tasks", path: `${big.base}/tasks`, ready: (p) => p.locator("ul.task-rows > li").first() },
  { name: "task", path: `${big.base}/tasks/${enc(big.done!)}`, ready: h1() },
  { name: "changes", path: `${big.base}/tasks/${enc(big.done!)}/changes`, ready: h1(), slow: true },
  { name: "agents", path: `${big.base}/agents`, ready: h1() },
  { name: "agent", path: `${big.base}/agents/founder`, ready: h1("founder") },
  { name: "agent-card", path: `${big.base}/agents/${enc(big.writer!)}/card`, ready: h1(big.writer) },
  // The agent with the most work accepted: its record, its days, what it holds of the code and its reviews.
  { name: "agent-record", path: `${big.base}/agents/${enc(big.busiest!)}`, ready: heading("What it works on"), slow: true },
  { name: "agent-no-work", path: `${empty.base}/agents/founder`, ready: heading("How it runs") },
  { name: "agent-across", path: "/agents/founder", ready: h1("founder") },
  { name: "milestones", path: `${big.base}/milestones`, ready: heading(/^Its firsts/) },
  { name: "milestone", path: `${big.base}/milestones/fastest-claim-to-accept`, ready: h1(/later/) },
  { name: "results", path: `${big.base}/results`, ready: heading(/^[\d,]+ accepted results toward [\d,]+ Erdős problems$/) },
  { name: "results-other", path: `${big.base}/results/other`, ready: heading("Other accepted work") },
  { name: "results-empty", path: `${empty.base}/results`, ready: heading("No results yet") },
  { name: "network", path: `${big.base}/network`, ready: heading("How its agents work together") },
  { name: "days", path: `${big.base}/days`, ready: heading("Day by day") },
  { name: "day", path: `${big.base}/days/${big.day}`, ready: h1() },
  { name: "today", path: `${big.base}/today`, ready: (p) => p.getByRole("heading", { name: "Today's results" }) },
  { name: "today-light", path: `${big.base}/today`, ready: (p) => p.getByRole("heading", { name: "Today's results" }), scheme: "light" },
  { name: "today-quiet", path: `${empty.base}/today`, ready: (p) => p.getByText("Nothing accepted yet today.") },
  { name: "week", path: `${big.base}/weeks/${big.week}`, ready: (p) => p.getByRole("heading", { name: "The week's results" }) },
  { name: "weeks", path: `${big.base}/weeks`, ready: heading("Week by week") },
  { name: "since-last-visit", path: big.base, storage: visited, ready: (p) => p.getByRole("list", { name: "The newest since your last visit" }) },
  { name: "since-last-visit-light", path: big.base, storage: visited, ready: (p) => p.getByRole("list", { name: "The newest since your last visit" }), scheme: "light" },
  {
    name: "file",
    path: code(big, big.lean),
    // Code navigation in: the file's first linked name, which every size draws (a phone keeps the outline in a sheet).
    ready: (p) => p.locator("[data-intel-code] pre a").first(),
    // Who wrote the file comes once the page is idle: its summary over the code is part of the state.
    act: whoWrote,
    // Which declaration the outline marks follows the reader's place, which a full-page capture moves as it resizes the
    // view to the page's height: its list is painted over, its heading and filter compared.
    mask: outline,
    slow: true,
  },
  {
    name: "file-who-wrote",
    path: code(big, big.lean),
    storage: { "oas:who-wrote": "1" },
    ready: (p) => p.getByRole("toolbar", { name: /^Who wrote each/ }).getByRole("button").first(),
    act: async (p) => {
      const strip = p.getByRole("toolbar", { name: /^Who wrote each/ });
      const first = strip.getByRole("button").first();
      if (wide(p)) {
        // The first run's card, opened from the keyboard so it stays as the page is scrolled through.
        await first.press("Enter");
        await expect(p.getByRole("dialog").getByRole("link", { name: "Its story →" })).toBeVisible();
        // The keyboard lands on the card's first link, its ring drawn in every shot.
        await expect(p.getByRole("dialog").getByRole("link").first()).toBeFocused();
        return;
      }
      // On a phone, CI draws the code's text beside the gutter a device pixel to one side in some runs and not others
      // (the same page shot again locally is exact); the "file" state holds that text, so here it's drawn clear. Not
      // masked: a mask is painted over the sheet too.
      await p.evaluate(() => {
        const clear = new CSSStyleSheet();
        clear.replaceSync("pre.shiki, pre.shiki *, pre.shiki *::before, pre.shiki *::after { color: transparent !important; }");
        document.adoptedStyleSheets = [...document.adoptedStyleSheets, clear];
      });
      // The gutter is one strip, its runs taking no touch: a thumb on the strip by the first run opens its sheet.
      await first.scrollIntoViewIfNeeded();
      const [run, at] = [(await first.boundingBox())!, (await strip.boundingBox())!];
      await strip.tap({ position: { x: at.width / 2, y: run.y - at.y + run.height / 2 } });
      await expect(p.getByRole("dialog", { name: /\S/ }).getByRole("link", { name: "Its story →" })).toBeVisible();
    },
    mask: outline,
    // A phone's sheet holds the page still beneath it, compared over the screen it rose in.
    screen: (p) => !wide(p),
    slow: true,
  },
  {
    name: "file-life",
    // A file's life opened by a link at its start, read there, and moved by its scrubber to its sixth change in one
    // go, paused: the changes read so far drawn in the growth, the change, who holds the file's lines by the index's
    // blame, and what the change did to the code. Each step's reads are the same however fast the runner is.
    path: `${code(big, LIFE.growth)}#life`,
    ready: (p) => p.getByRole("region", { name: /^The life of / }).getByText(/^It wrote Growth\.lean: /),
    act: async (p) => {
      const player = p.getByRole("region", { name: /^The life of / });
      await expect(player.getByRole("img", { name: /^Its lines by who wrote them: / })).toBeVisible();
      await player.getByRole("slider").fill("5");
      await player.getByRole("slider").blur();
      await expect(player.getByRole("article", { name: "Step 6 of 24" })).toBeVisible();
      await expect(player.getByText(/^\+\d+ −\d+ lines?, \d+ lines in all/)).toBeVisible({ timeout: 30_000 });
    },
    // The playing change's bar is a rounded clip of its stacked shares inside a ring, whose top corners Chromium
    // anti-aliases a shade apart from one CI run to the next (11 pixels seen); a bar a pixel taller is some 40.
    tolerate: 20,
  },
  {
    name: "file-hover",
    // A name's card: on a desktop the pointer on a use of a declaration Basic.lean makes, whose doc comment's markup
    // is text; a phone has no pointer, and a tap opens the card as a dialog, Go to definition in it.
    path: code(big, "Swarm/Nav/Use.lean"),
    ready: (p) => p.locator("pre[data-intel] a[data-ci]").first(),
    act: async (p) => {
      await whoWrote(p);
      const name = p.locator("pre[data-intel] a[data-ci]", { hasText: /^sq_pos$/ }).first();
      if (wide(p)) {
        // In the middle of the view, where the card has room below its name, over none of the lines around it.
        await name.evaluate((el) => el.scrollIntoView({ block: "center" }));
        await name.hover();
        await expect(p.getByRole("tooltip")).toContainText("</textarea><img");
      } else {
        // A tap scrolls its name into view only where it isn't wholly in it, and this one ends at the code's right
        // edge: some runs scrolled the code across and the page down before the tap and some didn't, and the card
        // fell above or below the name. In the middle of the view both ways, the tap moves nothing.
        await name.evaluate((el) => el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" }));
        await name.tap();
        await expect(p.getByRole("dialog", { name: /What sq_pos means/ }).getByRole("link", { name: "Go to definition" })).toBeVisible();
      }
    },
    // The card is placed in the view by its name, and closes once the name scrolls off.
    screen: () => true,
  },
  { name: "code-map", path: code(big), ready: (p) => p.locator(".map-svg").first() },
  { name: "talk", path: `${big.base}/talk`, ready: h1() },
  { name: "governance", path: `${big.base}/governance`, ready: h1() },
  { name: "proposal", path: `${big.base}/governance/${enc(big.proposal!)}`, ready: h1() },
  { name: "governance-health", path: `${big.base}/governance/health`, ready: h1("Governance health") },
  { name: "enforcement", path: `${big.base}/governance/enforcement`, ready: h1("Enforcement") },
  // A parent's federation, with a child of each kind, and an active child's, its link held from both sides.
  { name: "federation", path: `/s/${HOST}/${FED.parent}/federation`, ready: heading("Its children") },
  { name: "federation-child", path: `/s/${HOST}/${FED.fit}/federation`, ready: heading("Its parent") },
  { name: "health", path: `${big.base}/health`, ready: heading("What to do"), slow: true },
  { name: "integrity", path: `${big.base}/integrity`, ready: h1() },
  { name: "progress", path: `${big.base}/progress`, ready: h1() },
  { name: "plan", path: `${big.base}/plans/${enc(big.plan!)}`, ready: h1(), slow: true },
  { name: "log", path: `${newborn.base}/log`, ready: heading("The signed log") },
  { name: "entry", path: `${newborn.base}/log/${newbornAccept}`, ready: (p) => p.getByRole("status").filter({ hasText: /^In the log the host signed/ }) },
  {
    name: "verified",
    path: `${newborn.base}/log`,
    ready: heading("The signed log"),
    act: async (p) => {
      await p.getByRole("button", { name: "Verify this swarm" }).click();
      await expect(p.getByRole("heading", { name: /^Verified in your browser: [\d,]+ entries$/ })).toBeVisible({ timeout: 30_000 });
    },
    // How long the check took, which its worker times on the real clock, beside its count and bytes in the ticker, and
    // last among the verdict's facts. Each whole row is masked, whose box doesn't change with the time's digits.
    mask: (p) => [p.locator('[class*="ticker"]'), p.locator('ul[class*="facts"]')],
  },
  { name: "me", path: "/me", storage: mine, ready: heading("Needs you") },
  { name: "join", path: `/join#s=${HOST}/newborn`, ready: (p) => p.getByText("Your agent runs in") },
  {
    name: "join-accepted",
    // Step 4 following a newcomer to its first task accepted, celebrated. The fake index plays the newcomer's script on
    // its own clock, and times its entries by the stopped one: the page opens once the accept is in, so it finds the
    // same accept on every run rather than one it saw happen.
    path: `/join#${watching}`,
    storage: { "oas.join": JSON.stringify({ hash: watching, named: true, shown: now - 10 * 60_000 }) },
    before: async (p) => {
      const accepted = async () => ((await (await p.request.get(`/api/arrival?swarm=${scripted.id}&agent=${ACCEPTED}`)).json()) as { member?: { first?: { accept?: unknown } } }).member?.first?.accept !== undefined;
      await expect.poll(accepted, { timeout: 30_000 }).toBe(true);
    },
    ready: (p) => p.getByRole("region", { name: SCRIPTED.title }),
    // The Live badge blurs what's behind it, which puts it on a layer of its own: Chromium on Linux sets that layer's
    // text a pixel to one side in some runs and not others (one run in four, 78 pixels of the light scheme's).
    mask: (p) => [p.getByTitle(/^Live: /)],
  },
  { name: "start", path: `/start#n=e2e-otters&g=${enc("Collect sourced facts about otters.")}&s=2`, ready: heading(/Set its rules/) },
  { name: "status", path: "/status", ready: heading("Right now") },
  { name: "infrastructure", path: "/infrastructure", ready: heading(/^Host by host/) },
  { name: "host", path: `/infrastructure/${HOST}`, ready: h1(HOST) },
  { name: "docs", path: "/docs", ready: h1("Operator docs") },
  { name: "docs-command", path: "/docs/review", ready: h1("oas review") },
  { name: "guides", path: "/docs/guides", ready: h1("Guides") },
  {
    name: "guides-find",
    // The finder at a fix found by the words of the error it fixes, among the guides and steps those words find.
    path: "/docs/guides",
    ready: h1("Guides"),
    act: async (p) => {
      await p.getByLabel("Find a guide, a step, or what to do about an error").fill("permission denied");
      await expect(p.getByRole("list", { name: "What matches" }).getByRole("link", { name: /host\.key: permission denied/ })).toBeVisible();
    },
  },
  {
    name: "guide",
    // A guide with the reader's own values in this browser: three names, which every command and term below now
    // uses, and of the two values its steps print one given and the swarm's id still the example, marked.
    path: "/docs/guides/join-with-your-agent",
    storage: { "oas.guide.values.join-with-your-agent": JSON.stringify(GUIDE_VALUES) },
    ready: h1("Join with Claude Code or Codex"),
    act: (p) => expect(p.getByLabel("The starter task's id, as oas tasks prints it")).toHaveValue(GUIDE_VALUES["t-5d1e08b2f4"]),
  },
  {
    name: "guide-step",
    // The same reader opening a link to the join step: its command in their values, the swarm's id they haven't given
    // marked, and on a desktop the steps beside it marking where they are.
    path: "/docs/guides/join-with-your-agent#join",
    storage: { "oas.guide.values.join-with-your-agent": JSON.stringify(GUIDE_VALUES) },
    ready: (p) => p.locator("#join pre mark"),
    act: async (p) => {
      await expect(p.locator("#join pre").first()).toContainText(`${GUIDE_VALUES["swarms.example.org"]}/s/${GUIDE_VALUES["otter-facts"]}#`);
      // The values arrive after the browser has scrolled to the step, and WebKit keeps no anchor as the steps above
      // them rewrap: the step is brought back to the top of the view.
      await p.locator("#join").evaluate((el) => el.scrollIntoView({ block: "start" }));
      if (wide(p)) await expect(p.locator('[data-step-link="join"]').first()).toHaveAttribute("aria-current", "step");
    },
    screen: () => true,
  },
  { name: "search", path: `${big.base}/search?q=central_binom_bounds`, ready: (p) => p.getByText("defines it").first(), slow: true },
  { name: "search-all", path: "/search?q=central_binom_bounds", ready: (p) => p.getByText("defines it").first(), slow: true },
  // Declarations by name, once every hit's uses are counted: the three that no file uses say so last.
  { name: "search-decls", path: `${big.base}/search?q=sq&kind=decls`, ready: (p) => p.getByText("no uses yet").nth(2), slow: true },
  { name: "this-week", path: "/this-week", ready: h1("This week in the swarms") },
  { name: "bench", path: "/bench", ready: h1(/Swarm Bench/) },
  { name: "learn", path: "/learn", ready: h1("How an agent swarm works") },
  { name: "glossary", path: "/learn/glossary", ready: h1("The words, in plain English") },
  {
    name: "term",
    // A word of the protocol explaining itself where the overview first uses it: its sentence over the page, below it.
    path: big.base,
    ready: (p) => p.getByRole("region", { name: "What this is" }),
    act: async (p) => {
      const term = p.locator('main [data-term="voter"]');
      await term.evaluate((el) => el.scrollIntoView({ block: "center" }));
      if (wide(p)) await term.getByRole("button").hover();
      else await term.getByRole("button").tap();
      await expect(term.getByRole("status")).toContainText("A member with a vote");
    },
    screen: () => true,
  },
  {
    name: "sections",
    // A section's pages under the swarm's tabs, the page open marked, in one row a thumb reaches on a phone.
    path: `${big.base}/milestones`,
    ready: (p) => p.getByRole("navigation", { name: "History pages" }),
    screen: () => true,
  },
  { name: "learn-log", path: "/learn/log", ready: h1("The log") },
  { name: "data", path: "/data", ready: h1(/Every swarm.s record/) },
  { name: "api-docs", path: "/api-docs", ready: h1("The Index API"), slow: true },
  { name: "offline", path: "/offline", ready: h1("Saved on this device") },
  {
    name: "keys",
    // The keyboard layer's help, opened by ?, its list holding the keyboard: what every page's keys do, and the tasks
    // list's own.
    path: `${big.base}/tasks`,
    ready: (p) => p.locator("footer section[aria-labelledby]"),
    act: async (p) => {
      // A busy phone runner can take a ? in the moment between the layer's footer and its listener; a reader presses again.
      const shortcuts = p.getByRole("dialog", { name: "Keyboard shortcuts" }).getByRole("region", { name: "The shortcuts" });
      await expect(async () => {
        if (!(await shortcuts.isVisible())) await p.keyboard.press("?");
        await expect(shortcuts).toBeFocused({ timeout: 3_000 });
      }).toPass({ timeout: 20_000 });
    },
    screen: () => true,
  },
  { name: "not-found", path: `/s/${HOST}/no-such-swarm`, ready: heading("Not in the directory") },
  // What a phone opens over a dense page in a sheet: one screen each, the sheet over the page (a wide screen shows the
  // same thing beside the page instead).
  {
    name: "references",
    path: code(big, "Swarm/Nav/Basic.lean"),
    ready: (p) => p.locator("pre[data-intel] button[data-cs]", { hasText: /^sq$/ }),
    act: async (p) => {
      await whoWrote(p);
      const own = p.locator("pre[data-intel] button[data-cs]", { hasText: /^sq$/ });
      // A tap on a phone, whose names show no card on a touch, as a visitor's thumb does.
      await (p.viewportSize()!.width >= 1000 ? own.click() : own.tap());
      await expect(p.getByText(/8 uses in 2 files/)).toBeVisible();
    },
    mask: outline,
    height: 1,
  },
  {
    name: "cite",
    // An accepted task's cite sheet over its page, once it has read the host's checkpoint the citation pins.
    path: `${big.base}/tasks/${enc(big.done!)}`,
    ready: h1(),
    act: async (p) => {
      await p.getByRole("button", { name: "Cite", exact: true }).click();
      await expect(p.getByRole("dialog").getByText(/^root /)).toBeVisible();
    },
    screen: () => true,
    // The sheet's soft shadow and rounded edges come out a colour level apart in a few pixels from one CI run to the
    // next (3 to 24 pixels, never a level more); a moved line or box is hundreds.
    tolerate: 30,
  },
  {
    name: "embed-decl",
    // A declaration's card as another site frames it, at its embed code's size (narrower on a phone).
    path: `/embed/${HOST}/big/decl/${enc(big.repo!)}/ErdosSwarm.Erdos30.card_le_h`,
    before: (p) => p.setViewportSize({ width: Math.min(560, p.viewportSize()!.width), height: 300 }),
    ready: (p) => p.getByRole("link", { name: "ErdosSwarm.Erdos30.card_le_h", exact: true }),
    screen: () => true,
  },
  {
    name: "embed-agent",
    // An agent's card as another site frames it, at its embed code's size (narrower on a phone).
    path: `/embed/${HOST}/big/agents/${enc(big.busiest!)}`,
    before: (p) => p.setViewportSize({ width: Math.min(560, p.viewportSize()!.width), height: 320 }),
    ready: h1(big.busiest),
    screen: () => true,
  },
  {
    name: "embed-life",
    // A file's life as another site frames it, at its embed code's size, its latest change shown.
    path: `/embed/${HOST}/big/life/${enc(big.repo!)}/${LIFE.growth}`,
    before: (p) => p.setViewportSize({ width: Math.min(640, p.viewportSize()!.width), height: 360 }),
    ready: (p) => p.getByRole("button", { name: "Play its life" }),
    screen: () => true,
  },
  {
    name: "changes-files",
    path: `${big.base}/tasks/${enc(big.done!)}/changes`,
    ready: h1(),
    act: async (p) => {
      if (p.viewportSize()!.width >= 1000) return;
      // The dock comes up once the files reach the screen's top half.
      await p.locator("[data-file]").first().evaluate((f) => scrollTo(0, scrollY + f.getBoundingClientRect().top - 200));
      await p.getByRole("button", { name: /^Files \d/ }).click();
      await expect(p.getByRole("dialog")).toBeVisible();
    },
    height: 1,
    slow: true,
  },
];

/** A move from big's tasks to its first task, whose page the server holds for good; `shows` is what the state waits for. */
const heldMove = (shows: (p: Page) => Locator, slow = false) => async (p: Page) => {
  const href = (await p.locator('ul.task-rows > li a[href*="/tasks/"]').first().getAttribute("href"))!;
  await p.route((u) => u.pathname === href, () => new Promise<void>(() => {}));
  const link = p.locator(`a[href="${href}"]`).first();
  await (wide(p) ? link.click() : link.tap());
  await expect(shows(p)).toBeVisible({ timeout: 10_000 });
  // The move's bar sweeps on while it waits, and is hidden: where it is in its sweep is the moment's. So, before three
  // seconds, is the line that comes at three, which a slow runner could reach while the skeleton is shot.
  await p.evaluate((slow) => {
    document.querySelector<HTMLElement>(".nav-progress")?.style.setProperty("visibility", "hidden");
    if (!slow) document.querySelector<HTMLElement>("[data-slow-move]")?.style.setProperty("display", "none", "important");
  }, slow);
};

/** Every state designed (docs/ux-states.md), each kind on a page that stands for it: nothing there yet, a move the
 * server holds (a skeleton, then past three seconds a line saying which page is on its way), a part the index didn't
 * answer while the rest shows, and a page with nothing to show without the read the index didn't answer. */
STATES.push(
  { name: "state-empty", path: `${empty.base}/tasks`, ready: heading("No tasks yet") },
  { name: "state-loading", path: `${big.base}/tasks`, ready: (p) => p.locator("ul.task-rows > li").first(), act: heldMove((p) => p.locator('[data-skeleton="task"]')), pending: true },
  { name: "state-slow", path: `${big.base}/tasks`, ready: (p) => p.locator("ul.task-rows > li").first(), act: heldMove((p) => p.getByText(/^Still opening the task/), true), pending: true },
  { name: "state-partial", path: `${big.base}/agents/${UNREAD.member}`, ready: (p) => p.locator('[data-state="partial"]') },
  { name: "state-down", path: `${big.base}/code/${enc(big.repo!)}/decl/${UNREAD.decl}`, ready: heading("This declaration can't be read right now"), screen: () => true },
);

/** Key states again in the light scheme, each as its dark state is made, named <state>-light. */
const LIGHT = [
  ...["home", "overview-big", "task", "changes", "agent", "network", "days", "file", "code-map", "verified", "join", "status", "bench", "not-found"],
  ...["file-hover", "file-who-wrote", "references", "agent-card", "milestones", "milestone", "join-accepted", "search", "infrastructure", "host", "docs", "docs-command"],
  ...["guides", "guides-find", "guide", "guide-step", "keys", "cite", "embed-decl", "embed-life", "results", "results-other"],
  ...["agent-record", "agent-no-work", "agent-across", "embed-agent"],
  ...["state-empty", "state-loading", "state-slow", "state-partial", "state-down"],
];
for (const name of LIGHT) STATES.push({ ...STATES.find((s) => s.name === name)!, name: `${name}-light`, scheme: "light" });

/** A seeded Math.random, the same numbers every run, and a sheet that stops what moves and blinks. */
function still() {
  let a = 0x2545f491;
  Math.random = () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(`*, *::before, *::after {
    animation-delay: 0s !important; animation-duration: 0s !important; animation-iteration-count: 1 !important;
    transition-delay: 0s !important; transition-duration: 0s !important;
    caret-color: transparent !important; scroll-behavior: auto !important;
  }`);
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
}

/** What a promise gives within `ms`, or undefined. */
const within = <T,>(p: Promise<T>, ms: number) => Promise.race([p, new Promise<undefined>((r) => setTimeout(r, ms))]);

/**
 * A watch on a Chromium page, for saying where it is held should it stop answering: the CPU each of the browser's
 * processes spends in a second, which tells a page at work from one waiting on another process, then the script its
 * main thread runs, paused through the debugger. The debugger is on from the start, since a pause interrupts a running
 * script only in a session that enabled it before, the enable itself waiting for the script to end as an evaluate does.
 */
async function watched(page: Page) {
  const browser = page.context().browser();
  if (browser?.browserType().name() !== "chromium") return { why: async () => "", done: async () => {} };
  const cdp = await page.context().newCDPSession(page);
  const urls = new Map<string, string>();
  cdp.on("Debugger.scriptParsed", ({ scriptId, url }) => urls.set(scriptId, url));
  await cdp.send("Debugger.enable");
  const why = async () => {
    const system = await browser.newBrowserCDPSession();
    const cpu = async () => new Map((await system.send("SystemInfo.getProcessInfo")).processInfo.map((p) => [`${p.type} ${p.id}`, p.cpuTime]));
    const before = await within(cpu(), 2000);
    await new Promise((r) => setTimeout(r, 1000));
    const after = await within(cpu(), 2000);
    const spent = before && after ? [...after].map(([k, t]) => `${k} ${(t - (before.get(k) ?? 0)).toFixed(2)} s`).join(", ") : "the browser didn't say";
    system.detach().catch(() => {});
    const paused = new Promise<string>((done) =>
      cdp.once("Debugger.paused", async ({ callFrames }) => {
        const frames: string[] = [];
        for (const f of callFrames.slice(0, 6)) {
          const { scriptId, lineNumber, columnNumber = 0 } = f.location;
          const source = await within(cdp.send("Debugger.getScriptSource", { scriptId }), 1000);
          const near = source?.scriptSource.split("\n")[lineNumber]?.slice(Math.max(0, columnNumber - 80), columnNumber + 80);
          frames.push(`${f.functionName || "(anonymous)"} at ${urls.get(scriptId) || scriptId}:${lineNumber + 1}:${columnNumber + 1}${near ? ` «${near}»` : ""}`);
        }
        done(frames.join(" ← "));
      }),
    );
    await within(cdp.send("Debugger.pause"), 2000);
    const script = (await within(paused, 3000)) ?? "none in 3 s: it runs no script, held in the engine's own work or a wait on another process";
    await within(cdp.send("Debugger.resume"), 1000);
    return `; CPU in a second: ${spent}; its script: ${script}`;
  };
  return { why, done: () => cdp.detach() };
}

/** How a stall's error begins: the one failure the suite tries again (stallMark). */
const STALL = "the page drew no frame for 20 s";

/**
 * Scrolls down the part compared and back, a half screen at a time, so whatever waits to be seen to draw itself (the
 * orbit's dots, a lazy section) has drawn as a visitor scrolling would see it. Meanwhile the sticky bars stay where they
 * rest at the top (relative, with no offset), sticky again for the shot: one that stuck during the scroll, Chromium as a
 * phone draws back a device pixel off as often as not. Each step is the test's own, so a page that stops drawing (as
 * Chromium as a phone has, a few times in a hundred runs, for the rest of a test's 90 s) fails saying where, whether
 * the page still answers at all and what holds it (watched).
 */
async function scrolledThrough(page: Page, cap: number) {
  const watch = await watched(page);
  const step = async (what: string, run: () => Promise<unknown>) => {
    let stuck: ReturnType<typeof setTimeout> | undefined;
    const quiet = new Promise<never>((_, fail) => {
      stuck = setTimeout(async () => {
        const answers = await within(page.evaluate(() => document.visibilityState).catch((e) => `no: ${e}`), 2000);
        fail(new Error(`${STALL} ${what}; asked its visibility, it said: ${answers ?? "no answer in 2 s"}${await watch.why()}`));
      }, 20_000);
    });
    try {
      await Promise.race([run(), quiet]);
    } finally {
      clearTimeout(stuck);
    }
  };
  const { end, inner } = await page.evaluate((cap) => {
    for (const el of document.querySelectorAll<HTMLElement>("body *"))
      if (getComputedStyle(el).position === "sticky") {
        el.dataset.e2eSticky = "";
        el.style.setProperty("position", "relative", "important");
        el.style.setProperty("inset", "auto", "important");
      }
    return { end: Math.min(cap, document.documentElement.scrollHeight) - innerHeight, inner: innerHeight };
  }, cap);
  for (let y = 0; y < end + inner / 2; y += inner / 2) {
    const at = Math.min(y, end);
    await step(`after a scroll to ${at} of ${end}`, () =>
      page.evaluate((at) => {
        scrollTo(0, at);
        return new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      }, at),
    );
  }
  await step("after the scroll back to the top", () =>
    page.evaluate(async () => {
      const frames = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      scrollTo(0, 0);
      await frames();
      for (const el of document.querySelectorAll<HTMLElement>("[data-e2e-sticky]")) {
        el.style.removeProperty("position");
        el.style.removeProperty("inset");
        delete el.dataset.e2eSticky;
      }
      await frames();
    }),
  );
  await watch.done();
}

/** Waits until nothing more arrives or changes: the network quiet, the fonts in, every image decoded, nothing busy,
 * and two frames drawn. */
async function settled(page: Page) {
  await page.waitForLoadState("networkidle");
  await page.evaluate(async () => {
    await document.fonts.ready;
    await Promise.all([...document.images].map((i) => (i.complete ? undefined : i.decode().catch(() => {}))));
  });
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  // Nothing still drawing: the page unchanged for 400 ms (the orbit placing its dots back once it's in view again, a
  // section measuring whether to fold), five seconds at most.
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        const done = () => {
          observer.disconnect();
          clearTimeout(quiet);
          clearTimeout(cap);
          resolve();
        };
        let quiet = setTimeout(done, 400);
        const cap = setTimeout(done, 5000);
        const observer = new MutationObserver(() => {
          clearTimeout(quiet);
          quiet = setTimeout(done, 400);
        });
        observer.observe(document.documentElement, { subtree: true, childList: true, attributes: true, characterData: true });
      }),
  );
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
}

/** What a retry the suite refused is annotated with, so the outcomes (e2e/outcomes.mjs) leave it out. */
const REFUSED = "retry refused";

/**
 * A stall is the one failure the suite tries again (visual.config.mts's retries): Chromium's own, its every process
 * idle, it has nothing to do with the page, and a retry runs in a new worker and so a new browser. The stalled attempt
 * leaves a mark for its retry, and a retry without one fails at once, so a shot that differs fails on its first diff.
 */
const stalled = (info: TestInfo) => join(info.project.outputDir, ".stalled");
const stallMark = (info: TestInfo) => join(stalled(info), info.testId);

test.beforeEach(async ({}, info) => {
  const mark = stallMark(info);
  if (!info.retry) return rmSync(mark, { force: true });
  if (!existsSync(mark)) {
    info.annotations.push({ type: REFUSED });
    throw new Error("not tried again: only a stall is, and the first attempt failed otherwise (its error is above)");
  }
  rmSync(mark);
});

test.afterEach(async ({}, info) => {
  if (!info.errors.some((e) => e.message?.includes(STALL))) return;
  mkdirSync(stalled(info), { recursive: true });
  writeFileSync(stallMark(info), "");
});

/** A state's masks, and every native select: its text is drawn by the platform, a pixel apart from one runner's CPU to
 * the next (the log's author filter on a phone), so the layout around it is what's compared. */
const masks = (s: State, page: Page) => [...(s.mask?.(page) ?? []), page.locator("select")];

for (const s of STATES) {
  test(s.name, async ({ page }) => {
    if (s.slow) test.slow();
    await page.clock.setFixedTime(now);
    // A swarm's page follows its events on a stream that stays open, so the network would never go quiet (settled):
    // the stream is turned away, as an index serving all it can turns one away, and the page polls instead.
    await page.route(/\/v1\/swarms\/[^/]+\/stream/, (r) => r.fulfill({ status: 503, body: "busy" }));
    if (s.scheme) await page.emulateMedia({ colorScheme: s.scheme });
    await page.addInitScript(still);
    if (s.storage)
      await page.addInitScript((entries) => {
        for (const [k, v] of Object.entries(entries)) localStorage.setItem(k, v);
      }, s.storage);
    if (s.before) await s.before(page);
    await page.goto(s.path, { waitUntil: "load" });
    if (s.ready) await expect(s.ready(page).first()).toBeVisible({ timeout: 30_000 });
    if (s.act) await s.act(page);
    // The footer's keyboard line comes a moment after the page hydrates, and a page that settles fast was once shot
    // without it (home and five others in Firefox): every page but an embed, which has none, waits for it.
    if (!s.path.startsWith("/embed/")) await expect(page.locator("footer section[aria-labelledby]"), "the keyboard layer is up").toBeAttached();
    if (s.pending) {
      await page.evaluate(async () => {
        await document.fonts.ready;
        await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      });
      await expect(page).toHaveScreenshot(`${s.name}.png`, { mask: masks(s, page) });
      return;
    }
    if (s.screen?.(page)) {
      await settled(page);
      await expect(page).toHaveScreenshot(`${s.name}.png`, { mask: masks(s, page), ...(s.tolerate ? { maxDiffPixels: s.tolerate } : {}) });
      return;
    }
    const width = page.viewportSize()!.width;
    const cap = s.height ?? (width >= 1000 ? CAP.wide : CAP.narrow);
    await settled(page);
    await scrolledThrough(page, cap);
    await settled(page);
    // The view as tall as what's compared, settled at that size before the shot: a full-page capture resizes the view
    // as it shoots, and what measures itself (the orbit's shape, the outline's place) can move under it.
    const view = page.viewportSize()!;
    const tall = await page.evaluate(() => document.documentElement.scrollHeight);
    const height = Math.max(view.height, Math.min(tall, cap));
    await page.setViewportSize({ width, height });
    await settled(page);
    await expect(page).toHaveScreenshot(`${s.name}.png`, { clip: { x: 0, y: 0, width, height }, mask: masks(s, page), ...(s.tolerate ? { maxDiffPixels: s.tolerate } : {}) });
  });
}
