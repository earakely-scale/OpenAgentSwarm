"use client";

import { createContext, useContext, useEffect } from "react";
import { holdRefresh } from "@/components/AutoRefresh";
import { IntentLink } from "@/components/IntentLink";
import { entryPath, logPath } from "@/lib/logPaths";
import s from "./Entry.module.css";
import { StateCard } from "@/components/states/StateCard";

type Address = { host: string; handle: string; index: string; followed: boolean; entries: number };

const At = createContext<Address | null>(null);

/** The entry an address names, and the log it is on as the index has it. */
export const EntryAddress = At.Provider;

const fmt = (n: number) => n.toLocaleString("en-US");

/** An entry the log doesn't hold: why, from the log's size as the index has it, the count the Log tab shows. */
export function MissingEntry() {
  const a = useContext(At)!;
  useEffect(() => holdRefresh(), []);
  const n = /^(0|[1-9]\d{0,11})$/.test(a.index) ? Number(a.index) : undefined;
  const range = a.entries ? `${fmt(a.entries)} ${a.entries === 1 ? "entry" : "entries"}, #0 to #${fmt(a.entries - 1)}` : "no entries yet";
  const said = !a.followed
    ? "This site doesn't read this swarm's log, so it shows none of its entries."
    : n === undefined
      ? `“${a.index.slice(0, 40)}” isn't an entry's number. The log has ${range}.`
      : n >= a.entries
        ? `The log has ${range}, so #${fmt(n)} isn't on it yet.`
        : `#${fmt(n)} was logged after this page was made, so it isn't shown here yet.`;
  return (
    <section className="panel tight">
      <StateCard
        kind="missing"
        size="page"
        title={n === undefined ? "No such entry" : `No entry #${fmt(n)}`}
        actions={
          a.followed && (
            <>
              {a.entries > 0 && (
                <IntentLink href={entryPath(a, a.entries - 1)} className="btn btn-sm">
                  Its newest, #{fmt(a.entries - 1)}
                </IntentLink>
              )}
              <IntentLink href={logPath(a)} className="btn btn-sm">
                The log
              </IntentLink>
            </>
          )
        }
      >
        <p>{said}</p>
      </StateCard>
    </section>
  );
}
