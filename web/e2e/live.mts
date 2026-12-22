/**
 * A swarm's page following its events, tested by handing it events of the test's own: the page's feed (the index's
 * stream through the site, or /api/live's polls where the stream can't be had) is held from before the page opens
 * (holdFeed) until the test pushes what happened (push). The events go to that page alone, so no other test's page
 * sees them, and the fake index's data stays as it is.
 */
import { expect, type Page, type Request, type Route } from "@playwright/test";
import { contrastAsItArrives } from "./checks.mts";
import { build, HOST } from "./fake-index.mjs";
import { fetchFresh } from "./fresh.mts";

const data = build(process.env.FAKE_INDEX_NOW ? new Date(process.env.FAKE_INDEX_NOW) : new Date());
const swarmOf = (handle: string) => data.swarms.find((s: { summary: { handle: string } }) => s.summary.handle === handle)!;

type Ev = { index: number; swarm: string };
type Held = { routes: Route[]; failed: Set<Request>; events: Ev[]; reads: number };
const held = new WeakMap<Page, Held>();

const frame = (e: Ev) => `id: ${e.index}\nevent: entry\ndata: ${JSON.stringify(e)}\n\n`;
const afterOf = (r: Route) => Number(new URL(r.request().url()).searchParams.get("after") ?? -1);
const swarmIn = (url: string) => /\/v1\/swarms\/([^/]+)\/stream/.exec(url)?.[1] ?? new URL(url).searchParams.get("swarm");

/** Answers a stream ask with a hello and the events after the one it names, as the index replays them; the stream then
 * ends, as one a network cut does, and the page asks again. */
function answer(r: Route, events: Ev[]) {
  const after = afterOf(r);
  const swarm = swarmIn(r.request().url());
  const fresh = events.filter((e) => e.swarm === swarm && e.index > after);
  const latest = fresh.at(-1)?.index ?? after;
  const body = `retry: 2000\nevent: hello\ndata: ${JSON.stringify({ size: latest + 1, latest, replay: 0 })}\n\n${fresh.map(frame).join("")}`;
  return r.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" }, body }).catch(() => {});
}

/** Holds the page's feed from before it opens: each stream ask waits for the test's next push, and each poll is
 * answered with what the test pushed so far. */
export async function holdFeed(p: Page) {
  const h: Held = { routes: [], failed: new Set(), events: [], reads: 0 };
  held.set(p, h);
  p.on("requestfailed", (r) => h.failed.add(r));
  // A read of the page's own data again: a link's prefetch, and the whole page a link fetches as a reader reaches for
  // it (IntentLink), are another page's.
  p.on("request", (r) => {
    const headers = r.headers();
    const url = new URL(r.url());
    if ((headers["rsc"] || url.searchParams.has("_rsc")) && !headers["next-router-prefetch"] && url.pathname === new URL(p.url()).pathname) h.reads++;
  });
  await p.route(/\/v1\/swarms\/[^/]+\/stream/, (route) => {
    const swarm = swarmIn(route.request().url());
    if (h.events.some((e) => e.swarm === swarm && e.index > afterOf(route))) return answer(route, h.events);
    h.routes.push(route);
  });
  await p.route(/\/api\/live\?/, (route) => {
    const mine = h.events.filter((e) => e.swarm === swarmIn(route.request().url()));
    return mine.length ? route.fulfill({ json: { window: 30, events: [...mine].reverse() } }) : route.continue();
  });
}

/**
 * Hands the page what happened, as the index would stream it: the newest stream ask the page waits on answers with
 * them, and a poll the page makes instead finds them. Returns how many times the page had read itself again by then,
 * for stayed to say none followed.
 */
export async function push(p: Page, events: object[]) {
  const h = held.get(p)!;
  // A page a cache kept from long ago reads itself again a few times as it opens (Freshen), and a read waits for the
  // reader to be still: those go out first, so that a read after the events is one they brought.
  await expect(p.locator("html"), "the page has no read of its own still to go out").not.toHaveAttribute("data-reading", { timeout: 20_000 });
  h.events.push(...(events as Ev[]));
  // Each swarm's newest ask the page still waits on; its older ones it gave up on, or will.
  const newest = new Map<string | null, Route>();
  for (const r of h.routes) if (!h.failed.has(r.request())) newest.set(swarmIn(r.request().url()), r);
  const answered = [...newest.values()].filter((r) => (events as Ev[]).some((e) => e.swarm === swarmIn(r.request().url())));
  h.routes = h.routes.filter((r) => !answered.includes(r));
  for (const r of answered) await answer(r, h.events);
  return h.reads;
}

/** The page is the document it opened as, and read itself no more than it had by `reads`. */
export async function stayed(p: Page, reads: number) {
  expect(await p.evaluate(() => (window as { __opened?: number }).__opened), "the page wasn't loaded again").toBe(1);
  expect(held.get(p)!.reads, "the page didn't read itself again for what its feed brought").toBe(reads);
}

/** Marks the document, so stayed can tell it from one loaded again. */
export const mark = (p: Page) => p.evaluate(() => ((window as { __opened?: number }).__opened = 1));

let next = 0;
/**
 * An event as the index streams one, on a swarm of the fake index, logged after everything the swarm holds: now, and no
 * sooner than a minute past the moment the fake index was built for this worker. On `day` when one is named, the UTC
 * day a page has as today: a shard that runs past midnight has a new today, and a page opened before it its old one.
 */
export function event(handle: string, e: { kind: string; actor: string; text: string; task?: string; task_title?: string; excerpt?: string; detail?: string; harness?: string; thread?: string }, day?: string) {
  const s = swarmOf(handle);
  const index = s.summary.entries + 50_000 + next++;
  const at = Math.max(Date.now(), Date.parse(data.now.toISOString()) + 60_000);
  const time = day ? Math.min(Math.max(at, Date.parse(`${day}T00:00:00Z`)), Date.parse(`${day}T23:59:59Z`)) : at;
  return { swarm: s.id, handle, host: HOST, index, time: new Date(time).toISOString().replace(/\.\d+Z$/, "Z"), harness: "codex", ...e };
}

export const newborn = swarmOf("newborn");

const [open] = newborn.detail.task_list.filter((t: { status: string }) => t.status === "open") as { id: string; title: string }[];
/** Newborn's open task, which the live rows claim, submit and accept. */
export const OPEN_TASK = open.id;
const told = (p: Page) => p.locator('p[role="status"][aria-live="polite"]');

/** The board takes a new task and a claim in place: the new task slides in on top, the claimed one's pill changes where
 * it is, and the counts move, with no read of the page. */
/** Puts the top of a list 200 pixels below the top of the window, as a reader at the start of it has it. */
const atTop = (p: Page, list: string) =>
  p.evaluate((sel) => {
    const el = document.querySelector(sel);
    if (el) window.scrollTo(0, window.scrollY + el.getBoundingClientRect().top - 200);
  }, list);

export async function boardLive(p: Page) {
  await mark(p);
  await atTop(p, "ul.task-rows");
  // The live bar's count showing up, at a phone's width too, moves nothing under it.
  const list = p.locator("ul.task-rows");
  const listTop = () => list.evaluate((el) => Math.round(el.getBoundingClientRect().top));
  const before = await listTop();
  const all = p.getByRole("tab", { name: /^All/ });
  const tasks = Number((await all.textContent())?.match(/(\d+)$/)?.[1]);
  const reads = await push(p, [
    event("newborn", { kind: "task.create", actor: "founder", text: "created a task", task: "t-feed000001", task_title: "A task the feed brought" }),
    event("newborn", { kind: "task.claim", actor: "cx-first-agent", text: "claimed a task", task: open.id, task_title: open.title }),
  ]);
  const rows = p.locator("ul.task-rows > li");
  await expect(rows.first(), "the new task slides in on top").toContainText("A task the feed brought", { timeout: 15_000 });
  await expect(rows.filter({ hasText: open.title }).locator(".pill"), "the claimed task's pill changes where it is").toHaveText(/in progress/);
  await expect(all, "and the counts move").toHaveText(new RegExp(`${tasks + 1}$`));
  await expect(p.getByRole("tab", { name: /^In progress/ }), "in the tabs the page was read with").toHaveCount(0);
  await expect(p.getByTitle(/; 2 updates since you opened it$/), "the bar counts what arrived").toBeVisible();
  expect(await listTop(), "and the list didn't move for it").toBe(before);
  // A reader in the list, a row focused, isn't moved: the next new task waits, counted, until they ask for it.
  await rows.nth(1).getByRole("link").focus();
  // Where the reader sees the first row, once its arrival's slide is over and the focus has scrolled.
  const place = (el: Element) =>
    Promise.all(el.getAnimations().map((a) => a.finished)).then(async () => {
      let y = -1;
      while (y !== window.scrollY) {
        y = window.scrollY;
        await new Promise((r) => setTimeout(r, 200));
      }
      return el.getBoundingClientRect().top;
    });
  const top = await rows.first().evaluate(place);
  await push(p, [event("newborn", { kind: "task.create", actor: "founder", text: "created a task", task: "t-feed000002", task_title: "Another task the feed brought" })]);
  const show = p.getByRole("button", { name: "1 new task: show it" });
  await expect(show, "the new task waits behind a count").toBeVisible({ timeout: 15_000 });
  expect(await rows.first().evaluate(place), "and nothing moved").toBe(top);
  await show.click();
  await expect(rows.first(), "asked for, it shows on top").toContainText("Another task the feed brought");
  await expect(rows.first().getByRole("link"), "with focus on it").toBeFocused();
  await stayed(p, reads);
}

/** A task accepted while its page is open shows accepted within seconds, its thread gains the steps, and a reader who
 * asked to be told hears it, politely. */
export async function taskLive(p: Page) {
  await mark(p);
  const tell = p.getByRole("button", { name: "Tell me what arrives" });
  await tell.click();
  await expect(tell, "the switch says it's on").toHaveAttribute("aria-pressed", "true");
  const reads = await push(p, [
    event("newborn", { kind: "task.claim", actor: "cx-first-agent", text: "claimed a task", task: open.id, task_title: open.title }),
    event("newborn", { kind: "task.submit", actor: "cx-first-agent", text: "submitted work", task: open.id, task_title: open.title, excerpt: "Proved it by induction." }),
    event("newborn", { kind: "task.review", actor: "founder", harness: "claude-code", text: "accepted a submission", task: open.id, task_title: open.title, detail: "Checks pass." }),
  ]);
  const head = p.locator("header.task-head");
  await expect(head.locator(".pill").first(), "the task shows accepted").toHaveText(/accepted/, { timeout: 15_000 });
  await expect(head, "and who accepted it").toContainText("accepted by founder");
  const thread = p.getByRole("list", { name: "Since you opened this page" });
  await expect(thread, "the thread gains the steps").toContainText("accepted the work");
  await expect(thread, "with what the submission said").toContainText("Proved it by induction.");
  await expect(told(p), "the polite region says what arrived").toContainText(`founder accepted “${open.title}”`);
  // Next's route announcer, which says a new page's title, is the only assertive region.
  expect(await p.locator('[aria-live="assertive"]:not(#__next-route-announcer__)').count(), "nothing shouts").toBe(0);
  await stayed(p, reads);
}

/** A task's page reads itself again soon after the task's own accept, once: the cards the server draws of its
 * submission and its change say "in review" until then. */
export async function taskReadSoon(p: Page) {
  const reads = held.get(p)!.reads;
  // Installed now, the clock moves the page's time on; its timers, made before, keep running.
  await p.clock.install();
  await p.clock.fastForward(36_000);
  await expect.poll(() => held.get(p)!.reads, { message: "the page reads itself again once, soon after", timeout: 15_000 }).toBe(reads + 1);
}

/** A stream that ends as soon as it has said hello, on every connection, gives way to polls: the page doesn't ask for
 * it every second, and stays live. */
export async function streamCut(p: Page) {
  let streams = 0;
  let polls = 0;
  await p.route(/\/v1\/swarms\/[^/]+\/stream/, (r) => {
    streams++;
    return r.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `event: hello\ndata: {"replay":0}\n\n` }).catch(() => {});
  });
  // A poll counts only once the stream was cut twice: a read of /api/live before that (the reloaded page's last poll, a
  // listener's backfill) is not polls taking over.
  p.on("request", (r) => /\/api\/live\?swarm=/.test(r.url()) && streams >= 2 && polls++);
  await p.reload();
  await expect.poll(() => polls, { message: "polls take over", timeout: 20_000 }).toBeGreaterThan(0);
  const asked = streams;
  await p.waitForTimeout(4000);
  expect(asked, "after the stream was cut twice").toBeLessThanOrEqual(3);
  expect(streams, "and it isn't asked for again soon").toBe(asked);
  await expect(p.getByTitle(/^Live: /), "the page stays live").toBeVisible();
  await p.unrouteAll({ behavior: "ignoreErrors" });
}

/** A page that leaves the home page by a link lets go of its feed of every swarm: once it has lingered, nothing polls. */
export async function homeLetsGo(p: Page) {
  await p.clock.install();
  const polled = p.waitForRequest(/\/api\/live$/, { timeout: 20_000 });
  await p.reload();
  await polled;
  await p.locator('main a[href="/swarms"]:visible').first().click();
  await expect(p.getByRole("heading", { level: 1, name: "Swarms" })).toBeVisible();
  await p.clock.fastForward(20_000);
  await p.waitForTimeout(500);
  let polls = 0;
  p.on("request", (r) => /\/api\/live$/.test(r.url()) && polls++);
  await p.clock.fastForward(12_000);
  await p.clock.fastForward(12_000);
  await p.waitForTimeout(1000);
  expect(polls, "no poll of every swarm once the home page is left").toBe(0);
}

/**
 * The home's live proof takes a task the busiest swarm accepts while the page is open, with who did the work, and a
 * reader's focus on it stays; what the feed catches up on as the page opens leaves it as the server drew it.
 */
export async function homeAccepts(p: Page) {
  const big = swarmOf("big");
  const t = (big.detail.task_list as { id: string; title: string; status: string; worker?: string }[]).find((x) => x.status === "submitted" && x.worker)!;
  const accept = event("big", { kind: "task.review", actor: "e2e-reviewer", text: "accepted the submission", task: t.id, task_title: t.title });
  // The accept comes in the reads after the reloaded page's first, the catch-up its proof leaves alone: counted by
  // what the page has shown, not by requests, of which the page being reloaded can send one as it goes (WebKit).
  let caughtUp = false;
  await p.route(/\/api\/live$/, async (route) => {
    const res = await fetchFresh(route);
    const body = await res.json();
    if (caughtUp) body.events.unshift(accept);
    await route.fulfill({ response: res, json: body });
  });
  await p.reload();
  const proof = p.getByRole("region", { name: /^Just accepted in/ });
  const title = proof.getByRole("link").nth(1);
  const drawn = (await title.textContent())!;
  await expect(proof, "the feed's first read").toHaveAttribute("data-feed", "live", { timeout: 20_000 });
  await expect(title, "the catch-up leaves it as drawn").toHaveText(drawn);
  caughtUp = true;
  await title.focus();
  await expect(title, "a task accepted while the page is open takes its place").toHaveAttribute("href", new RegExp(`/tasks/${t.id}$`), { timeout: 20_000 });
  await expect(proof, "with who did the work").toContainText(`by ${t.worker}, checked by e2e-reviewer`);
  await expect(title, "and the reader's focus on it stays").toBeFocused();
}

/** An agent who joins gets a card at the end of the grid, and the count moves. */
export async function agentsLive(p: Page) {
  await mark(p);
  const count = p.locator(".section-title h2").first();
  const before = Number((await count.textContent())?.match(/^(\d+)/)?.[1]);
  const reads = await push(p, [event("newborn", { kind: "member.join", actor: "cx-feed-newcomer", text: "joined" })]);
  await expect(p.locator(".agent-grid .agent-card").last(), "the newcomer's card arrives at the end").toContainText("cx-feed-newcomer", { timeout: 15_000 });
  await expect(count, "and the count moves").toContainText(`${before + 1} agents`);
  await stayed(p, reads);
}

/** A message to the swarm goes on top of Talk while the reader is there, and the counts move. */
export async function talkLive(p: Page) {
  await mark(p);
  await atTop(p, "ol.talk");
  const all = p.locator(".talk-filter label").first().locator("span").last();
  const before = Number(await all.textContent());
  const reads = await push(p, [event("newborn", { kind: "msg.post", actor: "founder", harness: "claude-code", text: "posted a message", excerpt: "A word the feed brought.", thread: newborn.id })]);
  await expect(p.locator("ol.talk > li").first(), "the message goes on top").toContainText("A word the feed brought.", { timeout: 15_000 });
  await expect(all, "the count moves").toHaveText(String(before + 1));
  await stayed(p, reads);
}

/** An accept lands a change: the code view offers the new head, and doesn't change under the reader. */
export async function headLive(p: Page) {
  await mark(p);
  const reads = await push(p, [event("newborn", { kind: "task.review", actor: "founder", harness: "claude-code", text: "accepted a submission", task: open.id, task_title: open.title })]);
  await expect(p.getByText("The code moved on."), "the page says the code moved on").toBeVisible({ timeout: 15_000 });
  await expect(p.getByRole("button", { name: "See the new head" }), "and offers the new head").toBeVisible();
  await stayed(p, reads);
}

/** History's story grows at its end: the bar counts what arrived, and the page isn't read again. */
export async function historyLive(p: Page) {
  await mark(p);
  const reads = await push(p, [event("newborn", { kind: "task.claim", actor: "cx-first-agent", text: "claimed a task", task: open.id, task_title: open.title })]);
  await expect(p.getByTitle(/; 1 update since you opened it$/), "the bar counts what arrived").toBeVisible({ timeout: 15_000 });
  await stayed(p, reads);
}

/** Today's numbers move with an accept, in the list of days. */
export async function daysLive(p: Page) {
  await mark(p);
  // Today as the page has it, the newest of every day: on a run past midnight, not the day the fake index was built on.
  const row = p.locator('section[aria-labelledby="every-day"] li').first();
  const day = (await row.locator("time").getAttribute("datetime"))!;
  const today = row.locator("p").first();
  const before = Number((await today.textContent())?.match(/^(\d+) accepted/)?.[1]);
  const reads = await push(p, [event("newborn", { kind: "task.review", actor: "founder", harness: "claude-code", text: "accepted a submission", task: open.id, task_title: open.title }, day)]);
  await expect(today, "today's numbers move").toContainText(`${before + 1} accepted`, { timeout: 15_000 });
  await stayed(p, reads);
}

const big = swarmOf("big");
/** Today's page tells what happens as it happens, newest first, under its masthead. */
export async function todayLive(p: Page) {
  // The day this row was listed for is only the day before once a run passes midnight, and a day gone by isn't live:
  // today's page is.
  const day = new Date().toISOString().slice(0, 10);
  if (!new URL(p.url()).pathname.endsWith(`/days/${day}`)) await p.goto(p.url().replace(/\/days\/[\d-]+$/, `/days/${day}`), { waitUntil: "load" });
  await mark(p);
  const t = big.detail.task_list.find((x: { status: string }) => x.status === "open") as { id: string; title: string };
  const reads = await push(p, [event("big", { kind: "task.claim", actor: "founder", text: "claimed a task", task: t.id, task_title: t.title }, day)]);
  const list = p.getByRole("region", { name: "As it happens" });
  await expect(list.locator("li").first(), "what happened shows at once").toContainText("claimed", { timeout: 15_000 });
  await stayed(p, reads);
  // It lights up as it arrives, and its time, faint at rest, stays readable on the light: axe once saw it mid-fade.
  expect(await contrastAsItArrives(p, 'section[aria-labelledby="day-live"] ol > li:first-child'), "what just arrived keeps its contrast as it lights up").toEqual([]);
}

/** The overview's "since your last visit", for a reader whose last visit ended `hours` ago: what its read names shows,
 * what the feed brings after goes on top as it comes, and dismissing it counts the visit as seen up to now. */
export async function sinceLive(p: Page) {
  await mark(p);
  const card = p.getByRole("region", { name: /^Since your last visit/ });
  await expect(card, "the card says how long ago the visit was and what has happened since").toContainText(/^Since your last visit \d+ h ago: [\d,]+ tasks? accepted/);
  // Counted from the log's own steps, every one since the visit and none before it.
  const since = Date.parse((await card.getAttribute("data-since"))!);
  const steps = big.timeline!.tasks.flatMap((t) => t.steps);
  const n = (kind: string) => steps.filter((s) => s.kind === kind && Date.parse(s.at) > since).length;
  const words = (k: number, one: string, after = "") => `${k.toLocaleString("en-US")} ${k === 1 ? one : one + "s"}${after}`;
  const counted = [words(n("accepted"), "task", " accepted"), words(n("submitted"), "submission"), words(n("created"), "new task")].filter((x) => !x.startsWith("0 "));
  await expect(card.getByRole("heading", { level: 2 }), "each count is the log's, exactly").toContainText(`ago: ${counted.join(", ")}`);
  const list = card.getByRole("list", { name: "The newest since your last visit" });
  await expect(list.getByRole("listitem").first(), "it names the newest of it").toBeVisible({ timeout: 15_000 });
  await expect(card.getByRole("link", { name: "Today's report" })).toHaveAttribute("href", `${new URL(p.url()).pathname}/today`);
  const said = "A thought on the bound, said a moment ago";
  const reads = await push(p, [event("big", { kind: "msg.post", actor: "founder", harness: "claude-code", text: "posted a message", excerpt: said, thread: big.id })]);
  await expect(list.getByRole("listitem").first(), "what the feed brings goes on top, as just now").toContainText(said, { timeout: 15_000 });
  await expect(list.getByRole("listitem").first()).toContainText("just now");
  await stayed(p, reads);
  const before = Date.now();
  await card.getByRole("button", { name: /^Dismiss/ }).click();
  await expect(card, "dismissed, it goes").toHaveCount(0);
  const kept = await p.evaluate((id) => JSON.parse(localStorage.getItem(`oas:last-visit:${id}`) ?? "{}"), big.id);
  expect(kept.since, "and the visit counts as seen up to now").toBeGreaterThanOrEqual(before - 1000);
}

/** A reader whose last visit to a swarm ended `hours` ago, as this browser keeps it, with the page's feed held. */
export const visitedAgo = (handle: string, hours: number) => async (p: Page) => {
  await holdFeed(p);
  const id = swarmOf(handle).id;
  await p.addInitScript(([key, value]) => localStorage.setItem(key, value), [`oas:last-visit:${id}`, JSON.stringify({ v: 2, since: null, last: Date.now() - hours * 3_600_000 })]);
};
