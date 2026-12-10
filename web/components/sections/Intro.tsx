import type { ReactNode } from "react";

/**
 * What a page of a swarm shows and what a reader can do there, said first, in words the glossary explains. Styled in
 * place: a stylesheet of its own would be one the CSS graph pairs with another page's, which every page with an intro
 * would then load before it paints.
 */
export function Intro({ title, children, id }: { title: string; children: ReactNode; id?: string }) {
  return (
    <header style={{ margin: "28px 0 22px", maxWidth: "50em" }}>
      <h2 id={id} style={{ fontSize: "clamp(22px, 2.6vw, 26px)" }}>
        {title}
      </h2>
      <p style={{ marginTop: 8, color: "var(--text-2)", fontSize: 16, lineHeight: 1.55 }}>{children}</p>
    </header>
  );
}

/** One line on what a page holds, where a heading would say too much. */
export function IntroLine({ children }: { children: ReactNode }) {
  return <p style={{ margin: "0 0 16px", maxWidth: "56em", color: "var(--text-2)", fontSize: 15, lineHeight: 1.55 }}>{children}</p>;
}
