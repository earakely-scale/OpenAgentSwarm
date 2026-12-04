"use client";

import type { ReactNode } from "react";
import { tokenStyle } from "@/lib/codeColour";
import type { SnippetLine } from "@/lib/findTypes";

/** Text with the ranges the index matched marked, in UTF-16 code units as a JavaScript string counts them. */
export function Marked({ text, ranges }: { text: string; ranges?: [number, number][] }) {
  if (!ranges?.length) return <>{text}</>;
  const out: ReactNode[] = [];
  let at = 0;
  for (const [a, b] of ranges) {
    if (a < at || b <= a || a >= text.length) continue;
    if (a > at) out.push(text.slice(at, a));
    out.push(<mark key={a}>{text.slice(a, Math.min(b, text.length))}</mark>);
    at = Math.min(b, text.length);
  }
  if (at < text.length) out.push(text.slice(at));
  return <>{out}</>;
}

/** A line of code in its colours, the matches marked over them in the text's own colour, which reads on the mark. */
export function Code({ line }: { line: SnippetLine }) {
  const tokens = line.tokens?.length ? line.tokens : [[line.text] as [string, string?]];
  const ranges = line.ranges ?? [];
  const out: ReactNode[] = [];
  let pos = 0;
  for (const [text, color] of tokens) {
    const style = tokenStyle(color);
    for (let i = 0; i < text.length; ) {
      const at = pos + i;
      const inside = ranges.some(([a, b]) => a <= at && at < b);
      let next = pos + text.length;
      for (const [a, b] of ranges) {
        if (a > at && a < next) next = a;
        if (b > at && b < next) next = b;
      }
      const piece = text.slice(i, next - pos);
      out.push(
        inside ? (
          <mark key={at}>{piece}</mark>
        ) : (
          <span key={at} style={style}>
            {piece}
          </span>
        ),
      );
      i = next - pos;
    }
    pos += text.length;
  }
  return <>{out}</>;
}
