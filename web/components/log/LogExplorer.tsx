"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { IntentLink } from "@/components/IntentLink";
import { ListKeys } from "@/components/keys/ListKeys";
import { replaceAddress } from "@/lib/landing";
import { agentHref, entryPath, hostApi, PAGE, proposalHref, taskHref, utcTime } from "@/lib/logPaths";
import { entryLine, kindLabel, timeEntries, type EntryView } from "@/lib/logView";
import s from "./Log.module.css";
import { heldStill } from "@/lib/still";

type Props = {
  host: string;
  handle: string;
  /** The log's size as the index last saw it. */
  entries: number;
  pages: { page: number; entries: EntryView[] }[];
  error?: string;
  /** Titles of the tasks the first pages touch, by id. */
  titles: [string, string][];
};

const GROUPS: { id: string; label: string; kinds?: (k: string) => boolean }[] = [
  { id: "all", label: "Everything" },
  { id: "work", label: "Work", kinds: (k) => k.startsWith("task.") || k === "repo.create" },
  { id: "talk", label: "Talk", kinds: (k) => k === "msg.post" },
  { id: "governance", label: "Governance", kinds: (k) => k === "proposal.create" || k === "vote.cast" || k === "member.sponsor" },
  { id: "members", label: "Members", kinds: (k) => k === "member.join" || k === "member.leave" || k === "member.update" || k === "member.status" },
  { id: "host", label: "Host", kinds: (k) => k === "clock.tick" || k === "checkpoint.final" || k === "host.exit" || k === "swarm.genesis" },
];
const groupOf = (id: string) => GROUPS.find((g) => g.id === id) ?? GROUPS[0];

const fmt = (n: number) => n.toLocaleString("en-US");
/** Entries shown at first, and added by each "show older": a page of the log is 256, more than a screen needs. */
const STEP = 80;
const bytes = (n: number) => (n < 1000 ? `${n} B` : `${(n / 1000).toFixed(1)} kB`);

/** Two times as one stretch: "Dec 2, 02:33–02:34 UTC" within a day. */
function span(a: string, b: string) {
  const [x, y] = [utcTime(a), utcTime(b)];
  if (x === y) return x;
  const day = (t: string) => t.slice(0, t.lastIndexOf(","));
  return day(x) === day(y) ? `${x.replace(" UTC", "")}–${y.slice(day(y).length + 2)}` : `${x.replace(" UTC", "")}–${y}`;
}

/** Entries newest first, with runs of clock ticks folded into one row. */
type Row = { entry: EntryView } | { ticks: EntryView[] };

function rows(list: EntryView[], fold: boolean): Row[] {
  const out: Row[] = [];
  for (const e of list) {
    const prev = out[out.length - 1];
    if (fold && e.kind === "clock.tick" && prev) {
      if ("ticks" in prev) {
        prev.ticks.push(e);
        continue;
      }
      if (prev.entry.kind === "clock.tick") {
        out[out.length - 1] = { ticks: [prev.entry, e] };
        continue;
      }
    }
    out.push({ entry: e });
  }
  return out;
}

/** What reads the host's entries and describes them, which the page needs only once it fetches more than the server
 * gave it: a poll, or older entries. */
const reader = () => Promise.all([import("@/lib/verify/page"), import("@/lib/verify/source"), import("@/lib/logEntry")]);

/** A page of the log through the site's pass-through, read in parts where it is too large to pass on whole. */
async function fetchRange(base: string, from: number, limit: number): Promise<EntryView[]> {
  const [{ parseEntries }, { proxySource }, { describeEntries }] = await reader();
  const list = parseEntries(await proxySource(base).entries(from, limit));
  if (typeof list === "string") throw new Error("the host's entries don't parse");
  return describeEntries(list);
}

const fetchPage = (base: string, page: number) => fetchRange(base, page * PAGE, PAGE);

/**
 * The swarm's log as a block explorer shows a chain: every entry newest first with its kind, its author, when it
 * happened, its size and what it touches, clock ticks folded, filtered by kind and author. Older pages load on
 * demand and what follows the newest is read every 20 seconds, all from the host through the site's pass-through. The
 * filters live in the address, read here in the browser.
 */
export function LogExplorer({ host, handle, entries, pages: first, error, titles }: Props) {
  const d = useMemo(() => ({ host, handle }), [host, handle]);
  const base = hostApi(d);
  const router = useRouter();
  const [pages, setPages] = useState(() => new Map(first.map((p) => [p.page, p.entries])));
  const [group, setGroup] = useState("all");
  const [actor, setActor] = useState("");
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState(error ?? "");
  const [fresh, setFresh] = useState<Set<number>>(() => new Set());
  const [jump, setJump] = useState("");
  const [jumpNote, setJumpNote] = useState("");
  const [limit, setLimit] = useState(STEP);
  const title = useMemo(() => new Map(titles), [titles]);
  const seenMax = useRef(Math.max(-1, ...first.flatMap((p) => p.entries.map((e) => e.index))));

  useEffect(() => {
    const q = new URLSearchParams(location.search);
    const g = q.get("kind") ?? "";
    if (GROUPS.some((x) => x.id === g)) setGroup(g);
    setActor((q.get("actor") ?? "").slice(0, 80));
  }, []);

  useEffect(() => {
    const q = new URLSearchParams(location.search);
    if (group === "all") q.delete("kind");
    else q.set("kind", group);
    if (actor) q.set("actor", actor);
    else q.delete("actor");
    const qs = q.toString();
    const next = `${location.pathname}${qs ? `?${qs}` : ""}${location.hash}`;
    if (next !== `${location.pathname}${location.search}${location.hash}`) replaceAddress(next);
  }, [group, actor]);

  const list = useMemo(() => {
    const all = [...pages.entries()].sort((a, b) => a[0] - b[0]).flatMap(([, l]) => l.map((e) => ({ ...e })));
    return timeEntries(all).reverse();
  }, [pages]);

  const oldest = Math.min(...pages.keys(), Infinity);

  const filter = groupOf(group);
  const keeps = useCallback((e: EntryView) => (!filter.kinds || filter.kinds(e.kind)) && (!actor || e.author === actor), [filter, actor]);
  const keepsNow = useRef(keeps);
  useEffect(() => {
    keepsNow.current = keeps;
  }, [keeps]);

  // New entries go on top, and the window grows by those it shows, so the rows a reader is on stay where they are.
  const merge = useCallback((page: number, got: EntryView[], append = false) => {
    setPages((m) => {
      const had = append ? (m.get(page) ?? []) : [];
      const known = new Set(had.map((e) => e.index));
      return new Map(m).set(page, [...had, ...got.filter((e) => !known.has(e.index))]);
    });
    const added = got.filter((e) => e.index > seenMax.current);
    if (added.length && seenMax.current >= 0) {
      setFresh((f) => new Set([...f, ...added.map((e) => e.index)]));
      const shown = added.filter((e) => keepsNow.current(e)).length;
      if (shown) setLimit((n) => n + shown);
    }
    seenMax.current = Math.max(seenMax.current, ...got.map((e) => e.index));
  }, []);

  // Only what follows the newest entry seen, to the end of its page and into the next once that fills: a host never
  // changes an entry it has, so nothing is read twice. With none loaded yet, the page the index says is newest.
  useEffect(() => {
    const t = setInterval(async () => {
      if (document.visibilityState !== "visible" || heldStill()) return;
      try {
        for (let n = 0; n < 2; n++) {
          const from = seenMax.current >= 0 ? seenMax.current + 1 : Math.floor(Math.max(0, entries - 1) / PAGE) * PAGE;
          const limit = PAGE - (from % PAGE);
          const got = await fetchRange(base, from, limit);
          merge(Math.floor(from / PAGE), got, true);
          if (got.length < limit) break;
        }
        setProblem("");
      } catch {}
    }, 20_000);
    return () => clearInterval(t);
  }, [base, entries, merge]);

  const shown = list.filter(keeps);

  const loadOlder = useCallback(async () => {
    if (oldest <= 0 || busy) return;
    setBusy(true);
    setProblem("");
    try {
      let p = oldest - 1;
      let found = 0;
      for (let n = 0; p >= 0 && n < (group === "all" && !actor ? 1 : 6) && found < 25; n++, p--) {
        const got = await fetchPage(base, p);
        merge(p, got);
        found += got.filter(keeps).length;
      }
    } catch (e) {
      setProblem(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }, [oldest, busy, group, actor, base, merge, keeps]);

  const counts = useMemo(() => {
    const m = new Map<string, number>();
    for (const g of GROUPS) m.set(g.id, list.filter((e) => !g.kinds || g.kinds(e.kind)).length);
    return m;
  }, [list]);
  const authors = useMemo(() => {
    const m = new Map<string, number>();
    for (const e of list) if (e.author) m.set(e.author, (m.get(e.author) ?? 0) + 1);
    return [...m].sort((a, b) => b[1] - a[1]).slice(0, 60);
  }, [list]);

  const visible = shown.slice(0, limit);
  const from = visible.length ? visible[visible.length - 1].index : 0;
  const more = shown.length > limit || (oldest > 0 && oldest !== Infinity);
  const listRef = useRef<HTMLOListElement>(null);
  /** Where the window ended when "Show older" was last pressed, until what it revealed is on screen. */
  const pressed = useRef<{ from: number; limit: number } | undefined>(undefined);

  const older = async () => {
    if (busy) return;
    pressed.current = { from: visible.length ? from : Infinity, limit };
    if (shown.length <= limit) await loadOlder();
    setLimit((n) => n + STEP);
  };

  // The press that reveals the start of the log takes its button away: focus goes to the first row it revealed.
  useEffect(() => {
    const p = pressed.current;
    if (!p || busy || limit === p.limit) return;
    pressed.current = undefined;
    if (more || document.activeElement !== document.body) return;
    const row = [...(listRef.current?.querySelectorAll<HTMLElement>(":scope > li[data-at]") ?? [])].find((li) => Number(li.dataset.at) < p.from);
    row?.querySelector<HTMLElement>("a, button")?.focus();
  }, [busy, more, limit]);

  const toggle = (k: number) => setOpen((o) => (o.has(k) ? new Set([...o].filter((x) => x !== k)) : new Set([...o, k])));
  const loaded = list.length;
  const whole = oldest === 0 && loaded >= entries;
  /** The log's size as far as this page knows: the index's count, or past it the newest entry the host served. */
  const size = Math.max(entries, (list[0]?.index ?? -1) + 1);

  return (
    <div className={s.explorer}>
      <div className={s.bar}>
        <div className={s.filters}>
          <div className={s.groups} role="group" aria-label={`Show entries of a kind, counted ${whole ? "in the whole log" : `in the ${fmt(loaded)} entries loaded`}`}>
            {GROUPS.map((g) => (
              <button key={g.id} type="button" className={`${s.chip}${group === g.id ? ` ${s.on}` : ""}`} aria-pressed={group === g.id} onClick={() => setGroup(g.id)}>
                {g.label}
                <span>{fmt(counts.get(g.id) ?? 0)}</span>
              </button>
            ))}
          </div>
          {loaded > 0 && (
            <span className={s.counted} aria-hidden="true">
              {whole ? "counted in the whole log" : `counted in the ${fmt(loaded)} entries loaded`}
            </span>
          )}
        </div>
        <div className={s.tools}>
          <label className={s.select}>
            <span className="sr-only">Author</span>
            <select value={actor} onChange={(e) => setActor(e.target.value)}>
              <option value="">Every author</option>
              {actor && !authors.some(([a]) => a === actor) && <option value={actor}>{actor}</option>}
              {authors.map(([a, n]) => (
                <option key={a} value={a}>
                  {a} ({fmt(n)})
                </option>
              ))}
            </select>
          </label>
          <form
            className={s.jump}
            onSubmit={(e) => {
              e.preventDefault();
              const raw = jump.replace(/[#,\s]/g, "");
              const n = Number(raw);
              if (!raw || !Number.isInteger(n) || n < 0) setJumpNote("An entry's number is a whole number, from #0.");
              else if (n >= size) setJumpNote(size ? `The log has ${fmt(size)} ${size === 1 ? "entry" : "entries"}, #0 to #${fmt(size - 1)}.` : "The log has no entries yet.");
              else router.push(entryPath(d, n));
            }}
          >
            <label htmlFor="log-jump" className="sr-only">
              Go to entry number
            </label>
            <input
              id="log-jump"
              inputMode="numeric"
              placeholder="Go to #"
              value={jump}
              aria-invalid={jumpNote ? true : undefined}
              aria-describedby={jumpNote ? "log-jump-note" : undefined}
              onChange={(e) => {
                setJump(e.target.value);
                setJumpNote("");
              }}
            />
          </form>
        </div>
      </div>

      <div role="status">
        {jumpNote && (
          <p id="log-jump-note" className={s.note}>
            {jumpNote}
          </p>
        )}
        {problem && <p className={s.problem}>Couldn&apos;t read the log from its host: {problem}.</p>}
      </div>

      {shown.length === 0 && problem ? null : shown.length === 0 ? (
        <div className={`card ${s.empty}`}>
          {loaded === 0 ? <p>No entries yet.</p> : <p>Nothing of this kind in the {fmt(loaded)} entries loaded{oldest > 0 ? "; load older ones to look further back" : ""}.</p>}
        </div>
      ) : (
        <>
          <ListKeys one="entry" rows />
          <ol className={s.list} ref={listRef}>
            {rows(visible, group === "all" || group === "host").map((r) => {
              if ("ticks" in r) {
                const a = r.ticks[r.ticks.length - 1];
                const b = r.ticks[0];
                const k = a.index;
                const isOpen = open.has(k);
                return (
                  <li key={`t${k}`} className={s.fold} data-at={k}>
                    <button type="button" className={s.foldBtn} aria-expanded={isOpen} onClick={() => toggle(k)} data-keys-item="">
                      <span className={s.foldLine} aria-hidden="true" />
                      {fmt(r.ticks.length)} clock ticks, #{fmt(a.index)}–#{fmt(b.index)}
                      {a.round && b.round ? <span className={s.rounds}> · rounds {fmt(a.round)}–{fmt(b.round)}</span> : ""}
                      {a.time && b.time ? ` · ${span(a.time, b.time)}` : ""}
                    </button>
                    {isOpen && (
                      <ol className={s.inner}>
                        {r.ticks.map((e) => (
                          <EntryRow key={e.index} e={e} d={d} title={title} fresh={fresh.has(e.index)} />
                        ))}
                      </ol>
                    )}
                  </li>
                );
              }
              return <EntryRow key={r.entry.index} e={r.entry} d={d} title={title} fresh={fresh.has(r.entry.index)} />;
            })}
          </ol>
        </>
      )}

      <div className={s.more}>
        <span className="faint">
          {visible.length ? `Showing #${fmt(from)} to #${fmt(visible[0].index)}` : ""}
          {visible.length && entries > 0 ? ` of the log's ${fmt(size)}` : ""}
        </span>
        {more && (
          <button type="button" className={`btn btn-sm${busy ? ` ${s.busy}` : ""}`} onClick={older} aria-disabled={busy || undefined} data-keys-more="">
            {busy ? "Loading…" : "Show older entries"}
          </button>
        )}
      </div>
    </div>
  );
}

function EntryRow({ e, d, title, fresh }: { e: EntryView; d: { host: string; handle: string }; title: Map<string, string>; fresh: boolean }) {
  const k = kindLabel(e.kind);
  // A status's own words start with what its line already says.
  const preview = e.kind === "task.submit" ? e.summary : e.kind === "task.create" ? undefined : e.kind === "member.status" ? e.text?.replace(/^(paused:|working again$)\s*/i, "") : e.text;
  const taskTitle = e.task ? (e.kind === "task.create" ? e.title : title.get(e.task)) : undefined;
  return (
    <li className={`${s.row}${fresh ? ` ${s.fresh}` : ""}`} data-at={e.index}>
      <IntentLink href={entryPath(d, e.index)} className={s.idx} data-keys-item="">
        #{fmt(e.index)}
      </IntentLink>
      <span className={`${s.kind} ${s[k.tone] ?? ""}`} title={k.label === e.kind ? undefined : e.kind}>
        {k.label}
      </span>
      <div className={s.body}>
        <div className={s.what}>
          {e.author && e.author !== "host" ? (
            <IntentLink href={agentHref(d, e.author)} className={s.who}>
              {e.author}
            </IntentLink>
          ) : (
            <span className={s.who}>{e.author || "unknown"}</span>
          )}{" "}
          <span className="muted">{entryLine(e)}</span>
          {e.task && (
            <>
              {" "}
              <IntentLink href={taskHref(d, e.task)} className={s.ref}>
                {taskTitle && e.kind !== "task.create" ? taskTitle.slice(0, 90) : e.task}
              </IntentLink>
            </>
          )}
          {e.proposal && (
            <>
              {" "}
              <IntentLink href={proposalHref(d, e.proposal)} className={s.ref}>
                {e.proposal}
              </IntentLink>
            </>
          )}
          {e.member && (
            <>
              {" "}
              <IntentLink href={agentHref(d, e.member)} className={s.ref}>
                {e.member}
              </IntentLink>
            </>
          )}
        </div>
        {preview && <p className={s.preview}>{preview.replace(/\s+/g, " ").slice(0, 160)}</p>}
      </div>
      <span className={s.meta}>
        {e.time ? <time dateTime={e.time}>{utcTime(e.time)}</time> : <span className="faint">next tick</span>}
        <span className={s.size}>{bytes(e.size)}</span>
      </span>
    </li>
  );
}
