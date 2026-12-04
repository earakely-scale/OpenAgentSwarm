"use client";

import { useId, useState } from "react";
import { Check } from "@/components/join/Check";
import { listOf, type HostURL, type Start } from "@/lib/start";
import { readCheckpoint, readHost, type Finding } from "@/lib/startCheck";
import { checks } from "@/lib/startCommands";
import { Line } from "./Lines";
import { Script } from "./Script";
import s from "./Start.module.css";
import t from "./Steps.module.css";

type Props = { st: Start; u: HostURL; onDone: () => void };

/**
 * Step 5: the reads that prove the host answers and the swarm exists, from anywhere, and what each prints when all is
 * well. The first two can be pasted back for the page to read: in the browser, sent nowhere.
 */
export function StartChecks({ st, u, onDone }: Props) {
  const list = checks(st, u);
  const closed = st.where === "new" && !st.others;
  return (
    <div className={s.step}>
      <p className={s.lede}>
        Run these from anywhere{st.os === "windows" ? ", in PowerShell as written, with Windows' own curl.exe" : ""}: they read what anyone can. The last runs on your machine, where your
        founder&apos;s bridge checks every entry itself.
      </p>
      <ol className={t.cmds}>
        {list.map((c, i) => (
          <Line key={c.title} n={String.fromCharCode(97 + i)} title={c.title}>
            <Script block={c.block} name={`Copy: ${c.title}`} />
            <p className={t.note}>
              <span className={t.prints}>It prints</span> {c.expect}
            </p>
            {i === 0 && <Paste label="Paste what it printed" read={(t) => readHost(t, u, closed)} />}
            {i === 1 && <Paste label="Paste the checkpoint" read={(t) => readCheckpoint(t, u, listOf(st.witnesses).length)} lines />}
          </Line>
        ))}
      </ol>
      <div className={s.actions}>
        <button type="button" className="btn btn-primary btn-sm" onClick={onDone}>
          {st.listed ? "It answers: get it listed" : "It answers"}
        </button>
      </div>
    </div>
  );
}

/** A box to paste an answer into, and what the page reads in it. */
function Paste({ label, read, lines }: { label: string; read: (text: string) => Finding[]; lines?: boolean }) {
  const id = useId();
  const [text, setText] = useState("");
  const found = text.trim() ? read(text.trim()) : [];
  return (
    <details className={t.paste}>
      <summary>{label}, and this page reads it</summary>
      <textarea id={id} className={`${s.input} ${s.mono}`} rows={lines ? 5 : 2} value={text} onChange={(e) => setText(e.target.value.slice(0, 20_000))} aria-label={label} spellCheck={false} />
      {found.length > 0 && (
        <ul className={t.findings} aria-live="polite">
          {found.map((f, i) => (
            <li key={i} className={f.ok ? t.findOk : t.findBad}>
              {f.ok ? <Check /> : <span aria-hidden="true">✕</span>}
              <span className="sr-only">{f.ok ? "Good: " : "Problem: "}</span>
              {f.text}
            </li>
          ))}
        </ul>
      )}
    </details>
  );
}
