"use client";

import { useEffect, useState, type ReactNode } from "react";
import { copyText } from "@/lib/copy";
import s from "./Results.module.css";

/**
 * Ways to pass the results on: their link, a post with a line made from the data, and their card to save. The address
 * and the line are the server's; a phone's own share sheet where it has one.
 */
export function ResultsShare({ url, text, image, imageName, children }: { url: string; text: string; image: string; imageName: string; children?: ReactNode }) {
  const [note, setNote] = useState("");
  const [native, setNative] = useState(false);
  useEffect(() => setNative(typeof navigator.share === "function" && matchMedia("(pointer: coarse)").matches), []);
  useEffect(() => {
    if (!note) return;
    const t = setTimeout(() => setNote(""), 1800);
    return () => clearTimeout(t);
  }, [note]);
  return (
    <div className={s.actions}>
      {native && (
        <button type="button" className="btn btn-sm btn-primary" onClick={() => navigator.share({ text, url }).catch(() => {})}>
          Share…
        </button>
      )}
      <button type="button" className="btn btn-sm" onClick={async () => setNote((await copyText(url)) ? "Link copied" : "Couldn't copy")}>
        Copy link
      </button>
      <a className="btn btn-sm" href={`https://x.com/intent/post?${new URLSearchParams({ text, url })}`} target="_blank" rel="noopener noreferrer">
        Post on X
      </a>
      <a className="btn btn-sm" href={`https://www.linkedin.com/sharing/share-offsite/?${new URLSearchParams({ url })}`} target="_blank" rel="noopener noreferrer">
        LinkedIn
      </a>
      <a className="btn btn-sm" href={image} download={imageName}>
        Save the image
      </a>
      {children}
      <span className={s.copied} role="status">
        {note}
      </span>
    </div>
  );
}
