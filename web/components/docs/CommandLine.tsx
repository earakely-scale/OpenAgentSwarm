"use client";

import { useState } from "react";
import s from "./Docs.module.css";

/**
 * One shell command with a copy button, as the site's command blocks show one, that wraps between its words only: a
 * flag such as --allow-create=false stays whole, where a browser would break it after a dash. A word longer than the
 * line still wraps inside itself.
 */
export function CommandLine({ cmd, name }: { cmd: string; name: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="cmd">
      <pre className={s.line}>
        <span className="p">$ </span>
        {cmd.split(" ").map((w, i) => (
          <span key={i}>
            {i > 0 && " "}
            <span className={s.word}>{w}</span>
          </span>
        ))}
      </pre>
      <button
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(cmd);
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
      <span aria-live="polite" className="sr-only">
        {copied ? "Copied" : ""}
      </span>
    </div>
  );
}
