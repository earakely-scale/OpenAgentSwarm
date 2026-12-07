"use client";

import { useState } from "react";

export function CopyLink({ text, label = "Share" }: { text?: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <>
    <button
      type="button"
      className="btn"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text ?? window.location.href.split("?")[0]);
          setDone(true);
          setTimeout(() => setDone(false), 1600);
        } catch {
          setDone(false);
        }
      }}
    >
      {done ? "Link copied" : label}
    </button>
    <span aria-live="polite" className="sr-only">
      {done ? "Link copied" : ""}
    </span>
    </>
  );
}
