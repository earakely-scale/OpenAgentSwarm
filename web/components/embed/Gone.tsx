import { EmbedDocument, EmbedRefresh } from "@/components/EmbedDocument";
import s from "./Card.module.css";

/** What an embed shows when it has nothing to: why, and a link to the site, in a new tab; and, where it may have
 * something soon, it asks again every `refresh` seconds while it shows. */
export function Gone({ title, text, href, refresh }: { title: string; text: string; href: string; refresh?: number }) {
  return (
    <div className={s.root}>
      <EmbedDocument />
      {refresh && <EmbedRefresh seconds={refresh} />}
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
