"use client";

import { useEffect, useState } from "react";
import { replaceAddress } from "@/lib/landing";
import { FILTERS, isFilter, type Filter } from "@/lib/infra/model";
import s from "./Infra.module.css";

/** The filter the address names (?show=look), read in the browser so the page stays cached; a change is written back
 * to the address without a navigation. */
export function useFilter(): [Filter, (f: Filter) => void] {
  const [f, setF] = useState<Filter>("all");
  useEffect(() => {
    const v = new URLSearchParams(window.location.search).get("show");
    if (v && isFilter(v)) setF(v);
  }, []);
  const set = (next: Filter) => {
    setF(next);
    const u = new URL(window.location.href);
    if (next === "all") u.searchParams.delete("show");
    else u.searchParams.set("show", next);
    replaceAddress(u);
  };
  return [f, set];
}

/** Buttons that narrow the page to what's amber or red, each counting what it would show. One that would show nothing is
 * left out, unless it's the one chosen. */
export function Filters({ f, set, counts }: { f: Filter; set: (f: Filter) => void; counts: Map<Filter, number> }) {
  const shown = FILTERS.filter((x) => x.key === "all" || x.key === "look" || x.key === f || (counts.get(x.key) ?? 0) > 0);
  const n = counts.get(f) ?? 0;
  return (
    <div className={s.filters}>
      <div role="group" aria-label="Show" className={s.chips}>
        {shown.map((x) => (
          <button key={x.key} type="button" className={s.chip} aria-pressed={f === x.key} onClick={() => set(x.key)}>
            {x.label}
            {x.key !== "all" && <span className={s.chipCount}>{counts.get(x.key) ?? 0}</span>}
          </button>
        ))}
      </div>
      <p className={s.filterSaid} role="status">
        {f === "all"
          ? ""
          : !n
            ? "Nothing to look at under this filter."
            : f === "look"
              ? `Showing the ${n === 1 ? "one part" : `${n} parts`} failing or to watch; the graph dims the rest.`
              : `Showing ${FILTERS.find((x) => x.key === f)!.label.toLowerCase()} failing or to watch: ${n}. The graph dims the rest.`}
      </p>
    </div>
  );
}
