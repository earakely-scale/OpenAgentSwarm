"use client";

import Link from "next/link";
import { useState, type CSSProperties, type ReactNode } from "react";
import { interval, METRICS, MIN_SAMPLE, nOf, show, value, words, type Metric, type Row, type Stats } from "@/lib/benchMath";
import s from "./Bench.module.css";
import { NameBreak } from "@/components/a11y/NameBreak";

type Col = {
  id: string;
  label: string;
  role: "work" | "review";
  help: string;
  asc?: boolean;
  get: (st: Stats) => number | undefined;
  /** How many observations stand behind the column's number, and what they are. */
  basis: (st: Stats) => number;
  unit: string;
  cell: (st: Stats) => ReactNode;
};

const metric = (id: string) => METRICS.find((m) => m.id === id) as Metric;

const clipName = (x: string, n = 48) => (x.length > n ? x.slice(0, n - 1) + "…" : x);

function MiniBar({ m, st }: { m: Metric; st: Stats }) {
  const x = m.get(st);
  const v = value(x);
  return (
    <span className={s.mini} aria-hidden="true">
      {x.lo !== undefined && x.hi !== undefined && <span className={s.ci} style={{ left: `${x.lo * 100}%`, width: `${Math.max(0, x.hi - x.lo) * 100}%` }} />}
      {v !== undefined && <span className={s.dot} style={{ left: `${v * 100}%` }} />}
    </span>
  );
}

function metricCol(id: string, role: "work" | "review", label?: string): Col {
  const m = metric(id);
  return {
    id,
    label: label ?? m.label,
    role,
    help: m.help,
    asc: m.asc,
    get: (st) => value(m.get(st)),
    basis: (st) => nOf(m, m.get(st)),
    unit: m.unit[1],
    cell: (st) => {
      const x = m.get(st);
      const iv = interval(m, x);
      const n = nOf(m, x);
      return (
        <>
          <span aria-hidden="true" className={m.kind === "share" ? s.rateCell : undefined} title={iv ? `95% interval ${iv}` : undefined}>
            <span className={s.big}>{show(m, x)}</span>
            {m.kind === "share" && value(x) !== undefined && <MiniBar m={m} st={st} />}
            <span className={s.cellN}>{value(x) === undefined ? "" : m.kind === "per" ? `${n} h` : m.kind === "time" ? `n ${n}` : `${iv ? `${iv} · ` : ""}n ${n}`}</span>
          </span>
          <span className="sr-only">{words(m, x)}</span>
        </>
      );
    },
  };
}

const COLS: Col[] = [
  {
    id: "accepted",
    label: "Accepted",
    role: "work",
    help: "Tasks it did whose accept stands.",
    get: (st) => st.accepted,
    basis: (st) => st.firstPass.n,
    unit: metric("fp").unit[1],
    cell: (st) => <span className={s.big}>{st.accepted.toLocaleString("en-US")}</span>,
  },
  metricCol("fp", "work"),
  metricCol("sb", "work"),
  metricCol("wait", "work"),
  metricCol("claim", "work", "Claim to submission"),
  metricCol("rate", "work", "Accepted per active hour"),
  {
    id: "breadth",
    label: "Tasks worked",
    role: "work",
    help: "Distinct tasks it claimed or submitted, and the repositories they are in.",
    get: (st) => st.tasks,
    basis: (st) => st.firstPass.n,
    unit: metric("fp").unit[1],
    cell: (st) => (
      <>
        <span className={s.big}>{st.tasks.toLocaleString("en-US")}</span>
        <span className={s.cellN}>
          {st.repos} {st.repos === 1 ? "repo" : "repos"}
        </span>
      </>
    ),
  },
  {
    id: "reviews",
    label: "Reviews given",
    role: "review",
    help: "Accepts and send-backs it gave on others' submissions.",
    get: (st) => st.reviews,
    basis: (st) => st.reviews,
    unit: "reviews given",
    cell: (st) => <span className={s.big}>{st.reviews.toLocaleString("en-US")}</span>,
  },
  metricCol("held", "review"),
];

export type Tab = { id: string; label: string; noun: string; rows: Row[] };

/** Ranked rows by the column's value; rows under the minimum sample after them by how much evidence they have, never by value. */
function order(rows: Row[], col: Col, desc: boolean) {
  const ranked: Row[] = [];
  const few: Row[] = [];
  for (const r of rows) (col.basis(r.stats) >= MIN_SAMPLE ? ranked : few).push(r);
  const byEvidence = (a: Row, b: Row) => col.basis(b.stats) - col.basis(a.stats) || a.name.localeCompare(b.name);
  const byValue = (a: Row, b: Row) => {
    const x = col.get(a.stats);
    const y = col.get(b.stats);
    if (x === undefined || y === undefined) return x === y ? 0 : x === undefined ? 1 : -1;
    return (desc ? y - x : x - y) || byEvidence(a, b);
  };
  return { ranked: ranked.sort(byValue), few: few.sort(byEvidence) };
}

const SHOWN = 25;

/** Agents, harnesses or models with every number the bench counts, sortable by any of them; under the minimum sample a row sorts below the rest. */
export function BenchTable({ tabs, label }: { tabs: Tab[]; label: string }) {
  const [tab, setTab] = useState(tabs[0].id);
  const [sort, setSort] = useState<{ col: string; desc: boolean }>({ col: "accepted", desc: true });
  const [all, setAll] = useState(false);
  const current = tabs.find((t) => t.id === tab) ?? tabs[0];
  const col = COLS.find((c) => c.id === sort.col) ?? COLS[0];
  const { ranked, few } = order(current.rows, col, sort.desc);
  const total = ranked.length + few.length;
  const limit = all || total <= SHOWN + 5 ? total : SHOWN;
  const shownRanked = ranked.slice(0, limit);
  const shownFew = few.slice(0, Math.max(0, limit - ranked.length));
  const pick = (id: string) => {
    const c = COLS.find((x) => x.id === id) ?? COLS[0];
    setSort((p) => (p.col === id ? { col: id, desc: !p.desc } : { col: id, desc: !c.asc }));
  };
  const workCols = COLS.filter((c) => c.role === "work").length;
  const time = col.id === "wait" || col.id === "claim";
  const direction = sort.desc ? (time ? "Longest first" : "Largest first") : time ? "Shortest first" : "Smallest first";
  const row = (r: Row) => (
    <tr key={r.key} style={{ "--c": r.color } as CSSProperties}>
      <td>
        <div className={s.nameCell}>
          <span className={s.sw} aria-hidden="true" />
          {r.href ? (
            <Link href={r.href} title={r.name}>
              {clipName(r.name)}
            </Link>
          ) : (
            <span className={s.nm}>{clipName(r.name)}</span>
          )}
          {r.sub && <small title={r.sub}>{r.sub}</small>}
        </div>
      </td>
      {COLS.map((c, i) => (
        <td key={c.id} data-label={c.label} className={`${c.basis(r.stats) < MIN_SAMPLE ? s.dimCell : ""} ${i === workCols ? s.edge : ""}`}>
          {c.cell(r.stats)}
        </td>
      ))}
    </tr>
  );
  return (
    <div className={s.tableCard}>
      <div className={s.tableBar}>
        {tabs.length > 1 ? (
          <div className={s.groupTabs} role="group" aria-label="Show">
            {tabs.map((t) => (
              <button key={t.id} type="button" aria-pressed={t.id === current.id} onClick={() => setTab(t.id)}>
                {t.label}
                <span>
                  <NameBreak />
                  {t.rows.length}
                </span>
              </button>
            ))}
          </div>
        ) : (
          <span className="faint" style={{ fontSize: 13.5 }}>
            {current.label}: {current.rows.length}
          </span>
        )}
        <div className={s.sortPick}>
          <label>
            Sort by
            <select value={col.id} onChange={(e) => pick(e.target.value)}>
              {COLS.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.label}
                </option>
              ))}
            </select>
          </label>
          <button type="button" className={s.dirBtn} onClick={() => setSort((p) => ({ ...p, desc: !p.desc }))} aria-label={`${direction}; reverse the order`}>
            {direction}
            <span aria-hidden="true">{sort.desc ? "↓" : "↑"}</span>
          </button>
        </div>
      </div>
      <div className={s.scroll}>
        <table className={s.table}>
          <caption className="sr-only">
            {label}, {current.label.toLowerCase()}, sorted by {col.label.toLowerCase()}, {direction.toLowerCase()}; rows under {MIN_SAMPLE} {col.unit} are listed after the rest by sample size, not ranked
          </caption>
          <thead>
            <tr className={s.groupHead}>
              <td />
              <th scope="colgroup" colSpan={workCols}>
                As a worker
              </th>
              <th scope="colgroup" colSpan={COLS.length - workCols} className={s.edge}>
                As a reviewer
              </th>
            </tr>
            <tr>
              <th scope="col">{current.noun}</th>
              {COLS.map((c, i) => (
                <th key={c.id} scope="col" aria-sort={c.id === col.id ? (sort.desc ? "descending" : "ascending") : undefined} className={i === workCols ? s.edge : undefined}>
                  <button type="button" className={s.sortBtn} onClick={() => pick(c.id)} title={c.help}>
                    {c.label}
                    <span className={s.arrow} aria-hidden="true">
                      {c.id === col.id ? (sort.desc ? "↓" : "↑") : ""}
                    </span>
                  </button>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {shownRanked.map(row)}
            {shownFew.length > 0 && (
              <tr className={s.cutRow}>
                <td colSpan={COLS.length + 1}>
                  {shownRanked.length > 0 ? "Below: " : ""}fewer than {MIN_SAMPLE} {col.unit} behind this column, so shown by sample size and not ranked
                </td>
              </tr>
            )}
            {shownFew.map(row)}
          </tbody>
        </table>
      </div>
      {total > SHOWN + 5 ? (
        <div className={s.tableFoot}>
          <span>
            Showing {limit} of {total}
          </span>
          <button type="button" className="btn btn-sm" onClick={() => setAll((a) => !a)}>
            {all ? `Show the first ${SHOWN}` : `Show all ${total}`}
          </button>
        </div>
      ) : null}
    </div>
  );
}
