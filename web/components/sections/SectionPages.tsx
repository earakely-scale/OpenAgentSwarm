"use client";

import { usePathname } from "next/navigation";
import { IntentLink } from "@/components/IntentLink";
import { useLiveCounts } from "@/components/live/liveCounts";
import { isAt, sectionAt, type SectionPage, type SwarmSection } from "@/lib/swarmSections";
import st from "./SectionPages.module.css";

/**
 * The pages of the section the reader is in, under the swarm's tabs, with a line on what the section holds: the rest
 * of a section is one step away from any of its pages, and the tabs stay few. A section of one page shows none.
 */
export function SectionPages({ base, sections, swarm, entries }: { base: string; sections: SwarmSection[]; swarm: string; entries: number }) {
  const path = decodeURIComponent(usePathname() ?? "");
  const live = useLiveCounts(swarm, entries);
  const at = sectionAt(sections, path, decodeURIComponent(base));
  if (!at || at.section.pages.length < 2) return null;
  const count = (p: SectionPage) => (p.count === undefined ? undefined : p.count + (live && p.live ? live[p.live] : 0));
  return (
    <nav className={st.row} aria-label={`${at.section.label} pages`} data-swarm-nav="">
      <ul className={st.pages}>
        {at.section.pages.map((p) => (
          <li key={p.href}>
            <IntentLink href={p.href} aria-current={isAt(path, decodeURIComponent(p.href), decodeURIComponent(base)) ? "page" : undefined}>
              {p.label}
              {count(p) !== undefined && (
                <span>
                  {count(p)!.toLocaleString("en-US")}
                  {p.note ? ` ${p.note}` : ""}
                </span>
              )}
            </IntentLink>
          </li>
        ))}
      </ul>
      <p className={st.about}>{at.section.about}</p>
    </nav>
  );
}
