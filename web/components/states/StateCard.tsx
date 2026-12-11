import type { CSSProperties, ReactNode } from "react";
import { EYEBROW, type StateKind } from "@/lib/states";
import { Glyph } from "./Glyph";
import { StateStyle } from "./StateStyle";
import { CARD_CSS } from "./styles";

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
    <div className={`card state-card ${size === "page" ? "state-page" : "state-part"}`} data-state={kind} style={style}>
      <StateStyle name="card" css={CARD_CSS} />
      <span className="state-badge">
        <Glyph kind={kind} size={size === "page" ? 26 : 22} />
      </span>
      <div className="state-body">
        <p className="state-eyebrow">{eyebrow ?? EYEBROW[kind]}</p>
        <H className="state-title">{title}</H>
        {children && <div className="state-lead">{children}</div>}
        {actions && <div className="state-actions">{actions}</div>}
        {foot && <p className="state-foot">{foot}</p>}
      </div>
    </div>
  );
}
