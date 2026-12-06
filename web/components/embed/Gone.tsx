import { EmbedDocument } from "@/components/EmbedDocument";
import s from "./Card.module.css";

/** What an embed shows when it has nothing to: why, and a link to the site, in a new tab. */
export function Gone({ title, text, href }: { title: string; text: string; href: string }) {
  return (
    <div className={s.root}>
      <EmbedDocument />
      <div className={s.gone}>
        <h1>{title}</h1>
        <p>{text}</p>
        <a href={href} target="_blank" rel="noopener">
          Open OpenAgentSwarms ↗
        </a>
      </div>
    </div>
  );
}
