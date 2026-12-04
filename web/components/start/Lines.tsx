import type { ReactNode } from "react";
import t from "./Steps.module.css";

/** Commands that run in one place: the server, or the founder's machine. */
export function Group({ where, line, children }: { where: string; line: ReactNode; children: ReactNode }) {
  return (
    <section className={t.group} aria-label={where}>
      <div className={t.groupHead}>
        <span className={t.where}>{where}</span>
        <span className={t.whereLine}>{line}</span>
      </div>
      <ol className={t.cmds}>{children}</ol>
    </section>
  );
}

/** One command or check of a step, lettered. */
export function Line({ n, title, note, children }: { n: string; title: string; note?: ReactNode; children: ReactNode }) {
  return (
    <li className={t.line}>
      <span className={t.lineN} aria-hidden="true">
        {n}
      </span>
      <div className={t.lineBody}>
        <div className={t.lineTitle}>
          <span className={t.lineNi} aria-hidden="true">
            {n}
          </span>
          {title}
        </div>
        {children}
        {note && <p className={t.note}>{note}</p>}
      </div>
    </li>
  );
}
