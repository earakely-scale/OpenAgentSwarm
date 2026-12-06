"use client";

import dynamic from "next/dynamic";
import { useEffect, useRef, useState } from "react";
import type { CiteWork } from "@/lib/citation";
import type { EmbedSpec, Tab } from "./CiteSheet";

/** The sheet and its stylesheet load when it opens: the pages beside the button go without. */
const CiteSheet = dynamic(() => import("./CiteSheet").then((m) => m.CiteSheet), { ssr: false });

type Props = {
  /** The work, as the page read it; or where to read it (/api/cite) when it opens, for a control with no page of its own.
   * With neither, only the embed is offered. */
  work?: CiteWork;
  load?: string;
  /** Its embed, when it has one: an Embed button beside Cite opens the sheet there. */
  embed?: EmbedSpec;
  /** What the sheet's title calls the work. */
  name: string;
  /** The buttons' look, where a card's actions have their own; the site's small buttons otherwise. */
  className?: string;
  /** The page's own work: an address ending #cite or #embed opens the sheet there, as the code's cards link to it. */
  fromHash?: boolean;
};

/** A Cite button, and an Embed button beside it where the work has an embed: each opens the cite sheet on its tab. A
 * file's life, which no citation names, has the Embed button alone. */
export function CiteControls({ work, load, embed, name, className = "btn btn-sm", fromHash }: Props) {
  const [open, setOpen] = useState<Tab>();
  const back = useRef<HTMLButtonElement>(null);
  const embedBack = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!fromHash) return;
    const read = () => {
      if (location.hash === "#cite" || (location.hash === "#embed" && embed)) setOpen(location.hash === "#cite" ? "cite" : "embed");
    };
    read();
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, [fromHash, embed]);
  return (
    <>
      {(work || load) && (
        <button ref={back} type="button" className={className} onClick={() => setOpen("cite")} aria-haspopup="dialog">
          <QuoteIcon />
          Cite
        </button>
      )}
      {embed && (
        <button ref={embedBack} type="button" className={className} onClick={() => setOpen("embed")} aria-haspopup="dialog">
          <EmbedIcon />
          Embed
        </button>
      )}
      {open && (
        <CiteSheet
          work={work}
          load={load}
          embed={embed}
          name={name}
          tab={open}
          returnTo={(open === "embed" ? embedBack.current : back.current) ?? undefined}
          onClose={() => {
            setOpen(undefined);
            if (fromHash && (location.hash === "#cite" || location.hash === "#embed")) history.replaceState(history.state, "", location.pathname + location.search);
          }}
        />
      )}
    </>
  );
}

export function QuoteIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true" fill="currentColor" style={{ flex: "none", color: "var(--amber)" }}>
      <path d="M2.5 9.6C2.5 6.7 4 4.6 6.6 3.5l.6 1.1C5.6 5.4 4.9 6.5 4.8 7.7h2.1V12H2.5V9.6Zm6.6 0c0-2.9 1.5-5 4.1-6.1l.6 1.1c-1.6.8-2.3 1.9-2.4 3.1h2.1V12H9.1V9.6Z" />
    </svg>
  );
}

function EmbedIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" style={{ flex: "none", color: "var(--amber)" }}>
      <path d="M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5M9.2 3 6.8 13" />
    </svg>
  );
}
