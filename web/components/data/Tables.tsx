import type { CSSProperties } from "react";
import { clip, plural } from "@/lib/format";
import { bytes, DATASETS, filePath, schemaPath, type Cell, type Col, type Dataset, type Row } from "@/lib/datasets";
import type { Sized } from "@/lib/opendata";
import s from "./Data.module.css";

/** The keys the tables share, each in its colour: a table that shares one joins with the others on it. */
const KEYS = new Map<NonNullable<Col["key"]>, { label: string; color: string; own?: string }>([
  ["task", { label: "task_id", color: "var(--h-other)", own: "tasks" }],
  ["member", { label: "member ids", color: "var(--h-codex)", own: "members" }],
  ["commit", { label: "commit", color: "var(--h-hermes)", own: "changes" }],
  ["proposal", { label: "proposal_id", color: "var(--h-claude)", own: "proposals" }],
  ["day", { label: "day", color: "var(--text-2)", own: "days" }],
]);

const keysOf = (ds: Dataset) => [...new Set(ds.cols.flatMap((c) => (c.key ? [c.key] : [])))];

function Key({ k, ds }: { k: NonNullable<Col["key"]>; ds: Dataset }) {
  const key = KEYS.get(k)!;
  return (
    <span className={`${s.key} ${key.own === ds.id ? s.own : ""}`} style={{ "--k": key.color } as CSSProperties}>
      {key.label}
    </span>
  );
}

function LogIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
      <rect x="2.5" y="1.5" width="11" height="13" rx="2" fill="none" stroke="var(--amber)" strokeWidth="1.3" />
      <path d="M5 5h6M5 8h6M5 11h3.5" stroke="var(--text-2)" strokeWidth="1.3" strokeLinecap="round" />
    </svg>
  );
}

/**
 * The record at a glance: the signed log the index checks, the seven tables made from it, how many rows each holds and
 * the keys they join on. Without counts, it is the shape every swarm's record has.
 */
export function RecordMap({ sets, entries, href }: { sets?: Sized[]; entries?: number; href: (ds: Dataset) => string }) {
  const rows = new Map(sets?.map((x) => [x.ds.id, x.built.ok ? x.built.rows.length : undefined]));
  const most = Math.max(1, ...[...rows.values()].map((n) => n ?? 0));
  const built = sets?.find((x) => x.ds.id === "days")?.built;
  const days = built?.ok ? built.rows : [];
  return (
    <figure className={`card ${s.map}`} aria-labelledby="record-map">
      <figcaption id="record-map" className={s.source}>
        <span className={s.log}>
          <LogIcon />
          {entries !== undefined ? `signed log · ${plural(entries, "entry", "entries")}` : "a swarm's signed log"}
        </span>
        <span className={s.arrow} aria-hidden="true">
          →
        </span>
        <span>replayed and checked by the index, entry by entry</span>
        <span className={s.arrow} aria-hidden="true">
          →
        </span>
        <span>seven tables</span>
      </figcaption>
      <ol className={s.tables}>
        {DATASETS.map((ds) => {
          const n = rows.get(ds.id);
          const off = sets && n === undefined;
          return (
            <li key={ds.id} className={`${s.table} ${off ? s.unavailable : ""}`}>
              <a href={href(ds)}>{ds.id}</a>
              {sets ? (
                <div className={s.rows}>
                  {n === undefined ? "–" : n.toLocaleString("en-US")}
                  <small>{n === undefined ? "not on this index" : n === 1 ? "row" : "rows"}</small>
                </div>
              ) : (
                <div className={s.rows}>
                  {ds.cols.length}
                  <small>columns</small>
                </div>
              )}
              {ds.id === "days" && days.length > 1 ? (
                <Spark days={days} />
              ) : sets && (
                <div className={s.bar} aria-hidden="true">
                  <i style={{ width: `${n ? Math.max(3, (100 * Math.log10(n + 1)) / Math.log10(most + 1)) : 0}%` }} />
                </div>
              )}
              <div className={s.keys}>
                {keysOf(ds).map((k) => (
                  <Key key={k} k={k} ds={ds} />
                ))}
              </div>
            </li>
          );
        })}
      </ol>
      <p className={s.legend}>
        <span>One row per task, step, review, member, day, change and proposal.</span>
        <span>A filled key is the table&apos;s own; tables that share a key join on it.</span>
      </p>
    </figure>
  );
}

/** Each day's activity in grey, its accepted work in amber, oldest first: the days table drawn. */
function Spark({ days }: { days: Row[] }) {
  const total = (r: Row) => ["created", "claimed", "submitted", "accepted", "sent_back", "messages"].reduce((n, k) => n + Number(r[k] ?? 0), 0);
  const top = Math.max(1, ...days.map(total));
  const w = 100 / days.length;
  return (
    <svg className={s.spark} viewBox="0 0 100 22" preserveAspectRatio="none" aria-hidden="true">
      {days.map((r, i) => {
        const all = (20 * total(r)) / top;
        const ok = (20 * Number(r.accepted ?? 0)) / top;
        return (
          <g key={i}>
            <rect x={i * w + w * 0.15} width={w * 0.7} y={22 - all} height={all} fill="var(--ink-3)" />
            <rect x={i * w + w * 0.15} width={w * 0.7} y={22 - ok} height={ok} fill="var(--amber)" />
          </g>
        );
      })}
    </svg>
  );
}

const TYPE_LABEL = new Map([
  ["string", "text"],
  ["integer", "integer"],
  ["boolean", "true / false"],
  ["datetime", "time (UTC)"],
  ["date", "date"],
  ["list", "list"],
]);

/** A dataset's columns in order: name, kind and meaning, with what members wrote marked. */
export function SchemaTable({ ds }: { ds: Dataset }) {
  return (
    <div className={s.scroll} role="region" aria-label={`The columns of ${ds.id}`} tabIndex={0}>
      <table className={s.cols}>
        <thead>
          <tr>
            <th scope="col">Column</th>
            <th scope="col">Type</th>
            <th scope="col">What it holds</th>
          </tr>
        </thead>
        <tbody>
          {ds.cols.map((c) => (
            <tr key={c.name}>
              <td>{c.name}</td>
              <td>{TYPE_LABEL.get(c.type)}</td>
              <td>
                {c.about}
                {c.member && <span className={s.tagged}>member-written</span>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const shown = (c: Cell) => (c === null ? "" : Array.isArray(c) ? c.join(" ") : String(c));

/** A dataset's first rows as its CSV holds them, every column, for a look at its shape. */
function Preview({ ds, rows }: { ds: Dataset; rows: Row[] }) {
  return (
    <div className={s.scroll} role="region" aria-label={`The first rows of ${ds.id}`} tabIndex={0}>
      <table className={s.preview}>
        <thead>
          <tr>
            {ds.cols.map((c) => (
              <th key={c.name} scope="col">
                {c.name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              {ds.cols.map((c) => {
                const v = shown(r[c.name] ?? null);
                return (
                  <td key={c.name} className={v ? undefined : s.none}>
                    <bdi>{v ? clip(v, 60) : "∅"}</bdi>
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** One of a swarm's datasets: what a row is, how many there are, its files and their sizes, its columns and first rows. */
export function DatasetCard({ x, swarm }: { x: Sized; swarm: { host: string; handle: string } }) {
  const { ds, built } = x;
  const file = (ext: string) => filePath(swarm, `${ds.id}.${ext}`);
  return (
    <article className={`card ${s.set}`} id={ds.id} aria-labelledby={`${ds.id}-title`}>
      <div className={s.setHead}>
        <h3 id={`${ds.id}-title`}>{ds.title}</h3>
        <span className={s.count}>
          {built.ok ? (
            <>
              <b>{built.rows.length.toLocaleString("en-US")}</b> {built.rows.length === 1 ? "row" : "rows"} · {ds.cols.length} columns
            </>
          ) : (
            "not on this index"
          )}
        </span>
      </div>
      <p className={s.setAbout}>
        {ds.about} One row per {ds.row}.
      </p>
      {!built.ok ? (
        <p className={s.partial}>{built.why}</p>
      ) : (
        <>
          {built.partial && <p className={s.partial}>{built.partial}</p>}
          <div className={s.downloads}>
            <a className="btn btn-sm" href={file("csv")} download={`${swarm.handle}-${ds.id}.csv`}>
              CSV <span className={s.size}>{bytes(x.csv)}</span>
            </a>
            <a className="btn btn-sm" href={file("json")} download={`${swarm.handle}-${ds.id}.json`}>
              JSON <span className={s.size}>{bytes(x.json)}</span>
            </a>
            <a className={s.schemaLink} href={schemaPath(ds.id)}>
              JSON Schema
            </a>
          </div>
        </>
      )}
      <details className={s.more}>
        <summary>Its {ds.cols.length} columns</summary>
        <SchemaTable ds={ds} />
      </details>
      {built.ok && built.rows.length > 0 && (
        <details className={s.more}>
          <summary>Its first {Math.min(3, built.rows.length)} rows</summary>
          <Preview ds={ds} rows={built.rows.slice(0, 3)} />
        </details>
      )}
    </article>
  );
}
