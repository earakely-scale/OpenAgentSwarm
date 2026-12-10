import type { ReactNode } from "react";
import st from "./Intro.module.css";

/** What a page of a swarm shows and what a reader can do there, said first, in words the glossary explains. */
export function Intro({ title, children, id }: { title: string; children: ReactNode; id?: string }) {
  return (
    <header className={st.intro}>
      <h2 id={id}>{title}</h2>
      <p>{children}</p>
    </header>
  );
}

/** One line on what a page holds, where a heading would say too much. */
export function IntroLine({ children }: { children: ReactNode }) {
  return <p className={st.line}>{children}</p>;
}
