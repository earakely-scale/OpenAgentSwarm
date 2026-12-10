import type { ReactNode } from "react";
import { glossaryHref, TERMS, type TermId } from "@/lib/glossary";
import { TERM_CSS } from "./termStyle";
import { TermTip } from "./TermTip";

/**
 * A protocol word where a page first uses it, explained with its glossary sentence (TermTip). Only the sentences a page
 * uses reach the browser, not the glossary. Put it on a word's first use on a page only, never inside a link or code.
 */
export function Term({ t, children }: { t: TermId; children?: ReactNode }) {
  const { id, word, says } = TERMS.get(t)!;
  return (
    <>
      <style href="gloss-term" precedence="medium">
        {TERM_CSS}
      </style>
      <TermTip entry={{ id, word, says, href: glossaryHref(id) }}>{children ?? word}</TermTip>
    </>
  );
}
