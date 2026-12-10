"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import { replaceAddress } from "@/lib/landing";
import type { CiteWork } from "@/lib/citation";
import type { EmbedSpec, Tab } from "./CiteSheet";
import { EmbedIcon, QuoteIcon } from "./icons";
import { CiteSheet } from "./lazy";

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
        <Suspense>
          <CiteSheet
            work={work}
            load={load}
            embed={embed}
            name={name}
            tab={open}
            returnTo={(open === "embed" ? embedBack.current : back.current) ?? undefined}
            onClose={() => {
              setOpen(undefined);
              if (fromHash && (location.hash === "#cite" || location.hash === "#embed")) replaceAddress(location.pathname + location.search);
            }}
          />
        </Suspense>
      )}
    </>
  );
}
