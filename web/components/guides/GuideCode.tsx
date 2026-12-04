"use client";

import { useState } from "react";
import type { GuideCode as Code } from "@/lib/docs/guides";
import g from "./Guides.module.css";
import { useSub } from "./Values";

type Line = { kind: "cmd" | "cont" | "raw" | "comment"; text: string };

const HEREDOC = /<<-?\s*'?([A-Za-z_]+)'?/;

/** A block's lines as a shell reads them: commands, their continuations, comments, and here-documents' lines as they
 * are. */
function lines(text: string): Line[] {
  const out: Line[] = [];
  let until = "";
  let cont = false;
  for (const l of text.split("\n")) {
    if (until) {
      out.push({ kind: "raw", text: l });
      if (l === until) until = "";
      continue;
    }
    out.push({ kind: cont ? "cont" : l.startsWith("#") ? "comment" : "cmd", text: cont ? l.trimStart() : l });
    cont = l.endsWith("\\");
    const m = HEREDOC.exec(l);
    if (m) until = m[1];
  }
  return out;
}

const PROMPT = { sh: "$", ps: "PS>" } as const;

/** Output drawn in boxes, as the consent screen is, keeps its lines whole; any other wraps where it must. */
const BOXED = /[│╭╰]/;

/**
 * A guide's block of commands: the machine it runs on, each command after its prompt, a copy button that copies exactly
 * what a shell runs, and what it prints, marked when the rehearsal held it to what oas printed.
 */
export function GuideCode({ code, machine, name }: { code: Code; machine: string; name: string }) {
  const sub = useSub();
  const [copied, setCopied] = useState(false);
  const text = sub(code.text);
  const out = code.output && sub(code.output.text);
  return (
    <figure className={g.code}>
      <figcaption className={g.codeHead}>
        <span className={g.machine} data-on={code.on}>
          {machine}
        </span>
        <span className={g.shell}>{code.lang === "ps" ? "PowerShell" : "shell"}</span>
        <button
          type="button"
          className={g.copy}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(text);
              setCopied(true);
              setTimeout(() => setCopied(false), 1600);
            } catch {
              setCopied(false);
            }
          }}
          aria-label={name}
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </figcaption>
      <pre className={g.pre} tabIndex={0} aria-label={`${name.replace(/^Copy /, "")}, on ${machine.toLowerCase()}`}>
        {lines(text).map((l, i) => (
          <span key={i} className={g[l.kind]}>
            {l.kind === "cmd" && <span className={g.prompt}>{PROMPT[code.lang]} </span>}
            {l.text || " "}
            {"\n"}
          </span>
        ))}
      </pre>
      {code.output && (
        <div className={g.out}>
          <div className={g.outHead}>
            <span>What it prints</span>
            {code.output.checked ? (
              <span className={g.checked} title="The test runs this block and holds this output to what it printed">
                <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
                  <path d="M2.2 6.4l2.4 2.3 5.2-5.4" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
                checked by a test run
              </span>
            ) : (
              <span className={g.sample}>an example: another tool&apos;s output</span>
            )}
          </div>
          <pre className={`${g.outPre} ${BOXED.test(out ?? "") ? "" : g.wrap}`} tabIndex={0} aria-label={`What it prints, on ${machine.toLowerCase()}`}>
            {out}
          </pre>
        </div>
      )}
    </figure>
  );
}
