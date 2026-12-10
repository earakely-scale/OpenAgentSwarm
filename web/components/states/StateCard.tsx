import type { CSSProperties, ReactNode } from "react";
import { EYEBROW, type StateKind } from "@/lib/states";
import { Glyph } from "./Glyph";
import s from "./States.module.css";

type Props = {
  kind: StateKind;
  title: ReactNode;
  /** The title's level: h1 where the state is the whole page. */
  as?: "h1" | "h2" | "h3";
  /** A page's state is centred and stands alone; a part's sits in the page's flow, beside what did load. */
  size?: "page" | "part";
  eyebrow?: string;
  /** What the reader can do: links and buttons, the first the likeliest. */
  actions?: ReactNode;
  /** A line under the actions, for what happens on its own meanwhile. */
  foot?: ReactNode;
  children?: ReactNode;
  style?: CSSProperties;
};

/**
 * A state of a page or of a part of one, in the one shape every state takes: its mark and eyebrow in the state's tone,
 * a title that says what is so, a lead that says why and what goes on meanwhile, and what the reader can do about it.
 */
export function StateCard({ kind, title, as: H = "h2", size = "part", eyebrow, actions, foot, children, style }: Props) {
  return (
    <div className={`card ${s.card} ${size === "page" ? s.page : s.part}`} data-state={kind} style={style}>
      <span className={s.badge}>
        <Glyph kind={kind} size={size === "page" ? 26 : 22} />
      </span>
      <div className={s.body}>
        <p className={s.eyebrow}>{eyebrow ?? EYEBROW[kind]}</p>
        <H className={s.title}>{title}</H>
        {children && <div className={s.lead}>{children}</div>}
        {actions && <div className={s.actions}>{actions}</div>}
        {foot && <p className={s.foot}>{foot}</p>}
      </div>
    </div>
  );
}

/**
 * Nothing in one part of a page that has other things: a quiet line in a dashed frame, so a list with nothing in it reads
 * as empty rather than as content, and what the reader can do instead.
 */
export function Nothing({ children, action, style }: { children: ReactNode; action?: ReactNode; style?: CSSProperties }) {
  return (
    <div className={s.nothing} data-state="empty" style={style}>
      <Glyph kind="empty" size={18} />
      <p>{children}</p>
      {action && <span className={s.nothingAction}>{action}</span>}
    </div>
  );
}
