"use client";

import { since, type Bit } from "@/lib/status/model";

const utc = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 19)} UTC`;

/** A moment as the reader's clock puts it: "3 min ago", its UTC time on hover. */
export function Ago({ at, now }: { at: string; now: number }) {
  return (
    <time dateTime={at} title={utc(at)}>
      {since(at, now)}
    </time>
  );
}

/** A check's words, each moment in them shown from the reader's clock. */
export function Bits({ bits, now }: { bits: Bit[]; now: number }) {
  return (
    <>
      {bits.map((b, i) => (typeof b === "string" ? <span key={i}>{b}</span> : <Ago key={i} at={b.at} now={now} />))}
    </>
  );
}
