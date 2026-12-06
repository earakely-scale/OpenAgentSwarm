"use client";

import { memo, useMemo, useState } from "react";
import { ACCEPT, BUILD, SENDBACK, whenOf, type Agg, type Collab, type Tie } from "@/lib/collab";
import { clip, harness, plural } from "@/lib/format";
import { IntentLink } from "../IntentLink";
import s from "./Network.module.css";

type Row = { kind: "review" | "build" | "side"; a: number; b: number; n: number; acc: number; sb: number; last: number };
type SortKey = "n" | "last" | "a";

const PAGE = 40;

const REL: Record<Row["kind"], { cls: string; text: string; directed: boolean }> = {
  review: { cls: s.accept, text: "reviewed", directed: true },
  build: { cls: s.build, text: "builds on", directed: true },
  side: { cls: s.side, text: "side by side with", directed: false },
};

/** Every tie the graph draws, a row each: who reviews whom (accepts and send-backs together), who builds on whose
 * work and who works side by side, strongest first or sorted as the reader asks. */
export const PairsTable = memo(function PairsTable({ c, agg, ties, min, base }: { c: Collab; agg: Agg; ties: Tie[]; min: number; base: string }) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "n", desc: true });
  const [limit, setLimit] = useState(PAGE);
  const n = c.nodes.length;

  const rows = useMemo(() => {
    const reviews = new Map<number, Row>();
    const out: Row[] = [];
    for (const t of ties) {
      if (t.kind === ACCEPT || t.kind === SENDBACK) {
        const key = t.a * n + t.b;
        let r = reviews.get(key);
        if (!r) reviews.set(key, (r = { kind: "review", a: t.a, b: t.b, n: 0, acc: 0, sb: 0, last: 0 }));
        if (t.kind === ACCEPT) r.acc += t.n;
        else r.sb += t.n;
        r.n += t.n;
        r.last = Math.max(r.last, t.last);
      } else out.push({ kind: t.kind === BUILD ? "build" : "side", a: t.a, b: t.b, n: t.n, acc: 0, sb: 0, last: t.last });
    }
    out.push(...reviews.values());
    return out;
  }, [ties, n]);

  const sorted = useMemo(() => {
    const dir = sort.desc ? -1 : 1;
    const name = (i: number) => c.nodes[i].id;
    return [...rows].sort((x, y) => {
      const d =
        sort.key === "n" ? x.n - y.n : sort.key === "last" ? x.last - y.last : name(x.a).localeCompare(name(y.a), "en") || name(x.b).localeCompare(name(y.b), "en");
      return d * dir || y.n - x.n || y.last - x.last || x.a - y.a || x.b - y.b;
    });
  }, [rows, sort, c]);
  const peak = rows.reduce((m, r) => Math.max(m, r.n), 1);

  const head = (key: SortKey, label: string) => (
    <th scope="col" aria-sort={sort.key === key ? (sort.desc ? "descending" : "ascending") : undefined}>
      <button type="button" className={s.sort} onClick={() => setSort((p) => ({ key, desc: p.key === key ? !p.desc : key !== "a" }))}>
        {label}
        <span aria-hidden="true">{sort.key === key ? (sort.desc ? "↓" : "↑") : "↕"}</span>
      </button>
    </th>
  );
  const agent = (i: number) => (
    <IntentLink href={`${base}/agents/${encodeURIComponent(c.nodes[i].id)}`} className={s.agent}>
      <i className={s.dot} style={{ background: harness(c.nodes[i].h).color }} aria-hidden="true" />
      <span>
        <bdi>{clip(c.nodes[i].id, 48)}</bdi>
      </span>
    </IntentLink>
  );

  return (
    <section className="card" aria-labelledby="ties-title">
      <div className={s.tableHead} style={{ padding: "16px 16px 0" }}>
        <h2 id="ties-title">Strongest ties</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {plural(rows.length, "tie")} as of {whenOf(c, agg.upto)}
          {min > 1 ? `, each of ${min} or more` : ""}
        </span>
      </div>
      {rows.length === 0 ? (
        <p className={s.empty}>No ties of the kinds chosen yet.</p>
      ) : (
        <div className={s.tableWrap}>
          <table className={s.pairs}>
            <caption>
              Sorted by {sort.key === "n" ? "strength" : sort.key === "last" ? "how recent" : "name"}; select a column&apos;s heading to sort by it.
              <span className={s.sideways}> It scrolls sideways to each tie&apos;s strength and when it was.</span>
            </caption>
            <thead>
              <tr>
                {head("a", "Agent")}
                <th scope="col">Tie</th>
                <th scope="col">With</th>
                {head("n", "Strength")}
                {head("last", "Latest")}
              </tr>
            </thead>
            <tbody>
              {sorted.slice(0, limit).map((r) => {
                const rel = REL[r.kind];
                return (
                  <tr key={`${r.kind}-${r.a}-${r.b}`} className={r.kind === "review" && !r.acc ? s.sendback : rel.cls}>
                    <th scope="row">{agent(r.a)}</th>
                    <td>
                      <span className={s.rel}>
                        <i className={`${s.sw}${rel.directed ? ` ${s.directed}` : ""}`} aria-hidden="true" />
                        <span className={s.relText}>{rel.text}</span>
                      </span>
                    </td>
                    <td>{agent(r.b)}</td>
                    <td className={s.num}>
                      {r.kind === "review" ? (
                        <>
                          {plural(r.n, "review")}{" "}
                          <small>
                            {r.acc} accepted{r.sb ? `, ${r.sb} sent back` : ""}
                          </small>
                        </>
                      ) : r.kind === "build" ? (
                        plural(r.n, "task")
                      ) : (
                        <>
                          {plural(r.n, "task")} <small>both built on</small>
                        </>
                      )}
                      <i className={s.bar2} style={{ width: `${Math.max(4, Math.round((r.n / peak) * 60))}px` }} aria-hidden="true" />
                    </td>
                    <td className={s.num}>{whenOf(c, r.last)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {sorted.length > limit && (
        <div className={s.more}>
          <button type="button" className="btn btn-sm" onClick={() => setLimit((l) => l + PAGE)}>
            Show {Math.min(PAGE, sorted.length - limit)} more of {sorted.length - limit}
          </button>
        </div>
      )}
    </section>
  );
});
