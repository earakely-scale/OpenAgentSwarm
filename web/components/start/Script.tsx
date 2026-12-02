"use client";

import { useState } from "react";
import { blockText, type Block } from "@/lib/startCommands";
import s from "./Start.module.css";

const PROMPT = { sh: "$", ps: "PS>" } as const;

/**
 * A block of commands with a copy button, as the site's command lines look: each command after its prompt, a long one
 * continued onto lines of its own, and a here-document's lines as they are. The copy is exactly what a shell runs.
 */
export function Script({ block, name, onCopy }: { block: Block; name: string; onCopy?: () => void }) {
  const [copied, setCopied] = useState(false);
  const cont = block.shell === "sh" ? " \\" : " `";
  return (
    <div className={`cmd ${s.script}`}>
      <pre tabIndex={0}>
        {block.items.map((it, i) =>
          "cmd" in it ? (
            it.cmd.map((p, j) => (
              <div key={`${i}.${j}`} className={s.cmdLine}>
                {j === 0 ? <span className="p">{PROMPT[block.shell]} </span> : "  "}
                {p}
                {j < it.cmd.length - 1 ? cont : ""}
              </div>
            ))
          ) : "raw" in it ? (
            it.raw.map((l, j) => (
              <div key={`${i}.${j}`} className={s.rawLine}>
                {l || "\u00a0"}
              </div>
            ))
          ) : (
            <div key={i}>
              <span className="c"># {it.note}</span>
            </div>
          ),
        )}
      </pre>
      <button
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(blockText(block));
            setCopied(true);
            onCopy?.();
            setTimeout(() => setCopied(false), 1600);
          } catch {
            setCopied(false);
          }
        }}
        aria-label={name}
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}
