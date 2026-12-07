/**
 * A swarm's events as one tab follows them: one connection per swarm however many parts of the page listen, kept
 * across the tab's moves between the swarm's pages. It reads the index's event stream through the site
 * (/v1/swarms/{id}/stream, which the index pushes each event down as it logs it); when the stream can't be had (an index
 * serving all the streams it can, one older than streams, a network that cuts them) it polls /api/live, an answer every
 * viewer shares through the CDN, and tries the stream again now and then. Either way a dropped connection is tried
 * again less and less often, a hidden tab lets go of it and catches up when it's seen again, and a part that starts
 * listening late finds what the tab has already heard.
 */

import type { LiveEvent, LiveSnapshot } from "@/lib/live";
import type { Event } from "@/lib/types";
import { holdPlace } from "./anchor";

/**
 * live: events reach the page within seconds (`via` says how). connecting: not yet. offline: neither the stream nor the
 * polls are answered, and the tab keeps trying, less and less often.
 */
export type FeedStatus = "connecting" | "live" | "offline";
export type Via = "stream" | "poll";

/** A batch of events as it reached the tab, oldest first. `live` is false for those it found catching up: when it
 * connected, or came back to a tab hidden a while. */
export type Arrival = { events: LiveEvent[]; live: boolean };

export type FeedSnap = {
  status: FeedStatus;
  via: Via;
  /** Every event the tab has heard and still keeps, oldest first. */
  events: readonly LiveEvent[];
  /** The newest event's index the tab knows of, -1 before any. */
  latest: number;
  /** The oldest index the kept events answer for: an event after it the tab has, or never heard of. */
  from: number;
  /** The latest arrival, the same object until the next. */
  last?: Arrival;
};

export type Listener = { arrival?: (a: Arrival) => void; gap?: () => void };

/** Every swarm's newest events, which the index has no stream of: the feed by this key only polls. */
export const EVERY = "*";

/** The most events a feed keeps; a page whose read is older than these reads the index again. */
export const KEEP = 1000;
/** Longer than the two seconds a CDN keeps /api/live's answer (LIVE_CACHE), so a viewer alone in a region always gets a fresh one. */
export const POLL_MS = 2500;
/** Every swarm's feed changes less often than one swarm's matters to its page. */
const EVERY_POLL_MS = 5000;
/** Polling, with no new event and no click, key or scroll for this long, the tab asks every QUIET_POLL_MS, and after
 * IDLE_AFTER_MS every IDLE_POLL_MS; a `steady` listener, a screen left showing the swarm as Watch is, keeps POLL_MS. */
const QUIET_AFTER_MS = 2 * 60_000;
const QUIET_POLL_MS = 5000;
const IDLE_AFTER_MS = 15 * 60_000;
const IDLE_POLL_MS = 15_000;
/** A connection that fails is tried again after a second, then twice as long each time, up to this. */
const MAX_BACKOFF_MS = 60_000;
/** A stream that fails this many times in a row gives way to polls, and is tried again after STREAM_RETRY_MS, twice as
 * long each further time, up to STREAM_RETRY_MAX_MS. */
const STREAM_FAILS = 2;
const STREAM_RETRY_MS = 3 * 60_000;
const STREAM_RETRY_MAX_MS = 15 * 60_000;
/** The index pings a stream every 15 seconds; nothing for this long is a connection gone quiet, which is dropped. */
const SILENT_MS = 40_000;
/** A stream that ends sooner than this after its hello counts as one that failed. */
const BRIEF_MS = 10_000;
/** A tab hidden this long lets go of its connection until it's seen again. */
const HIDDEN_MS = 30_000;
/** With no listener left, a feed waits this long before it closes, so a move to another of the swarm's pages keeps it. */
const LINGER_MS = 15_000;
const INPUT = ["pointerdown", "keydown", "wheel", "touchstart"];

type Sub = { after: number; steady: boolean; replay: boolean; on: Listener };

const feeds = new Map<string, Feed>();

class Feed {
  readonly key: string;
  readonly subs = new Set<Sub>();
  readonly watchers = new Set<() => void>();
  snap: FeedSnap = { status: "connecting", via: "stream", events: [], latest: -1, from: Infinity };
  private timer: number | undefined;
  private ctl: AbortController | undefined;
  private fails = 0;
  private streamFails = 0;
  private streamRetry = STREAM_RETRY_MS;
  private streamAt = 0;
  private active = Date.now();
  private hiddenTimer: number | undefined;
  private lingerTimer: number | undefined;
  private paused = false;
  private stopped = true;
  private polled = 0;

  constructor(key: string) {
    this.key = key;
    if (key === EVERY) this.snap = { ...this.snap, via: "poll" };
  }

  private set(next: Partial<FeedSnap>) {
    this.snap = { ...this.snap, ...next };
    for (const w of this.watchers) w();
  }

  add(sub: Sub) {
    window.clearTimeout(this.lingerTimer);
    this.subs.add(sub);
    if (this.stopped) return this.start(sub.after);
    if (sub.after < this.snap.from - 1) void this.backfill(sub);
    const heard = sub.replay ? this.snap.events.filter((e) => e.index > sub.after) : [];
    if (heard.length) queueMicrotask(() => this.subs.has(sub) && sub.on.arrival?.({ events: heard, live: false }));
  }

  /**
   * A listener whose page was read before the events the tab kept begin (a page a cache kept a while) is handed the
   * events between from the swarm's newest, which every viewer shares; past those, it learns it missed some.
   */
  private async backfill(sub: Sub) {
    let got: Event[] = [];
    let size = 0;
    try {
      const res = await fetch(`/api/live?${new URLSearchParams({ swarm: this.key })}`);
      const body = res.ok ? ((await res.json()) as LiveSnapshot) : undefined;
      if (body && !body.error && Array.isArray(body.events)) [got, size] = [body.events.filter((e) => e.swarm === this.key), body.window];
    } catch {}
    if (!this.subs.has(sub)) return;
    const from = this.snap.from;
    const older = got.filter((e) => e.index > sub.after && e.index < from && !this.snap.events.some((k) => k.index === e.index)).sort((a, b) => a.index - b.index);
    const oldest = got.reduce((n, e) => Math.min(n, e.index), Infinity);
    const whole = got.length < size || oldest <= sub.after + 1;
    if (older.length || whole) {
      const now = Date.now();
      this.set({ events: [...older.map((e) => ({ ...e, received: now })), ...this.snap.events].slice(-KEEP), from: whole ? Math.min(from, sub.after + 1) : Math.min(from, oldest) });
    }
    if (!whole) sub.on.gap?.();
  }

  remove(sub: Sub) {
    this.subs.delete(sub);
    this.idle();
  }

  unwatch(f: () => void) {
    this.watchers.delete(f);
    this.idle();
  }

  /** With no listener and no watcher left, whichever of a part's two let go last, the feed closes a while later. */
  private idle() {
    if (this.subs.size || this.watchers.size) return;
    window.clearTimeout(this.lingerTimer);
    this.lingerTimer = window.setTimeout(() => {
      if (!this.subs.size && !this.watchers.size) this.stop();
    }, LINGER_MS);
  }

  private get steady() {
    for (const s of this.subs) if (s.steady) return true;
    return false;
  }

  private start(after: number) {
    this.stopped = false;
    this.snap = { ...this.snap, latest: Math.max(this.snap.latest, after), from: Math.min(this.snap.from, after + 1) };
    for (const t of INPUT) window.addEventListener(t, this.wake, { passive: true, capture: true });
    document.addEventListener("visibilitychange", this.onVisibility);
    window.addEventListener("online", this.onOnline);
    this.onVisibility();
    this.connect();
  }

  private stop() {
    this.stopped = true;
    this.disconnect();
    window.clearTimeout(this.hiddenTimer);
    for (const t of INPUT) window.removeEventListener(t, this.wake, { capture: true });
    document.removeEventListener("visibilitychange", this.onVisibility);
    window.removeEventListener("online", this.onOnline);
    if (feeds.get(this.key) === this) feeds.delete(this.key);
  }

  private disconnect() {
    this.ctl?.abort();
    this.ctl = undefined;
    window.clearTimeout(this.timer);
    this.timer = undefined;
  }

  private schedule(ms: number) {
    window.clearTimeout(this.timer);
    this.timer = window.setTimeout(() => this.connect(), ms * (0.85 + Math.random() * 0.3));
  }

  private backoff() {
    return Math.min(MAX_BACKOFF_MS, 1000 * 2 ** Math.max(0, this.fails - 1));
  }

  private connect() {
    this.timer = undefined;
    if (this.stopped || this.paused) return;
    // A feed that starts knowing no event first reads the newest, as catching up, then follows from there.
    const stream = this.key !== EVERY && this.snap.latest >= 0 && (this.streamFails < STREAM_FAILS || Date.now() >= this.streamAt);
    if (stream) void this.openStream();
    else void this.poll();
  }

  /** Hands the listeners the events they lack, oldest first; a full catch-up older than what the tab knew is a gap. */
  private deliver(list: Event[], live: boolean) {
    const fresh = list.filter((e) => e.index > this.snap.latest && (this.key === EVERY || e.swarm === this.key)).sort((a, b) => a.index - b.index);
    if (!fresh.length) return;
    const now = Date.now();
    const events = fresh.map((e) => ({ ...e, received: now }));
    let kept = [...this.snap.events, ...events];
    let from = this.snap.from;
    if (kept.length > KEEP) {
      kept = kept.slice(-KEEP);
      from = kept[0].index;
    }
    const last: Arrival = { events, live };
    this.active = now;
    const put = holdPlace();
    requestAnimationFrame(put);
    this.set({ events: kept, latest: events[events.length - 1].index, from, last });
    for (const s of this.subs) {
      s.on.arrival?.(last);
      if (s.after < from - 1) s.on.gap?.();
    }
  }

  private missed() {
    for (const s of this.subs) s.on.gap?.();
  }

  private failed() {
    this.fails++;
    this.set({ status: "offline" });
    this.schedule(this.backoff());
  }

  /** The index's event stream: a hello, the events after the newest the tab knows (a gap when it can't hand them all),
   * then each new one as it's logged, and a ping every 15 seconds. */
  private async openStream() {
    const ctl = new AbortController();
    this.ctl = ctl;
    let quiet: number | undefined;
    const hush = () => {
      window.clearTimeout(quiet);
      quiet = window.setTimeout(() => ctl.abort(), SILENT_MS);
    };
    let hello = false;
    let opened = 0;
    let settled: number | undefined;
    try {
      hush();
      const after = this.snap.latest;
      const res = await fetch(`/v1/swarms/${encodeURIComponent(this.key)}/stream${after >= 0 ? `?after=${after}` : ""}`, {
        signal: ctl.signal,
        headers: { Accept: "text/event-stream" },
        cache: "no-store",
      });
      if (!res.ok || !res.body || !res.headers.get("content-type")?.startsWith("text/event-stream")) throw new Error(String(res.status));
      // Decoded chunk by chunk rather than piped through a TextDecoderStream, which has Firefox warn of microtasks it
      // reordered whenever a replay arrives.
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      let replay = 0;
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        hush();
        buf += decoder.decode(value, { stream: true });
        const frames = buf.split(/\r?\n\r?\n/);
        buf = frames.pop() ?? "";
        const batch: { e: Event; live: boolean }[] = [];
        for (const frame of frames) {
          let type = "message";
          let data = "";
          for (const line of frame.split(/\r?\n/)) {
            if (line.startsWith("event:")) type = line.slice(6).trim();
            else if (line.startsWith("data:")) data += line.slice(5).trimStart();
          }
          if (type === "hello") {
            const h = JSON.parse(data) as { size?: number; latest?: number; replay?: number; gap?: boolean };
            hello = true;
            opened = Date.now();
            replay = h.replay ?? 0;
            // Only a stream that stays up a while makes up for those that failed before it.
            window.clearTimeout(settled);
            settled = window.setTimeout(() => {
              if (this.ctl !== ctl) return;
              this.fails = 0;
              this.streamFails = 0;
              this.streamRetry = STREAM_RETRY_MS;
            }, BRIEF_MS);
            this.set({ status: "live", via: "stream" });
            if (h.gap) this.missed();
          } else if (type === "entry" && data) {
            batch.push({ e: JSON.parse(data) as Event, live: replay-- <= 0 });
          }
        }
        if (batch.length) {
          const caught = batch.filter((b) => !b.live).map((b) => b.e);
          const now = batch.filter((b) => b.live).map((b) => b.e);
          if (caught.length) this.deliver(caught, false);
          if (now.length) this.deliver(now, true);
        }
      }
      throw new Error("the stream ended");
    } catch {
      window.clearTimeout(quiet);
      window.clearTimeout(settled);
      if (this.ctl !== ctl || this.stopped || this.paused) return;
      this.ctl = undefined;
      if (hello && Date.now() - opened >= BRIEF_MS) {
        // A stream that served a while and ended, as a proxy cuts one now and then: taken up again where it was, still live.
        this.schedule(1000);
        return;
      }
      // One that never said hello, or was cut moments after it did, failed: a cut on every connection backs off, and
      // gives way to polls.
      this.streamFails++;
      if (this.streamFails >= STREAM_FAILS) {
        // Polls take over at once; the stream is asked for again later, less often each time it still fails.
        this.streamAt = Date.now() + this.streamRetry;
        this.streamRetry = Math.min(STREAM_RETRY_MAX_MS, this.streamRetry * 2);
        this.set({ via: "poll" });
        this.schedule(0);
        return;
      }
      this.fails++;
      this.set({ status: hello ? "connecting" : "offline" });
      this.schedule(this.backoff());
    }
  }

  private pollDelay() {
    if (this.fails > 0) return Math.min(MAX_BACKOFF_MS / 2, POLL_MS * 2 ** this.fails);
    if (this.key === EVERY) return EVERY_POLL_MS;
    const quiet = Date.now() - this.active;
    if (this.steady || quiet <= QUIET_AFTER_MS) return POLL_MS;
    return quiet > IDLE_AFTER_MS ? IDLE_POLL_MS : QUIET_POLL_MS;
  }

  /** One read of /api/live: the swarm's newest events, which the tab compares with what it has. */
  private async poll() {
    const ctl = new AbortController();
    this.ctl = ctl;
    try {
      const res = await fetch(`/api/live${this.key === EVERY ? "" : `?${new URLSearchParams({ swarm: this.key })}`}`, { signal: ctl.signal });
      const body = res.ok ? ((await res.json()) as LiveSnapshot) : undefined;
      if (!body || body.error || !Array.isArray(body.events)) throw new Error(body?.error ?? String(res.status));
      if (this.ctl !== ctl || this.stopped || this.paused) return;
      const list = body.events.filter((e) => this.key === EVERY || e.swarm === this.key);
      const oldest = list.reduce((n, e) => Math.min(n, e.index), Infinity);
      const following = this.polled > 0 && Date.now() - this.polled < 45_000;
      if (this.key !== EVERY && this.snap.latest >= 0 && list.length >= body.window && oldest > this.snap.latest + 1 && list.some((e) => e.index > this.snap.latest)) this.missed();
      this.deliver(list, following);
      this.polled = Date.now();
      this.fails = 0;
      this.set({ status: "live", via: "poll" });
    } catch {
      if (this.ctl !== ctl || this.stopped || this.paused || ctl.signal.aborted) return;
      this.ctl = undefined;
      this.failed();
      return;
    }
    this.ctl = undefined;
    const upgrade = this.key !== EVERY && this.snap.latest >= 0 && (this.streamFails < STREAM_FAILS || Date.now() >= this.streamAt);
    this.schedule(upgrade ? 0 : this.pollDelay());
  }

  /** A reader back at a page left quiet sees it catch up at once, when it polls. */
  private wake = () => {
    const wasQuiet = Date.now() - this.active > QUIET_AFTER_MS;
    this.active = Date.now();
    if (wasQuiet && this.snap.via === "poll" && this.timer !== undefined && this.fails === 0) this.schedule(POLL_MS / 5);
  };

  /** A browser back online tries again at once, however long the backoff had grown. */
  private onOnline = () => {
    if (this.paused || this.ctl) return;
    window.clearTimeout(this.timer);
    this.fails = 0;
    this.connect();
  };

  private onVisibility = () => {
    window.clearTimeout(this.hiddenTimer);
    if (document.visibilityState === "hidden") {
      this.hiddenTimer = window.setTimeout(() => {
        this.paused = true;
        this.disconnect();
      }, HIDDEN_MS);
      return;
    }
    this.active = Date.now();
    if (!this.paused) return;
    this.paused = false;
    this.fails = 0;
    this.connect();
  };
}

/**
 * Listens to a swarm's feed (or every swarm's, EVERY) from the event after `after`, the newest the page already shows;
 * returns how to stop. The first listener opens the feed, and it closes a while after the last stops. With `replay`, a
 * listener that comes late is handed, as one arrival, what the tab already heard after `after`; one that reads the
 * feed's snapshot (useFeed) has those already.
 */
export function listen(key: string, after: number, on: Listener = {}, { steady = false, replay = false } = {}): () => void {
  let f = feeds.get(key);
  if (!f) feeds.set(key, (f = new Feed(key)));
  const sub = { after, steady, replay, on };
  f.add(sub);
  const feed = f;
  return () => feed.remove(sub);
}

/** For useSyncExternalStore: calls f whenever the feed's snapshot changes. */
export function watch(key: string, f: () => void): () => void {
  let feed = feeds.get(key);
  if (!feed) feeds.set(key, (feed = new Feed(key)));
  feed.watchers.add(f);
  const it = feed;
  return () => it.unwatch(f);
}

export const snapshot = (key: string): FeedSnap | undefined => feeds.get(key)?.snap;

/** The feeds the tab follows now, for AutoRefresh to ask whether a page is kept current without reading it again. */
export const openFeeds = (): ReadonlyMap<string, { snap: FeedSnap; listeners: number }> =>
  new Map([...feeds].map(([k, f]) => [k, { snap: f.snap, listeners: f.subs.size }]));
