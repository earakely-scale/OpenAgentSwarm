"use client";

import { Fragment, useRef, useState, type ReactNode } from "react";
import type { GuideCode as Code, GuideVar } from "@/lib/docs/guides";
import g from "./Guides.module.css";
import { useValues, type Piece } from "./Values";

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

/** A word short enough never to need breaking: a flag, a short path, a value. */
const WHOLE = 24;

/**
 * A word as it may wrap: whole when it is short, as --dir or oas-witness.service, else after each / , + = & so a long
 * path, address or JSON value breaks where it reads, and anywhere only as a last resort.
 */
function Word({ w }: { w: string }) {
  if (w.length <= WHOLE) return <span className={g.whole}>{w}</span>;
  const parts = w.replace(/[/,+=&]/g, "$&\n").split("\n").filter(Boolean);
  return (
    <>
      {parts.map((p, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {p.length <= WHOLE ? <span className={g.whole}>{p}</span> : p}
        </Fragment>
      ))}
    </>
  );
}

function Words({ text }: { text: string }) {
  return (
    <>
      {text.split(/(\s+)/).map((w, i) => (i % 2 ? w : w && <Word key={i} w={w} />))}
    </>
  );
}

function Pieces({ pieces }: { pieces: Piece[] }) {
  return (
    <>
      {pieces.map((p, i) =>
        p.todo ? (
          <mark key={i} className={g.todo} title={`An example: put ${p.todo.label} here`}>
            <Words text={p.text} />
          </mark>
        ) : (
          <Words key={i} text={p.text} />
        ),
      )}
    </>
  );
}

const PROMPT = { sh: "$", ps: "PS>" } as const;

/** Output drawn in boxes, as the consent screen is, keeps its lines whole; any other wraps where it must. */
const BOXED = /[│╭╰]/;

const said = (todo: GuideVar[]) => todo.map((v) => v.label).join("; ");

/**
 * A guide's block of commands: the machine it runs on, each command after its prompt with the reader's values, a copy
 * button that copies exactly what a shell runs, and what it prints, marked when the rehearsal held it to what oas
 * printed. An example only the reader's own run knows stays marked, and the block says so, until they give theirs.
 */
export function GuideCode({ code, machine, name }: { code: Code; machine: string; name: string }) {
  const { sub, pieces } = useValues();
  const [copied, setCopied] = useState(false);
  const [status, setStatus] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const shown = lines(code.text).map((l) => ({ ...l, pieces: pieces(l.text) }));
  const todo = [...new Set(shown.flatMap((l) => l.pieces.flatMap((p) => (p.todo ? [p.todo] : []))))];
  const out = code.output && sub(code.output.text);
  const boxed = BOXED.test(out ?? "");
  const tell = (copiedNow: boolean, text: string) => {
    clearTimeout(timer.current);
    setCopied(copiedNow);
    setStatus(text);
    timer.current = setTimeout(() => {
      setCopied(false);
      setStatus("");
    }, 2400);
  };
  let body: ReactNode = out;
  if (out && !boxed)
    body = out.split("\n").map((l, i) => (
      <Fragment key={i}>
        {i > 0 && "\n"}
        <Words text={l} />
      </Fragment>
    ));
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
              await navigator.clipboard.writeText(sub(code.text));
              tell(true, todo.length ? `Copied. It still holds an example to replace: ${said(todo)}.` : "Copied.");
            } catch {
              tell(false, "Couldn't copy here: select the commands instead.");
            }
          }}
          aria-label={name}
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </figcaption>
      <span role="status" className="sr-only">
        {status}
      </span>
      {todo.length > 0 && (
        <p className={g.todoNote}>
          Put yours in place of the <mark className={g.todo}>marked</mark> example: {said(todo)}.{" "}
          <a href="#values">Your values</a> keeps it for every step.
        </p>
      )}
      <pre className={g.pre} tabIndex={0} aria-label={`${name.replace(/^Copy /, "")}, on ${machine.toLowerCase()}`}>
        {shown.map((l, i) => (
          <span key={i} className={g[l.kind]}>
            {l.kind === "cmd" && <span className={g.prompt}>{PROMPT[code.lang]} </span>}
            {l.text ? <Pieces pieces={l.pieces} /> : " "}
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
          <pre className={`${g.outPre} ${boxed ? "" : g.wrap}`} tabIndex={0} aria-label={`What it prints, on ${machine.toLowerCase()}`}>
            {body}
          </pre>
        </div>
      )}
    </figure>
  );
}
