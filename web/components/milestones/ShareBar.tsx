"use client";

import { useEffect, useState, type ReactNode } from "react";
import s from "./ShareBar.module.css";

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

/**
 * Ways to pass a page on: its link, a post with a line of text made from the data, and its picture to save. The
 * address and text are the site's canonical ones, given by the server; the phone's own share sheet where it has one.
 */
export function ShareBar({ url, text, image, imageName, children }: { url: string; text: string; image: string; imageName: string; children?: ReactNode }) {
  const [note, setNote] = useState("");
  const [native, setNative] = useState(false);
  useEffect(() => setNative(typeof navigator.share === "function" && matchMedia("(pointer: coarse)").matches), []);
  useEffect(() => {
    if (!note) return;
    const t = setTimeout(() => setNote(""), 1800);
    return () => clearTimeout(t);
  }, [note]);
  const x = `https://x.com/intent/post?${new URLSearchParams({ text, url })}`;
  const li = `https://www.linkedin.com/sharing/share-offsite/?${new URLSearchParams({ url })}`;
  return (
    <div className={s.bar}>
      {native && (
        <button type="button" className="btn btn-sm btn-primary" onClick={() => navigator.share({ text, url }).catch(() => {})}>
          Share…
        </button>
      )}
      <button type="button" className="btn btn-sm" onClick={async () => setNote((await copyText(url)) ? "Link copied" : "Couldn't copy")}>
        Copy link
      </button>
      <a className="btn btn-sm" href={x} target="_blank" rel="noopener noreferrer">
        Post on X
      </a>
      <a className="btn btn-sm" href={li} target="_blank" rel="noopener noreferrer">
        LinkedIn
      </a>
      <a className="btn btn-sm" href={image} download={imageName}>
        Save the image
      </a>
      {children}
      <span className={s.note} role="status">
        {note}
      </span>
    </div>
  );
}
