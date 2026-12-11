"use client";

import { useRouter } from "next/navigation";
import { createContext, useContext, useEffect, useId, useState, type ComponentProps, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { replaceAddress } from "@/lib/landing";
import { navigate } from "@/lib/nav";
import { CHECK_LABEL, type CheckState } from "@/lib/results";
import s from "./Results.module.css";

const TONE: Record<CheckState, string> = { verified: "var(--ok)", failed: "var(--bad)", pending: "var(--warn)", dropped: "var(--text-3)", reviewed: "var(--line-2)" };

type Show = "all" | CheckState;
export type PickerOption = { key: string; label: string };

const Shown = createContext<Show>("all");

/** A link to more of the results that keeps the check shown. */
export function CheckLink({ href, ...rest }: ComponentProps<typeof IntentLink>) {
  const show = useContext(Shown);
  return <IntentLink href={show === "all" ? href : `${href}?check=${show}`} {...rest} />;
}

/** The problem to read: going to its page keeps the check shown. */
function ProblemPicker({ base, options, current }: { base: string; options: PickerOption[]; current: string }) {
  const router = useRouter();
  const id = useId();
  return (
    <div className={s.picker}>
      <label htmlFor={id}>Problem</label>
      <span className={s.select}>
        <select
          id={id}
          value={current}
          onChange={(e) => {
            const k = e.target.value;
            navigate(router, `${base}${k ? `/${encodeURIComponent(k)}` : ""}${location.search}`);
          }}
        >
          <option value="">Every problem</option>
          {options.map((o) => (
            <option key={o.key} value={o.key}>
              {o.label}
            </option>
          ))}
        </select>
      </span>
    </div>
  );
}

/**
 * The page's filters: a problem to go to, and which of the swarm's independent checks to show, wrapping what they
 * filter. The page's stylesheet hides each row, group and count that doesn't hold the check shown, so the server's
 * rows are all the page needs. The check is in the address (?check=), read once the page is in the browser.
 */
export function ResultsFilters({
  base,
  options,
  current,
  states,
  total,
  children,
}: {
  base: string;
  options: PickerOption[];
  current: string;
  states: [CheckState, number][];
  total: number;
  children: ReactNode;
}) {
  const [show, setShow] = useState<Show>("all");
  const keys = states.map(([k]) => k).join(" ");
  useEffect(() => {
    const q = new URLSearchParams(location.search).get("check");
    if (q && keys.split(" ").includes(q)) setShow(q as CheckState);
  }, [keys]);
  const pick = (k: Show) => {
    setShow(k);
    const u = new URL(location.href);
    if (k === "all") u.searchParams.delete("check");
    else u.searchParams.set("check", k);
    replaceAddress(u);
  };
  const n = show === "all" ? total : (states.find(([k]) => k === show)?.[1] ?? 0);
  return (
    <>
      {(options.length > 0 || states.length > 0) && (
        <div className={s.filters}>
          {options.length > 0 && <ProblemPicker base={base} options={options} current={current} />}
          {states.length > 0 && (
            <div className={s.chips} role="group" aria-label="Show the results the independent check left as">
              <button type="button" className={s.chip} aria-pressed={show === "all"} onClick={() => pick("all")}>
                All <span>{total.toLocaleString("en-US")}</span>
              </button>
              {states.map(([k, c]) => (
                <button key={k} type="button" className={s.chip} aria-pressed={show === k} onClick={() => pick(k)}>
                  <i style={{ background: TONE[k] }} aria-hidden="true" />
                  {CHECK_LABEL[k]} <span>{c.toLocaleString("en-US")}</span>
                </button>
              ))}
            </div>
          )}
          <p className={s.live} role="status">
            {show === "all" ? "" : `${n.toLocaleString("en-US")} ${n === 1 ? "result" : "results"}: ${CHECK_LABEL[show].toLowerCase()}`}
          </p>
        </div>
      )}
      <div className={s.scope} data-show={show}>
        <Shown.Provider value={show}>{children}</Shown.Provider>
      </div>
    </>
  );
}
