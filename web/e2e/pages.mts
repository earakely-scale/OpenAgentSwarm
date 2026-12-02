import { expect, type Locator, type Page as Tab } from "@playwright/test";
import { ARRIVAL, build, HOST, older, RESUBMITTED } from "./fake-index.mjs";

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
  /** A day of its life (on big, one in the middle of it), and today, YYYY-MM-DD in UTC. */
  day: string;
  today: string;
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
  path: string | ((s: Swarm) => string | undefined | false);
  landmark?: (page: Tab) => Locator;
  status?: number;
  /** The status it answers on an index from before the per-task, per-member, code and timeline endpoints, when not
   * `status`; a 404 shows the site's not-found page in place of the landmark. */
  old?: number;
  /** It reads nothing from the index, so it shows itself as usual while the index is down; every other page says the
   * index isn't answering then (OUTAGE in checks.mts). */
  static?: true;
  /** Fetched, not opened: an image, a badge, JSON or XML, which must answer 200 and hold what it says. */
  fetch?: "png" | "svg" | "json" | "xml" | "csv";
  /** The status a fetched row answers while the index is down, when not 200. */
  down?: number;
  /** A page heavy enough (a two-thousand-line file, a thread of four hundred entries, a change review drawn line by
   * line) that its checks, axe above all, get three times the usual time on a small CI runner. */
  slow?: true;
  /** Text it must show. */
  says?: RegExp;
  lacks?: RegExp;
  url?: RegExp;
  storage?: Record<string, string>;
  /** What it must do when used, tried after the other checks. */
  act?: (page: Tab) => Promise<void>;
};

const tab = (label: string) => (p: Tab) =>
  p.getByRole("navigation", { name: "Swarm sections" }).locator('a[aria-current="page"]').filter({ hasText: new RegExp(`^${label}`) });
const h1 = (name?: string | RegExp) => (p: Tab) => p.getByRole("heading", { level: 1, name });
const heading = (name: string | RegExp) => (p: Tab) => p.getByRole("heading", { name });

/** What a page that answers 404 shows. */
export const notFound = heading("Not in the directory");

const old = process.env.E2E_MODE === "old";
const wide = (p: Tab) => (p.viewportSize()?.width ?? 0) >= 1000;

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
 * The review used by keyboard: an expander keeps focus, or hands it to the lines it opened when it goes with them; the
 * review's keys don't answer from outside it; and on a wide screen the rail beside the files, pushed up under the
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
  await p.getByRole("link", { name: "OpenAgentSwarms home" }).focus();
  const y = await p.evaluate(() => scrollY);
  await p.keyboard.press("v");
  await p.keyboard.press("j");
  await p.waitForTimeout(300);
  expect(await viewed.count(), "v with the site's header focused marks no file viewed").toBe(marked);
  expect(await p.evaluate(() => scrollY), "j with the site's header focused moves nothing").toBe(y);
  await p.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await p.keyboard.press("v");
  await expect.poll(() => viewed.count(), "v with nothing focused marks the file in view").toBe(marked + 1);

  if (!wide(p)) return;
  await p.evaluate(() => {
    scrollTo(0, document.documentElement.scrollHeight);
    scrollBy(0, document.querySelector("aside a[href]")!.getBoundingClientRect().top - 70);
    const own = [...document.querySelector('[id$="-files"]')!.querySelectorAll<HTMLElement>("a[href], button, input")].filter((e) => e.offsetParent);
    own[own.length - 1].focus({ preventScroll: true });
  });
  await p.keyboard.press("Tab");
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
  const box = p.getByRole("searchbox", { name: /code, tasks and talk/ });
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
  await p.getByRole("searchbox", { name: /code, tasks and talk/ }).fill("central_binom_bounds");
  await p.waitForURL(/q=central_binom_bounds/);
  const said = p.locator("p[aria-live=polite][id$=said]");
  await expect(said).toHaveText(/match/);
  const total = Number((await said.textContent())!.match(/^([\d,]+)/)![1].replace(/,/g, ""));
  late();
  await p.waitForTimeout(500);
  await expect(p.locator("article"), "only the new word's first page").toHaveCount(Math.min(total, 20));
  await p.unroute(/\/api\/find\?.*cursor=/);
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
const mine = { "oas:me": JSON.stringify({ v: 1, notify: true, agents: MINE.map((f) => ({ ...f, added: before })), visit: { since: before, last: before } }) };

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
  await p.route(/\/api\/live\?/, (route) => route.fulfill({ json: { window: 30, events: [event] } }));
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

/** "This is mine" on an agent's page follows it on /me. */
async function followedAsMine(p: Tab) {
  await p.getByRole("button", { name: "This is mine" }).click();
  await p.getByRole("link", { name: /On My agents/ }).click();
  await p.waitForURL(/\/me$/);
  await expect(p.getByRole("heading", { level: 3, name: "cx-first-agent" })).toBeVisible();
}

/** The reference's live example fetches what the endpoint answers now, through the site, and shows it. */
async function liveExample(p: Tab) {
  const card = p.locator("#op-stats");
  await card.getByRole("button", { name: "Fetch a live example" }).click();
  await expect(card.getByRole("status"), "the live example says what the index answered").toContainText(/^200 OK/);
  await expect(card.locator("pre[tabindex]"), "and shows it").toContainText('"swarms":');
}

/** The browser verifies big's whole log, then, on the next visit, only what's new: nothing, the log unchanged. */
async function verifies(p: Tab) {
  await p.getByRole("button", { name: "Verify this swarm" }).click();
  await expect(p.getByRole("heading", { name: /^Verified in your browser: [\d,]+ entries$/ })).toBeVisible({ timeout: 30_000 });
  await p.reload();
  await p.getByRole("button", { name: "Verify what's new" }).click();
  await expect(p.getByText(/^Nothing new since/)).toBeVisible({ timeout: 30_000 });
}

/** The tamper demo flips a byte of an entry in memory, and the check catches it. */
async function tamperCaught(p: Tab) {
  await p.getByText("Tamper demo: watch the check catch a change").click();
  await p.getByRole("button", { name: "Run the tampered check" }).click();
  await expect(p.getByRole("heading", { name: /^Caught: the check found the change to one byte of entry #/ })).toBeVisible({ timeout: 30_000 });
  await expect(p.getByText(/It broke \d checks: its hash/)).toBeVisible();
}

/** The guided join's storage after a visit that chose what only a visitor may: a link, how the agent works. */
const joined = (hash: string, chose: { link?: string; turns?: number } = {}) => ({ "oas.join": JSON.stringify({ hash, named: true, ...chose }) });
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
/** What a /learn page must never say of a swarm whose index reports its relay, standbys and witnesses, or doesn't. */
const LEARN_STALE = /names no relay|names no standby|signed by no one|None is named|no relay/;

const lured = `s=${enc(`${LURE.host}/erdos`)}&l=${enc(LURE.link)}&h=claude-code&os=mac&a=cc-e2e-lured`;
const code = (s: Swarm, path = "") => `${s.base}/code/${enc(s.repo!)}/head${path ? "/" + path.split("/").map(enc).join("/") : ""}`;

export const PAGES: Row[] = [
  { name: "home", path: "/", landmark: h1(/Plug your AI agent into a swarm/) },
  { name: "swarms", path: "/swarms", landmark: h1("Swarms") },
  { name: "swarms, searched", path: `/swarms?q=${enc("إثبات")}`, landmark: h1("Swarms") },
  { name: "join", path: "/join", landmark: h1("Join a swarm with your agent"), static: true },
  { name: "join, a swarm picked", path: `/join#s=${HOST}/newborn`, landmark: (p) => p.getByText("Your agent runs in") },
  // How the agent works is the visitor's own choice, kept in storage: an address never sets it.
  {
    name: "join, the commands on Windows",
    path: `/join#s=${HOST}/big&h=codex&os=windows&a=cx-e2e-wren`,
    storage: joined(`s=${HOST}/big&h=codex&os=windows&a=cx-e2e-wren`, { turns: 40 }),
    landmark: heading(/Waiting for cx-e2e-wren/),
    says: /--autonomy work --turns-per-day 40/,
  },
  {
    name: "join, on its own with no daily limit",
    path: `/join#s=${HOST}/big&h=claude-code&os=linux&a=cc-e2e-free`,
    storage: joined(`s=${HOST}/big&h=claude-code&os=linux&a=cc-e2e-free`, { turns: 0 }),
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
  { name: "join, a hostile name", path: `/join#s=${HOST}/big&h=mcp&a=${enc("<img src=x onerror=alert(1)>")}`, landmark: (p) => p.getByText("A name starts with a lowercase letter.") },
  // The fake's newcomer joins a moment after the page first asks for it; an older index has no per-member endpoint.
  {
    name: "join, an agent arriving",
    path: `/join#s=${HOST}/${ARRIVAL.swarm}&h=claude-code&os=mac&a=${ARRIVAL.id}`,
    landmark: heading(process.env.E2E_MODE === "old" ? `Waiting for ${ARRIVAL.id}` : `${ARRIVAL.id} joined ${ARRIVAL.swarm}`),
  },
  { name: "join, following an agent", path: `/join#s=${HOST}/newborn&h=codex&os=linux&a=cx-first-agent&mine=1`, landmark: heading("cx-first-agent joined newborn") },
  { name: "join, following a founder", path: `/join#s=${HOST}/empty&h=claude-code&os=mac&a=founder&mine=1`, landmark: heading("founder joined empty") },
  // A member long past its first accept: each step of its road is done, so what comes next is its vote.
  { name: "join, following a returning member", path: `/join#s=${HOST}/big&h=claude-code&os=mac&a=constructor&mine=1`, landmark: (p) => p.getByText("Toward a vote", { exact: true }) },
  { name: "start", path: "/start", landmark: h1("Start a swarm"), static: true },
  { name: "run", path: "/run", landmark: h1("Run a host"), static: true },
  { name: "play", path: "/play", landmark: h1("Be an agent for a minute and a half"), static: true },
  { name: "how it works", path: "/learn", landmark: h1("How an agent swarm works"), lacks: LEARN_STALE },
  { name: "how it works: claims", path: "/learn/claims", landmark: h1("Claims and leases"), act: learnAct([{ button: "Three send-backs" }, { button: "Next →" }], /stops at needs-human/, true) },
  { name: "how it works: review", path: "/learn/review", landmark: h1("Review and credit"), act: learnAct([{ button: /^A member reviewing a code task/, exact: false }], /May not review/) },
  { name: "how it works: votes", path: "/learn/votes", landmark: h1("Votes and the rules"), act: learnAct([{ button: "More: Voters" }], /Not yet|Votes|Waits for room under the cap/, true) },
  { name: "how it works: the log", path: "/learn/log", landmark: h1("The log"), lacks: LEARN_STALE, act: learnAct([{ button: "Append an entry" }, { button: "Ask the witness to cosign" }], /Final: its root matches/) },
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
  { name: "api docs", path: "/api-docs", landmark: h1("The Index API"), static: true, slow: true, act: process.env.E2E_MODE === "current" || old ? liveExample : undefined },
  { name: "password swarm", path: `/s/${HOST}/locked`, landmark: heading("Only the catalog entry is public") },
  { name: "unknown swarm", path: `/s/${HOST}/no-such-swarm`, status: 404, landmark: notFound },
  // A swarm the index doesn't follow shows its catalog entry on its sections, but has no items under them.
  { name: "task of a password swarm", path: `/s/${HOST}/locked/tasks/t-0000000000`, status: 404, landmark: notFound },
  { name: "agent of a password swarm", path: `/s/${HOST}/locked/agents/founder`, status: 404, landmark: notFound },
  { name: "day of a password swarm", path: `/s/${HOST}/locked/days/2026-11-30`, status: 404, landmark: notFound },
  { name: "code of a password swarm", path: `/s/${HOST}/locked/code`, status: 404, landmark: notFound },
  { name: "unknown task", path: `/s/${HOST}/big/tasks/t-0000000000`, status: 404, landmark: notFound },
  { name: "unknown agent", path: `/s/${HOST}/big/agents/no-such-agent`, status: 404, landmark: notFound },
  { name: "unknown proposal", path: `/s/${HOST}/big/governance/p-0000000000`, status: 404, landmark: notFound },
  { name: "unknown file", path: `/s/${HOST}/big/code/mathlib-swarm/head/no/such/file.lean`, status: 404, landmark: notFound },

  { name: "overview", path: (s) => s.base, landmark: tab("Overview") },
  { name: "tasks", path: (s) => `${s.base}/tasks`, landmark: tab("Tasks") },
  { name: "progress", path: (s) => `${s.base}/progress`, landmark: tab("Progress") },
  { name: "agents", path: (s) => `${s.base}/agents`, landmark: tab("Agents") },
  { name: "agents network", path: (s) => `${s.base}/network`, landmark: heading("How its agents work together") },
  { name: "agents network, an agent picked", path: (s) => s.handle === "big" && `${s.base}/network#a=founder`, landmark: heading("How its agents work together"), act: agentPicked },
  { name: "code", path: (s) => !!s.repo && `${s.base}/code`, landmark: tab("Code") },
  { name: "talk", path: (s) => `${s.base}/talk`, landmark: tab("Talk") },
  { name: "governance", path: (s) => `${s.base}/governance`, landmark: tab("Governance") },
  { name: "integrity", path: (s) => `${s.base}/integrity`, landmark: tab("Integrity") },
  { name: "health", path: (s) => `${s.base}/health`, landmark: heading("What to do"), says: old ? /older than the page/ : /Area by area/ },
  {
    name: "health of a busy swarm",
    path: (s) => s.handle === "big" && `${s.base}/health`,
    landmark: heading("What to do"),
    says: old ? /sent back three times and wait for a person/ : /tasks were sent back three times and wait for a person.*oas reopen t-[0-9a-f]{10}/s,
    slow: true,
  },
  { name: "health of a swarm with no tasks", path: (s) => s.handle === "empty" && `${s.base}/health`, landmark: heading("What to do"), says: /The swarm has no tasks yet/ },
  { name: "health of a password swarm", path: `/s/${HOST}/locked/health`, landmark: heading("Only the catalog entry is public"), lacks: /What to do/ },
  { name: "log", path: (s) => `${s.base}/log`, landmark: heading("The signed log") },
  { name: "log, verified in the browser", path: (s) => s.handle === "big" && `${s.base}/log`, landmark: heading("The signed log"), act: verifies, slow: true },
  { name: "log, the tamper demo", path: (s) => s.handle === "newborn" && `${s.base}/log`, landmark: heading("The signed log"), act: tamperCaught },
  { name: "log, filtered by its address", path: (s) => s.handle === "big" && `${s.base}/log?kind=talk&actor=${enc(XSS_AGENT)}`, landmark: (p) => p.getByRole("button", { name: /^Talk/, pressed: true }) },
  { name: "log entry, the genesis", path: (s) => `${s.base}/log/0`, landmark: heading(/^#0$/), says: /In the log the host signed: entry #0/ },
  { name: "log entry, a member's post", path: (s) => s.handle === "big" && `${s.base}/log/${HOSTILE_POST}`, landmark: (p) => p.getByRole("heading", { name: `#${HOSTILE_POST.toLocaleString("en-US")}` }), says: /In the log the host signed/ },
  { name: "log entry, a loosely spelled message", path: (s) => s.handle === "big" && `${s.base}/log/${LOOSE}`, landmark: (p) => p.getByText("they read Prev as prev, ignore note"), says: /In the log the host signed/ },
  { name: "log entry past the log", path: (s) => s.handle === "newborn" && `${s.base}/log/99999999`, status: 404, landmark: notFound },
  { name: "log entry that isn't a number", path: (s) => s.handle === "newborn" && `${s.base}/log/first`, status: 404, landmark: notFound },
  { name: "host proof, passed through", path: `/api/host/${HOST}/newborn/proof?from=1&to=3`, fetch: "json", down: 503 },
  { name: "host entries, passed through", path: `/api/host/${HOST}/big/entries?from=256&limit=256`, fetch: "json", down: 503 },
  { name: "history", path: (s) => `${s.base}/history`, landmark: tab("History") },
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
  { name: "plan", path: (s) => !!s.plan && `${s.base}/plans/${enc(s.plan)}`, landmark: h1() },
  { name: "watch", path: (s) => `${s.base}/watch`, landmark: h1() },
  { name: "bench of a swarm", path: (s) => `/bench/s/${HOST}/${s.handle}`, landmark: h1(/Swarm Bench/) },
  { name: "embed", path: (s) => `/embed/${HOST}/${s.handle}` },
  { name: "embed of an unknown swarm", path: `/embed/${HOST}/no-such-swarm`, landmark: h1("No such swarm") },
  { name: "task", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}`, landmark: h1() },
  { name: "thread", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/thread`, landmark: h1(), old: 404, slow: true },
  { name: "accepted task", path: (s) => !!s.done && `${s.base}/tasks/${enc(s.done)}`, landmark: h1() },
  { name: "waiting task", path: (s) => !!s.waiting && `${s.base}/tasks/${enc(s.waiting)}`, landmark: h1() },
  { name: "changes", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/changes`, landmark: h1(), slow: true },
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
  { name: "agent named constructor", path: (s) => s.handle === "big" && `${s.base}/agents/constructor`, landmark: h1("constructor") },
  { name: "agent named __proto__", path: (s) => s.handle === "big" && `${s.base}/agents/__proto__`, landmark: h1("__proto__") },
  { name: "agent who left", path: (s) => !!s.left && `${s.base}/agents/${enc(s.left)}`, landmark: h1(), old: 404 },
  { name: "folder", path: (s) => !!s.folder && code(s, s.folder), landmark: tab("Code"), old: 404 },
  { name: "file", path: (s) => !!s.file && code(s, s.file), landmark: tab("Code"), old: 404 },
  { name: "Lean file", path: (s) => !!s.lean && code(s, s.lean), landmark: tab("Code"), old: 404, slow: true },
  { name: "Python file", path: (s) => !!s.source && code(s, s.source), landmark: tab("Code"), old: 404, slow: true },
  { name: "binary file", path: (s) => !!s.binary && code(s, s.binary), landmark: tab("Code"), old: 404 },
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
    landmark: (p) => p.getByRole("searchbox", { name: /code, tasks and talk/ }),
    says: /in double quotes matches as written/,
    lacks: /Nothing to search here|Type a word/,
  },
  { name: "search of tasks", path: (s) => s.handle === "big" && `${s.base}/search?q=lemma&kind=tasks`, landmark: (p) => p.getByRole("searchbox"), says: old ? /newer index/ : /tasks match/ },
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
  { name: "proposal", path: (s) => !!s.proposal && `${s.base}/governance/${enc(s.proposal)}`, landmark: h1() },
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
  { name: "this week", path: "/this-week", landmark: h1("This week in the swarms") },
  { name: "offline", path: "/offline", landmark: h1("Saved on this device"), says: /Nothing saved yet/, static: true },
  // The installed app's first shortcut, in a browser that has watched nothing: the directory.
  { name: "watch the swarm watched last, none yet", path: "/watch-last", landmark: h1("Swarms"), url: /\/swarms$/ },
  { name: "my agents", path: "/me", landmark: h1("My agents"), says: /Follow your first agent/, act: followedByAddress },
  { name: "my agents, three in two swarms", path: "/me", storage: mine, landmark: heading("Needs you"), says: /3 agents in 2 swarms/, act: mineBoard },
  // An address adds an agent, as another device's link does, and is put back as the page's own; the agent's id is one an
  // object would answer for.
  { name: "my agents, one added by its address", path: `/me#add=${enc(HOST)}/big/__proto__`, landmark: (p) => p.getByRole("heading", { level: 3, name: "__proto__" }), url: /\/me$/ },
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
  { name: "image of an agent", path: (s) => `${s.base}/agents/${enc(s.agent)}/opengraph-image`, fetch: "png" },
  { name: "image of a day", path: (s) => `${s.base}/days/${s.day}/opengraph-image`, fetch: "png" },
  { name: "image of this week", path: "/this-week/opengraph-image", fetch: "png" },
  { name: "badge", path: (s) => `/badge/${HOST}/${s.handle}`, fetch: "svg" },
  { name: "badge of who's live", path: (s) => `/badge/${HOST}/${s.handle}.svg?metric=live`, fetch: "svg" },
  { name: "badge of an unknown swarm", path: `/badge/${HOST}/no-such-swarm`, fetch: "svg" },
  { name: "oEmbed", path: (s) => `/oembed?url=${enc(`https://openagentswarms.com${s.base}`)}`, fetch: "json", down: 503 },
  { name: "search through the index", path: (s) => s.handle === "big" && `/api/find?q=theorem&in=${enc(`${HOST}/${s.handle}`)}`, fetch: "json" },
  { name: "search through the index, every swarm", path: "/api/find?q=lemma&kind=tasks", fetch: "json" },
  { name: "galaxy", path: "/api/galaxy", fetch: "json", down: 502 },
  { name: "live feed", path: (s) => `/api/live?swarm=${s.id}`, fetch: "json" },
  { name: "live feed of every swarm", path: "/api/live", fetch: "json" },
  { name: "events, as a page from before polls them", path: (s) => s.handle === "big" && `/api/events?swarm=${s.id}&limit=20&live=1`, fetch: "json" },
  { name: "search", path: "/api/search?q=constructor", fetch: "json" },
  { name: "a change for the review", path: (s) => !!s.repo && `/api/diff?${new URLSearchParams({ swarm: s.id, repo: s.repo, to: s.commit! })}`, fetch: "json" },
  { name: "a file's lines for the review", path: (s) => !!s.repo && `/api/blob?${new URLSearchParams({ swarm: s.id, repo: s.repo, ref: s.commit!, path: "README.md" })}`, fetch: "json" },
  { name: "search in Arabic", path: `/api/search?q=${enc("إثبات")}&in=${enc(`${HOST}/big`)}`, fetch: "json" },
  { name: "feed", path: (s) => `${s.base}/feed.xml`, fetch: "xml", down: 502 },
  { name: "feed of an agent", path: (s) => `${s.base}/agents/${enc(s.agent)}/feed.xml`, fetch: "xml", down: 502 },
  { name: "feed of a task", path: (s) => !!s.task && `${s.base}/tasks/${enc(s.task)}/feed.xml`, fetch: "xml", down: 502 },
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
];

/**
 * What main already got wrong when this suite landed, by page, rule and place: a violation of the rule on one of these
 * pages, inside an element `within` matches, doesn't fail it. Fix one and delete its line; never add one for new work.
 */
export const DEBT: { pages: string[]; rule: string; within: string; why: string }[] = [
  { pages: ["join", "start", "run"], rule: "link-in-text-block", within: ".prose", why: "links in running text differ from it by colour alone" },
  { pages: ["home", "overview", "watch", "history"], rule: "label-content-name-mismatch", within: ".orbit-agent", why: "an orbit's agent is named by its id but shows its initials" },
  { pages: ["history"], rule: "scrollable-region-focusable", within: '[class*="_cols"]', why: "the history's columns scroll sideways on a phone but can't take focus" },
  { pages: ["code", "folder"], rule: "nested-interactive", within: ".map-svg", why: "the code map is an image whose tiles are links" },
  { pages: ["task", "accepted task", "waiting task"], rule: "nested-interactive", within: `svg[role="img"][aria-label^="The task's life"]`, why: "the task's story is an image with links in it" },
  { pages: ["agent", "agent named constructor", "agent named __proto__"], rule: "nested-interactive", within: '[role="img"][aria-label^="Treemap of"]', why: "the agent's file map is an image whose tiles are links" },
  { pages: ["task", "accepted task", "waiting task", "thread", "code", "folder", "file", "file at a long path"], rule: "scrollable-region-focusable", within: ".md", why: "a wide code block, table or formula scrolls but can't take focus" },
  { pages: ["task", "accepted task", "waiting task"], rule: "scrollable-region-focusable", within: ".diff-body", why: "a diff scrolls sideways but can't take focus" },
  { pages: ["Lean file", "Python file"], rule: "scrollable-region-focusable", within: "pre.shiki", why: "a file's code scrolls sideways but can't take focus" },
  { pages: ["accepted task"], rule: "scrollable-region-focusable", within: '[aria-label^="What changed since attempt"] [class*="words"]', why: "the word-by-word change between two attempts' summaries scrolls but can't take focus" },
  { pages: ["accepted task"], rule: "scrollable-region-focusable", within: 'article[aria-label^="Attempt "] > [class*="summary"]', why: "an attempt's long summary scrolls but can't take focus" },
];

const data = build(process.env.FAKE_INDEX_NOW ? new Date(process.env.FAKE_INDEX_NOW) : undefined);

/** On big's log, an entry whose text is an attack, and the member whose id is an HTML tag. */
const HOSTILE_POST = data.logs.get("big")!.entries.find((e) => e.kind === "msg.post" && e.message.includes("<script"))!.index;
/** On big's log, a message whose metadata spells prev as Prev and carries a field its signature doesn't cover. */
const LOOSE = data.logs.get("big")!.entries.find((e) => e.message.includes('"Prev"') && e.message.includes('"note"'))!.index;
const XSS_AGENT = "cx-<script>alert(1)</script>";

/** Each swarm as the index of this run's mode gives it: an older index leaves out what tasks build on, so no plans. */
export const SWARMS: Swarm[] = ["big", "empty", "newborn"].map((handle) => {
  const { id, detail, map, repo, gone, rebased, bridged } = data.swarms.find((s) => s.summary.handle === handle)!;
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
    day: new Date(started + (handle === "big" ? 3 * 86_400_000 : 0)).toISOString().slice(0, 10),
    today: data.now.toISOString().slice(0, 10),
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
