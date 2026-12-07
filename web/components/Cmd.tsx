"use client";

import { useState } from "react";

/**
 * A command block with a copy button. Lines starting with '#' are comments: shown, not copied. A plain block is text
 * to paste into an agent rather than a shell, shown and copied whole.
 */
export function Cmd({
  lines,
  label = "Copy",
  plain,
  name,
  prompt = "$",
  onCopy,
}: {
  lines: string[];
  label?: string;
  plain?: boolean;
  name?: string;
  /** What each line starts with on screen: PowerShell's PS> for a Windows command. */
  prompt?: string;
  onCopy?: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const text = (plain ? lines : lines.filter((l) => !l.startsWith("#"))).join("\n");
  return (
    <div className="cmd">
      <pre>
        {lines.map((l, i) => (
          <div key={i}>
            {plain ? (
              l
            ) : l.startsWith("#") ? (
              <span className="c">{l}</span>
            ) : (
              <>
                <span className="p">{prompt} </span>
                {l}
              </>
            )}
          </div>
        ))}
      </pre>
      <button
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text);
            setCopied(true);
            onCopy?.();
            setTimeout(() => setCopied(false), 1600);
          } catch {
            setCopied(false);
          }
        }}
        aria-label={name ?? `${label} command`}
      >
        {copied ? "Copied" : label}
      </button>
      <span aria-live="polite" className="sr-only">
        {copied ? "Copied" : ""}
      </span>
    </div>
  );
}
