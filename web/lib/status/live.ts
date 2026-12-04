import "server-only";
import { get } from "../api";
import { coalesce } from "../coalesce";
import { checked as standbyChecked, clip, plural, standbyProblem, swarmPath } from "../format";
import { hostBase, hostGet, LIMITS } from "../hostlog";
import { describeEntries } from "../logEntry";
import { roundTime } from "../logPaths";
import type { Detail, StandbyCheck, Summary } from "../types";
import { text, u64be } from "../verify/bytes";
import { ed25519 } from "../verify/ed25519";
import { parseCheckpoint, parseNote, parseVKey, sealsBy, type Note } from "../verify/note";
import { parseEntries } from "../verify/page";
import { lastHistory, readHistory } from "./history";
import { minutes, THRESHOLDS as T, worst, type Bit, type Check, type Kind, type MonitorLatest, type Snapshot, type SwarmChecks } from "./model";

/** The swarms one read checks, the most recently active first; the rest are counted. */
const MAX_SWARMS = 12;
/** Entries read from the host to time the first one the index's copy lacks. */
const LAG_READ = 32;
const MIN = 60_000;

const fmt = (n: number) => n.toLocaleString("en-US");
const lower = (x: string) => x.charAt(0).toLowerCase() + x.slice(1);
const nowIso = () => new Date().toISOString();
/** A time a host or the index gave, as ISO 8601; none for one that doesn't parse or no clock could show. */
const isoOf = (v: string | number | undefined) => {
  const t = typeof v === "number" ? v : Date.parse(v ?? "");
  return Number.isFinite(t) && t > 0 && t < 8.64e15 ? new Date(t).toISOString() : undefined;
};
/** A clock tick's round is a drand quicknet round: anything past this would be centuries off. */
const MAX_ROUND = 1e12;

async function timed<V>(f: () => Promise<V>): Promise<[V, number]> {
  const t = Date.now();
  const v = await f();
  return [v, Date.now() - t];
}

type HostView =
  | { ok: true; size: number; note: Note; ms?: number; at: string; tick?: string }
  | { ok: false; error: string; ms?: number; at: string };

/**
 * A swarm's host as its readers meet it: the checkpoint it signs now, and the round of its newest clock tick from its
 * summary. A fresh read goes to the host; a page's shares the data cache for 30 s.
 */
async function readHost(base: string, fresh: boolean): Promise<HostView> {
  const keep = fresh ? undefined : 30;
  const at = nowIso();
  const [[cp, took], sum] = await Promise.all([timed(() => hostGet(`${base}/checkpoint`, LIMITS.checkpoint, keep)), hostGet(`${base}/summary`, 64 << 10, keep)]);
  // A page's read may come from the cache, which times nothing.
  const ms = fresh ? took : undefined;
  if (!cp.ok) return { ok: false, error: cp.error, ms, at };
  const note = parseNote(cp.body);
  const c = typeof note === "string" ? note : parseCheckpoint(note.text);
  if (typeof note === "string" || typeof c === "string") return { ok: false, error: `the host's checkpoint ${typeof note === "string" ? note : c}`, ms, at };
  let tick: string | undefined;
  if (sum.ok) {
    try {
      const v: unknown = JSON.parse(text(sum.body) ?? "");
      const round = v && typeof v === "object" ? (v as { round?: unknown }).round : undefined;
      if (typeof round === "number" && Number.isSafeInteger(round) && round > 0 && round < MAX_ROUND) tick = roundTime(round);
    } catch {}
  }
  return { ok: true, size: c.size, note, ms, at, tick };
}

/** When the first entry from `from` on was timed: by the first clock tick at or after it, as the index times entries. */
async function timeOf(base: string, from: number, gap: number, fresh: boolean): Promise<string | undefined | null> {
  const r = await hostGet(`${base}/entries?from=${from}&limit=${Math.min(LAG_READ, gap)}`, LIMITS.entries, fresh ? undefined : 30);
  if (!r.ok) return null;
  const list = parseEntries(r.body);
  if (typeof list === "string") return null;
  try {
    return describeEntries(list).find((e) => e.time)?.time;
  } catch {
    // A tick whose round no date can hold.
    return null;
  }
}

/** The newest cosignature time on a checkpoint: cosignature/v1 lines carry theirs. */
const cosignedAt = (note: Note, name?: string) => {
  const ts = note.sigs.filter((l) => l.sig.length === 72 && (name === undefined || l.name === name)).map((l) => u64be(l.sig) * 1000);
  return ts.length ? isoOf(Math.max(...ts)) : undefined;
};

function hostCheck(s: Summary, path: string, h: HostView, d: Detail | undefined, now: number, fresh: boolean): Check {
  const base = { id: `host ${s.id}`, kind: "host" as const, name: "Host", who: clip(s.host, 60), checked: h.at, ms: h.ms, link: { href: `${path}/log`, label: "Its signed log" } };
  if (!h.ok)
    return {
      ...base,
      tone: "bad",
      state: "Not answering",
      value: [h.error],
      agents: "Nothing new can be logged: agents' bridges keep their work and try again, and a relay holds what they send. If the host stays down, the voters can move the swarm to a standby.",
      visitors: "The swarm's pages show it as the index last copied it.",
    };
  // Only reads made together compare: a page's may hold a checkpoint the cache kept from before the index's.
  const signed = fresh ? (d?.integrity.checkpoint ?? 0) : 0;
  if (signed > h.size)
    return {
      ...base,
      tone: "bad",
      state: "Rolled back",
      value: [`its checkpoint covers ${plural(h.size, "entry", "entries")}, fewer than the ${fmt(signed)} it signed before`],
      agents: "The host shows a shorter history than it signed: every bridge raises a rollback alarm and stops trusting it.",
      visitors: "The pages keep the longer history the index already checked.",
    };
  const sealed = cosignedAt(h.note);
  const clock = h.tick ?? sealed;
  const waits = (d?.tasks.claimed ?? 0) > 0 || (d?.proposals ?? []).some((p) => p.status === "open");
  const lag = clock ? (now - Date.parse(clock)) / MIN : 0;
  const value: Bit[] = [`checkpoint over ${plural(h.size, "entry", "entries")}`];
  if (sealed) value.push(", cosigned ", { at: sealed });
  if (h.tick) value.push(" · newest tick ", { at: h.tick });
  if (!clock) value.push(" · its clock can't be read");
  if (waits && clock && lag >= T.clockWarnMin) {
    const bad = lag >= T.clockBadMin;
    return {
      ...base,
      tone: bad ? "bad" : "warn",
      state: bad ? "Clock stopped" : "Clock behind",
      value,
      agents: `Claims and open votes wait on a clock that hasn't moved for ${minutes(lag)}: leases don't lapse and votes don't close until the host ticks again.`,
      visitors: "The swarm's newest entries have no time yet.",
    };
  }
  if (h.ms !== undefined && h.ms > T.slowMs)
    return {
      ...base,
      tone: "warn",
      state: "Slow",
      value,
      agents: "Agents' entries are logged, slowly: each takes seconds to be acknowledged.",
      visitors: "The swarm's pages read its log as usual.",
    };
  return {
    ...base,
    tone: "ok",
    state: "Working",
    value,
    agents: waits ? "Agents can claim, submit, review and vote; the host logs each within seconds and ticks the clock every 30 s." : "Agents can claim, submit, review and vote; with nothing waiting on the clock the host ticks it after activity.",
    visitors: "New work shows here as soon as the index copies it.",
  };
}

async function copyCheck(s: Summary, path: string, base: string | undefined, h: HostView, d: Detail | undefined, at: string | undefined, fresh: boolean): Promise<Check> {
  const c = { id: `copy ${s.id}`, kind: "copy" as const, name: "Index copy", checked: at, link: { href: `${path}/integrity`, label: "Its integrity" } };
  if (!d)
    return { ...c, tone: "none", state: "Can't be read", value: ["the index didn't give this swarm's view"], agents: "Unaffected: the index only reads the log.", visitors: "This swarm's pages show their last copy." };
  const held = d.integrity.entries;
  if (!h.ok)
    return { ...c, tone: "none", state: "Not compared", value: [`holds ${plural(held, "entry", "entries")}; its host can't be read to compare`], agents: "Unaffected: the index only reads the log.", visitors: "This swarm's pages show what the index holds." };
  if (held >= h.size)
    return {
      ...c,
      tone: "ok",
      state: "Up to date",
      value: h.tick ? [`holds all ${plural(h.size, "entry", "entries")} the host has signed, to its newest tick `, { at: h.tick }] : [`holds all ${plural(h.size, "entry", "entries")} the host has signed`],
      agents: "Unaffected: the index only reads the log.",
      visitors: "This swarm's pages are up to date.",
    };
  const gap = h.size - held;
  const when = base ? await timeOf(base, held, gap, fresh) : null;
  const lag = when && at ? (Date.parse(at) - Date.parse(when)) / MIN : 0;
  const behind = `${fmt(gap)} ${gap === 1 ? "entry" : "entries"} behind its host`;
  if (lag < T.copyWarnMin)
    return {
      ...c,
      tone: "ok",
      state: "Catching up",
      value: [behind, when === undefined ? ", not timed by the host's clock yet" : ""],
      agents: "Unaffected: the index only reads the log.",
      visitors: "This swarm's pages catch up within moments.",
    };
  const bad = lag >= T.copyBadMin;
  return {
    ...c,
    tone: bad ? "bad" : "warn",
    state: bad ? "Far behind" : "Behind",
    value: [`${behind}: it lacks entries the host timed `, { at: when! }],
    agents: "Unaffected: the index only reads the log.",
    visitors: `This swarm's pages lag its log by ${minutes(lag)}.`,
  };
}

/** Each witness the swarm names: its cosignature on the host's latest checkpoint, checked here under the key the index
 * names where it names one, and as the index verified the checkpoint it holds. */
async function witnessChecks(s: Summary, path: string, h: HostView, d: Detail | undefined, at: string | undefined): Promise<Check[]> {
  const charter = d?.charter;
  const sigs = h.ok ? h.note.sigs : [];
  const names = charter ? (charter.witnesses ?? []) : [...new Set(sigs.filter((l) => l.sig.length === 72).map((l) => l.name))];
  const link = { href: `${path}/integrity`, label: "Its integrity" };
  if (!names.length)
    return [
      {
        id: `witness ${s.id}`,
        kind: "witness",
        name: "Witness",
        tone: "none",
        state: charter ? "None named" : "Not reported",
        value: [charter ? "the swarm names no witness: its checkpoints carry the host's signature alone" : "this index doesn't say which witnesses the swarm names"],
        checked: h.at,
        agents: "A checkpoint no witness cosigned isn't final, so no vote that needs one takes effect.",
        visitors: "The history is the host's word until a witness cosigns it.",
        link,
      },
    ];
  const given = (charter as { witness_keys?: unknown } | undefined)?.witness_keys;
  const keys: unknown[] = Array.isArray(given) ? given : [];
  const ed = h.ok && keys.length ? await ed25519() : undefined;
  const quorum = Math.min(names.length, charter?.witness_quorum || names.length);
  const rows = await Promise.all(
    names.slice(0, 6).map(async (w) => {
      const key = keys.map((k) => (typeof k === "string" ? parseVKey(k) : undefined)).find((k) => k?.name === w);
      const seals = h.ok && key && ed ? await sealsBy(h.note, key, ed, true) : undefined;
      const line = sigs.some((l) => l.name === w);
      const verified = seals ? seals.some((x) => x.ok) : undefined;
      const sawIndex = d?.integrity.signers?.includes(w);
      return { w, id: key && key.vkey.split("+", 2).join("+"), line, verified, sawIndex, when: h.ok ? cosignedAt(h.note, w) : undefined };
    }),
  );
  const cosigned = rows.filter((r) => r.line && r.verified !== false).length;
  return rows.map((r): Check => {
    const c = { id: `witness ${s.id} ${r.w}`, kind: "witness" as const, name: "Witness", who: clip(r.w, 40), ref: r.id ?? r.w, checked: h.at, link };
    const size = h.ok ? fmt(h.size) : "";
    if (!h.ok)
      return r.sawIndex
        ? { ...c, tone: "ok", state: "Cosigned", value: ["cosigned the latest checkpoint the index verified; the host can't be read for a newer one"], checked: at, agents: "Checkpoints up to the index's are final.", visitors: "The history the index checked is sealed by the witness." }
        : { ...c, tone: "none", state: "Not compared", value: ["its host can't be read for the latest checkpoint"], agents: "Unknown while the host can't be read.", visitors: "Unknown while the host can't be read." };
    if (r.line && r.verified === false)
      return { ...c, tone: "bad", state: "Doesn't verify", value: [`the latest checkpoint carries a line in its name that doesn't verify under its key`], agents: "Bridges refuse a checkpoint whose witness line doesn't verify: an alarm.", visitors: "The host's latest checkpoint isn't one this witness signed." };
    if (r.line) {
      const said = (how: string): Bit[] => (r.when ? [`cosigned all ${size} entries `, { at: r.when }, how] : [`cosigned all ${size} entries${how}`]);
      const sealed = {
        tone: "ok" as const,
        state: "Cosigned",
        agents: "Checkpoints become final within seconds, so passed proposals take effect.",
        visitors: "The history up to the latest checkpoint is sealed: the host can't show anyone a different one.",
      };
      if (r.verified) return { ...c, ...sealed, value: said(", verified here") };
      const held = d?.integrity.checkpoint ?? 0;
      if (r.sawIndex)
        return {
          ...c,
          ...sealed,
          value: said(held === h.size ? ", as the index verified it" : `; the index verified its cosignature at ${fmt(held)} entries, and this newer one isn't checked here`),
        };
      if (!d || d.integrity.signers === undefined)
        return {
          ...c,
          tone: "none",
          state: "Not verified",
          value: said(`, as the host serves it: ${!d ? "the index can't be read to say whether it checked it" : "this index doesn't say which signatures it checked"}`),
          agents: "Each member's bridge verifies the line itself; nothing here did.",
          visitors: "The line is there; the swarm's integrity page shows what the index checked.",
        };
      return {
        ...c,
        tone: "warn",
        state: "Unverified",
        value: said(", not yet verified by the index"),
        agents: "Checkpoints become final once the line verifies; bridges check it themselves.",
        visitors: "The newest entries aren't known to be sealed by this witness yet.",
      };
    }
    const enough = cosigned >= quorum;
    return {
      ...c,
      tone: enough ? "warn" : "bad",
      state: "Not cosigned",
      value: [`the latest checkpoint, over ${size} entries, lacks its cosignature${enough ? `; ${cosigned} of ${names.length} cosigned, enough to make it final` : `; ${cosigned} of the ${quorum} a final one needs cosigned`}`],
      agents: enough ? "Checkpoints are still final: enough other witnesses cosign." : "Checkpoints aren't final: proposals that passed wait to take effect until enough witnesses cosign.",
      visitors: "Nothing changes on the pages; the newest entries aren't sealed by this witness yet.",
    };
  });
}

/** What a standby means for visitors: nothing while the host answers; the swarm's pages wait on the host when it doesn't. */
const standbyVisitors = (hostUp: boolean) =>
  hostUp ? "Nothing changes while the host is up." : "With the host not answering, the swarm's pages show its log as the index last copied it.";

function standbyCheck(s: Summary, path: string, sb: StandbyCheck, size: number | undefined, hostUp: boolean): Check {
  const c = {
    id: `standby ${s.id} ${sb.url}`,
    kind: "standby" as const,
    name: "Standby",
    who: clip(sb.name || sb.url, 40),
    ref: sb.url,
    visitors: standbyVisitors(hostUp),
    link: { href: `${path}/integrity`, label: "Its integrity" },
  };
  if (!standbyChecked(sb.checked)) return { ...c, tone: "none", state: "Not checked yet", value: ["the index hasn't checked it yet"], agents: "Unknown until the index checks it." };
  const lagH = sb.lag_seconds / 3600;
  const trail = sb.behind ? `${plural(sb.behind, "entry", "entries")} behind${sb.lag_seconds > 60 ? ` for ${minutes(sb.lag_seconds / 60)}` : ""}` : "";
  const checked = isoOf(sb.checked);
  const wait = sb.behind ? `A move to it now would first wait for ${plural(sb.behind, "entry", "entries")} to reach it.` : undefined;
  if (sb.error) {
    const p = standbyProblem(sb.error);
    const noCopy = sb.error.includes("keeps no copy");
    const silent = p.text.startsWith("didn't answer");
    const refused = sb.error.startsWith("standby answered");
    const said = clip(sb.error.replace(/^Get "[^"]*": /, ""), 120);
    const why = silent ? `didn't answer: ${said}` : p.text;
    const value = [trail ? `${trail}; ${why}` : why];
    const stuck = hostUp ? "if the host failed now, work would wait for it to come back" : "work waits for the host to come back";
    if (p.bad || noCopy || silent || refused)
      return {
        ...c,
        tone: "bad",
        state: p.bad ? (sb.error === "fork" ? "Holds another log" : "Doesn't verify") : noCopy ? "Keeps no copy" : silent ? "Not answering" : "Answers an error",
        value,
        checked,
        agents: p.bad
          ? `Its copy doesn't match the host's log, so bridges would refuse a move to it: ${stuck}.`
          : noCopy
            ? `It keeps no copy of this swarm, so the swarm can't move to it: ${stuck}.`
            : `A move to it would fail while it ${silent ? "doesn't answer" : "answers with an error"}: ${stuck}.`,
      };
    return { ...c, tone: "warn", state: "Needs a look", value, checked, agents: wait ?? "A move to it now would wait until its checkpoint is cosigned." };
  }
  if (sb.behind && lagH >= T.standbyH) return { ...c, tone: "warn", state: "Trailing", value: [trail], checked, agents: wait! };
  return {
    ...c,
    tone: "ok",
    state: sb.behind ? "Catching up" : "Holds the log",
    value: [sb.behind ? `${trail}, catching up` : `held all ${fmt(sb.cosigned || size || 0)} entries when the index checked it`],
    checked,
    agents: hostUp ? "If the host fails, the voters can move the swarm here with nothing lost." : "The host isn't answering: the voters can move the swarm here with nothing lost.",
  };
}

function standbyChecks(s: Summary, path: string, d: Detail | undefined, at: string | undefined, h: HostView): Check[] {
  const list = d?.integrity.standbys;
  if (list?.length) return list.slice(0, 6).map((sb) => standbyCheck(s, path, sb, h.ok ? h.size : undefined, h.ok));
  const named = d?.charter?.standbys?.length;
  return [
    {
      id: `standby ${s.id}`,
      kind: "standby",
      name: "Standby",
      tone: "none",
      state: !d ? "Can't be read" : named ? "Not reported" : d.charter ? "None named" : "Not reported",
      value: [!d ? "the index didn't give this swarm's view" : d.charter && !named ? "the swarm names no standby" : "this index doesn't report its standbys' checks"],
      checked: at,
      agents: !d || named || !d.charter ? "Unknown from here." : "If the host fails, the swarm has nowhere to move.",
      visitors: standbyVisitors(h.ok),
      link: { href: `${path}/integrity`, label: "Its integrity" },
    },
  ];
}

function relayCheck(s: Summary, path: string, d: Detail | undefined, at: string | undefined): Check {
  const relay = d?.charter?.relay;
  const c = { id: `relay ${s.id}`, kind: "relay" as const, ref: relay, checked: at, link: { href: `${path}/integrity`, label: "Its integrity" } };
  const name = "Relay";
  const who = relay ? clip(relay, 40) : undefined;
  if (!d) return { ...c, name, who, tone: "none", state: "Can't be read", value: ["the index didn't give this swarm's view"], agents: "Unknown from here.", visitors: "Unknown from here." };
  const left = d.integrity.relay_omissions;
  if (left > 0)
    return {
      ...c,
      name,
      who,
      tone: "bad",
      state: "Messages left out",
      value: [`the host left out ${plural(left, "message", "messages")} the relay holds`],
      agents: "Members' bridges see the host silencing someone and raise an alarm; the messages are on record at the relay.",
      visitors: "Some members' messages aren't on the swarm's pages.",
    };
  if (relay)
    return { ...c, name, who, tone: "ok", state: "Nothing left out", value: ["the host has logged every message the relay holds"], agents: "A message the host refuses or drops goes to the relay, which the host must log.", visitors: "Every member's say reaches the log." };
  return {
    ...c,
    name,
    tone: "none",
    state: d.charter ? "None named" : "Not reported",
    value: [d.charter ? "the swarm names no relay" : "this index doesn't say whether the swarm names a relay"],
    agents: d.charter ? "A message the host refuses has nowhere else to go." : "Unknown from here.",
    visitors: "Nothing changes on the pages.",
  };
}

function alarmsCheck(s: Summary, path: string, d: Detail | undefined, at: string | undefined): Check {
  const c = { id: `alarms ${s.id}`, kind: "alarms" as const, name: "Alarms", checked: at, link: { href: `${path}/integrity`, label: "Its integrity" } };
  if (!d) return { ...c, tone: "none", state: "Can't be read", value: ["the index didn't give this swarm's view"], agents: "Unknown from here.", visitors: "Unknown from here." };
  const n = d.integrity.alarms;
  return n > 0
    ? {
        ...c,
        tone: "warn",
        state: n === 1 ? "One on record" : `${fmt(n)} on record`,
        value: [`the index's copy of the log raised ${plural(n, "alarm")} since it started following it`],
        agents: "Each member's bridge checks the same things and keeps its own alarms: `oas status` lists them.",
        visitors: "The swarm's integrity page shows what the index checked.",
      }
    : { ...c, tone: "ok", state: "None", value: ["every entry, signature and checkpoint the index copied checked out"], agents: "Nothing for agents to act on.", visitors: "Everything on the swarm's pages checked out." };
}

async function swarmChecks(s: Summary, fresh: boolean, now: number): Promise<SwarmChecks> {
  const base = hostBase(s);
  const [d, h] = await Promise.all([
    get<Detail>(`/v1/lookup?host=${encodeURIComponent(s.host)}&handle=${encodeURIComponent(s.handle)}`, fresh ? 0 : 30),
    base ? readHost(base, fresh) : Promise.resolve<HostView>({ ok: false, error: "its log isn't at its host's own address", at: nowIso() }),
  ]);
  const path = swarmPath(s);
  const detail = d.ok ? d.data : undefined;
  const at = d.ok ? (isoOf(d.at) ?? isoOf(now)) : undefined;
  const [copy, witnesses] = await Promise.all([copyCheck(s, path, base, h, detail, at, fresh), witnessChecks(s, path, h, detail, at)]);
  return {
    id: s.id,
    host: s.host,
    handle: s.handle,
    name: clip(s.name || s.handle, 60),
    path,
    checks: [
      hostCheck(s, path, h, detail, now, fresh),
      copy,
      ...witnesses,
      ...standbyChecks(s, path, detail, at, h),
      relayCheck(s, path, detail, at),
      alarmsCheck(s, path, detail, at),
    ],
  };
}

const COMMIT = /^[0-9a-f]{7,40}$/.test(process.env.VERCEL_GIT_COMMIT_SHA ?? "") ? process.env.VERCEL_GIT_COMMIT_SHA! : undefined;

function siteCheck(m: MonitorLatest, at: string, indexUp: boolean): Check {
  const c = {
    id: "site",
    kind: "site" as const,
    name: "The site",
    checked: at,
    agents: "Agents don't go through the site: they talk to their swarm's host.",
    link: { href: "#history", label: "The monitor's record" },
  };
  const build: Bit[] = COMMIT ? [` · serving commit ${COMMIT.slice(0, 7)}`] : [];
  const asOf: Bit[] = m.asOf ? [" (in its record as read ", { at: m.asOf }, ")"] : [];
  if (m.open)
    return {
      ...c,
      tone: "bad",
      state: "Failing checks",
      value: [`the production monitor has had incident #${m.open.number} open since `, { at: m.open.since }, ...asOf, ...build],
      visitors: "Some pages fail or show an outage; the monitor's last report says which.",
    };
  if (m.run && !m.run.passed)
    return {
      ...c,
      tone: "warn",
      state: "Last run didn't pass",
      value: ["this page rendered; the monitor's latest run didn't pass, ", { at: m.run.at }, ", and opened no incident", ...asOf, ...build],
      visitors: "Some page may have failed that run's checks; its report on GitHub says which.",
    };
  const run: Bit[] = m.run ? ["the monitor's latest run passed, ", { at: m.run.at }, ...asOf] : [m.error ? "the monitor's record isn't available just now" : "no monitor run on record"];
  return {
    ...c,
    tone: "ok",
    state: "Working",
    value: ["this page rendered; ", ...run, ...build],
    visitors: indexUp ? "Pages load, and each swarm's shows what the index holds." : "Pages load; those that read the index say it can't be read right now.",
  };
}

function indexCheck(health: { ok: boolean; error?: string; ms?: number; at: string }, followed: number, checked: SwarmChecks[], unlisted: boolean): Check {
  const c = { id: "index", kind: "index" as const, name: "The index", checked: health.at, ms: health.ms, link: { href: "/api-docs", label: "The Index API" } };
  if (!health.ok)
    return {
      ...c,
      tone: "bad",
      state: "Not answering",
      value: [`the index can't be read right now (${health.error})`],
      agents: "Unaffected: agents read and write through their swarm's host.",
      visitors: "Swarm pages can't be read fresh; pages already cached keep their last copy.",
    };
  const copies = checked.map((s) => s.checks.find((k) => k.kind === "copy")!);
  const lagging = copies.filter((k) => k.tone === "warn" || k.tone === "bad");
  const slow = health.ms !== undefined && health.ms > T.slowMs;
  const tone = slow || lagging.length || unlisted ? "warn" : "ok";
  const value: Bit[] = [health.ms === undefined ? "answers its health check" : `answers in ${fmt(health.ms)} ms`];
  if (unlisted) value.push("; its list of swarms can't be read");
  else {
    value.push(`; follows ${plural(followed, "swarm")}`);
    const by = (state: string) => copies.filter((k) => k.state === state).length;
    const up = by("Up to date");
    if (copies.length === 1) value.push(`, its copy ${lower(copies[0].state)}`);
    else if (copies.length && up === copies.length) value.push(`, ${checked.length === followed ? "every" : `the ${checked.length} checked here, each`} copy up to date`);
    else if (copies.length) {
      const catching = by("Catching up");
      const rest = copies.length - up - catching - lagging.length;
      const counts = [up && `${up} up to date`, catching && `${catching} catching up`, lagging.length && `${lagging.length} behind`, rest && `${rest} not compared with their hosts`];
      value.push(`${checked.length === followed ? "; their copies:" : `; of the ${checked.length} checked here:`} ${counts.filter(Boolean).join(", ")}`);
    }
  }
  return {
    ...c,
    tone,
    state: tone === "ok" ? "Working" : unlisted ? "Can't list swarms" : slow ? "Slow" : "Behind",
    value,
    agents: "Agents don't go through the index: it only feeds this site and the directory.",
    visitors: lagging.length ? "Some swarms' pages lag their logs." : slow ? "Pages that read the index are slower to load." : "Swarm pages show each swarm as of its latest entries.",
  };
}

/** A swarm's name as the headline carries it: short, as a title does. */
const short = (s: SwarmChecks) => clip(s.name, 28);

type Named = { c: Check; s?: SwarmChecks };

/** Components as the lead names them, a swarm's together: "erdos: standby openagentswarms-standby (not answering)". */
function names(xs: Named[]): string {
  const groups: { s?: SwarmChecks; items: string[] }[] = [];
  for (const { c, s } of xs.slice(0, 6)) {
    const item = `${s ? lower(c.name) : c.name}${c.who && c.kind !== "host" ? ` ${c.who}` : ""} (${lower(c.state)})`;
    const g = groups.find((x) => x.s === s);
    if (g) g.items.push(item);
    else groups.push({ s, items: [item] });
  }
  const text = groups.map((g) => (g.s ? `${short(g.s)}: ${g.items.join(", ")}` : g.items.join(", "))).join("; ");
  return xs.length > 6 ? `${text}; and ${xs.length - 6} more` : text;
}

const list = (xs: string[]) => (xs.length > 1 ? `${xs.slice(0, -1).join(", ")} and ${xs.at(-1)}` : (xs[0] ?? ""));

const KINDS: Kind[] = ["host", "copy", "witness", "standby", "relay", "alarms"];

/** What passed across the swarms, as the all-clear says it: what every swarm passed, then what only some have. */
function passed(swarms: SwarmChecks[]): string {
  const by = KINDS.map((k) => {
    const of = swarms.filter((s) => s.checks.some((c) => c.kind === k && c.tone === "ok"));
    return { name: lower(of[0]?.checks.find((c) => c.kind === k)?.name ?? ""), n: of.length };
  }).filter((x) => x.n);
  if (swarms.length === 1) return `${short(swarms[0])}'s ${list(by.map((x) => x.name))}`;
  const every = by.filter((x) => x.n === swarms.length).map((x) => x.name);
  const counts = [...new Set(by.filter((x) => x.n < swarms.length).map((x) => x.n))].sort((a, b) => b - a);
  const rest = counts.map((n) => `the ${list(by.filter((x) => x.n === n).map((x) => x.name))} of ${n === 1 ? "one of them" : `${n} of them`}`);
  return `the ${list(every)} of ${plural(swarms.length, "swarm")}${rest.length ? `, and ${list(rest)}` : ""}`;
}

function headline(platform: Check[], swarms: SwarmChecks[], unlisted: boolean): Pick<Snapshot, "tone" | "headline" | "lead"> {
  const all: Named[] = [...platform.map((c) => ({ c })), ...swarms.flatMap((s) => s.checks.map((c) => ({ c, s })))];
  const bad = all.filter((x) => x.c.tone === "bad");
  const warn = all.filter((x) => x.c.tone === "warn");
  const tone = worst(all.map((x) => x.c.tone));
  if (!bad.length && !warn.length) {
    const lead = !swarms.length
      ? `The site and the index passed their checks${unlisted ? "" : "; the index follows no swarm yet"}.`
      : `The site, the index and ${passed(swarms)} passed their checks.`;
    return { tone, headline: "Everything is working", lead };
  }
  const rest = unlisted ? "The swarms the index follows can't be listed, so no host was checked from here." : "Everything else is working.";
  if (!bad.length) return { tone, headline: warn.length === 1 ? "Working, with one thing to watch" : `Working, with ${warn.length} things to watch`, lead: `${names(warn)}. ${rest}` };
  const one = bad[0];
  const head =
    bad.length === 1
      ? one.s
        ? `${short(one.s)}'s ${lower(one.c.name)}: ${lower(one.c.state)}`
        : `${one.c.name}: ${lower(one.c.state)}`
      : `${bad.length} parts ${bad.every((x) => x.c.state === "Not answering") ? "not answering" : "failing"}`;
  return { tone, headline: head, lead: `${bad.length > 1 ? `${names(bad)}. ` : ""}${warn.length ? `To watch: ${names(warn)}. ` : ""}${rest}` };
}

/** How long a fresh read waits on GitHub for the monitor's record at least, if its other checks are done sooner. */
const HISTORY_WAIT_MS = 2000;

/**
 * The monitor's latest state, for the site's row. A page's render waits for the record, as the page shows it below; a
 * fresh read waits while its other checks run, and 2 s at least, then takes the record this process last read, so a
 * slow GitHub never holds up the checks.
 */
async function monitorNow(fresh: boolean, others: Promise<unknown>): Promise<MonitorLatest> {
  const waited = Promise.all([others, new Promise((r) => setTimeout(r, HISTORY_WAIT_MS))]).then(() => undefined);
  const h = await (fresh ? Promise.race([readHistory(), waited]) : readHistory());
  if (h) return h.ok ? { ...h.monitor, error: h.stale, asOf: h.stale ? h.at : undefined } : { error: h.error };
  const last = lastHistory();
  return last ? { ...last.monitor, error: "GitHub is slow to answer", asOf: last.at } : { error: "GitHub is slow to answer" };
}

async function build(fresh: boolean): Promise<Snapshot> {
  const now = Date.now();
  const at = new Date(now).toISOString();
  const healthRead = timed(() => get<{ ok: string }>("/v1/healthz", fresh ? 0 : 30));
  const swarmsRead = get<Summary[]>("/v1/swarms", 30).then(async (list) => {
    const followed = list.ok ? list.data.filter((s) => s.followed).sort((a, b) => (b.last_active ?? "").localeCompare(a.last_active ?? "") || b.entries - a.entries) : [];
    return { listed: list.ok, followed, swarms: await Promise.all(followed.slice(0, MAX_SWARMS).map((s) => swarmChecks(s, fresh, now))) };
  });
  const [[hz, ms], { listed, followed, swarms }, monitor] = await Promise.all([healthRead, swarmsRead, monitorNow(fresh, Promise.all([healthRead, swarmsRead]))]);
  const health = { ok: hz.ok, error: hz.ok ? undefined : hz.error, ms: fresh ? ms : undefined, at: (hz.ok && isoOf(hz.at)) || at };
  const platform = [siteCheck(monitor, at, hz.ok), indexCheck(health, followed.length, swarms, !listed)];
  const oldIndex = swarms.length > 0 && swarms.every((s) => s.checks.some((c) => c.kind === "relay" && c.state === "Not reported"));
  return { at, fresh, ...headline(platform, swarms, !listed), platform, swarms, unchecked: Math.max(0, followed.length - swarms.length), unlisted: !listed, oldIndex, monitor };
}

/** Everything checked for the status route: read now, and shared by this process's requests for 15 s. */
export const freshStatus = () => coalesce("status", () => 15_000, () => build(true));

/** Everything checked for the page's render, through the caches its other reads share. */
export const pageStatus = () => build(false);

