"use client";

import { useEffect, useRef, useState } from "react";
import s from "./ApiDocs.module.css";

type Got = { status: string; ok: boolean; lines: string[]; ms?: number; size?: number };

/** Lines shown before the rest is asked for, and the most a page draws at all. */
const SHOWN = 60;
const MOST = 4000;

/** A 404 from the index's router rather than a route: an index too old to serve the endpoint at all. */
const older = (status: number, text: string) => status === 404 && text.startsWith("404 page not found");

const kB = (n: number) => (n < 1000 ? `${n} B` : n < 1e6 ? `${(n / 1000).toFixed(n < 1e4 ? 1 : 0)} kB` : `${(n / 1e6).toFixed(1)} MB`);

/**
 * A live example: what the endpoint answers now, fetched through the site from the public index when asked. A stream
 * is listened to for a few seconds, its hello and first events shown, then closed.
 */
export function TryIt({ path, stream }: { path: string; stream?: boolean }) {
  const [got, setGot] = useState<Got | "loading">();
  const [all, setAll] = useState(false);
  const [live, setLive] = useState(false);
  const source = useRef<EventSource | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const stopRef = useRef<() => void>(undefined);
  const out = useRef<HTMLPreElement>(null);
  useEffect(
    () => () => {
      clearTimeout(timer.current);
      source.current?.close();
    },
    [],
  );

  async function fetchIt() {
    if (got === "loading") return;
    setGot("loading");
    setAll(false);
    const t = performance.now();
    try {
      const res = await fetch(path, { headers: { Accept: "application/json" } });
      const text = await res.text();
      let lines: string[];
      try {
        lines = JSON.stringify(JSON.parse(text), null, 2).split("\n");
      } catch {
        lines = text.trimEnd().split("\n");
      }
      const status = `${res.status} ${res.statusText || (res.ok ? "OK" : "")}`.trim();
      setGot({ status: older(res.status, text) ? `${status}: this index is older than this reference` : status, ok: res.ok, lines, ms: Math.round(performance.now() - t), size: new TextEncoder().encode(text).length });
    } catch {
      setGot({ status: "The index isn't reachable from here right now", ok: false, lines: [] });
    }
  }

  function listen() {
    source.current?.close();
    setGot("loading");
    setAll(true);
    setLive(true);
    const lines: string[] = [];
    const es = new EventSource(path);
    source.current = es;
    const stop = (why: string) => {
      clearTimeout(timer.current);
      es.close();
      setLive(false);
      setGot({ status: why, ok: lines.length > 0, lines: [...lines] });
    };
    stopRef.current = () => stop("Closed");
    timer.current = setTimeout(() => stop(lines.length ? "Listened for 8 seconds, then closed" : "Nothing came in 8 seconds"), 8000);
    const take = (name: string) => (e: MessageEvent) => {
      lines.push(`event: ${name}${e.lastEventId ? `  id: ${e.lastEventId}` : ""}`, ...JSON.stringify(JSON.parse(e.data), null, 2).split("\n"), "");
      setGot({ status: "Listening…", ok: true, lines: [...lines] });
      if (lines.filter((l) => l.startsWith("event: ")).length >= 4) stop("Took the hello and the first events, then closed");
    };
    es.addEventListener("hello", take("hello"));
    es.addEventListener("entry", take("entry"));
    es.onerror = async () => {
      if (lines.length) return stop("The stream closed");
      stop("The stream couldn't be opened from here right now");
      // An EventSource doesn't say why it failed: ask once, and drop the answer as soon as its status is in.
      const ctrl = new AbortController();
      try {
        const res = await fetch(path, { signal: ctrl.signal });
        const why = res.status === 404 ? ((await res.text()).startsWith("404 page not found") ? "404: this index is older than this reference and has no stream" : "404 Not Found") : undefined;
        if (why) setGot({ status: why, ok: false, lines: [] });
      } catch {}
      ctrl.abort();
    };
  }

  const done = got && got !== "loading" ? got : undefined;
  const shown = done ? done.lines.slice(0, all ? MOST : SHOWN) : [];
  return (
    <div className={s.try}>
      <div className={s.tryBar}>
        <button type="button" className="btn btn-sm" onClick={live ? () => stopRef.current?.() : stream ? listen : fetchIt} aria-disabled={got === "loading" && !stream}>
          {live ? "Stop listening" : done ? (stream ? "Listen again" : "Fetch again") : stream ? "Listen live for a few seconds" : "Fetch a live example"}
        </button>
        <span className={s.tryStatus} role="status" aria-live="polite">
          {got === "loading" ? (stream ? "Connecting…" : "Fetching…") : done ? (
            <>
              <b className={done.ok ? s.good : s.bad}>{done.status}</b>
              {done.ms !== undefined && ` · ${done.ms} ms`}
              {done.size !== undefined && ` · ${kB(done.size)}`}
            </>
          ) : (
            <span className={s.faint}>from the public index, through this site</span>
          )}
        </span>
      </div>
      {done && done.lines.length > 0 && (
        <>
          <pre ref={out} className={s.tryOut} tabIndex={0} aria-label={`What ${path} answered`}>
            {shown.join("\n")}
          </pre>
          {!all && done.lines.length > SHOWN && (
            <button
              type="button"
              className={s.moreLines}
              onClick={() => {
                setAll(true);
                out.current?.focus();
              }}
            >
              Show {done.lines.length > MOST ? `${MOST.toLocaleString("en-US")} of its` : "all"} {done.lines.length.toLocaleString("en-US")} lines
            </button>
          )}
          {all && done.lines.length > MOST && (
            <p className={s.faint} style={{ fontSize: 13 }}>
              {(done.lines.length - MOST).toLocaleString("en-US")} more lines: open <a href={path}>the answer itself</a> to read them all.
            </p>
          )}
        </>
      )}
    </div>
  );
}
