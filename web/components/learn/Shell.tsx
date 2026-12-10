import type { ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { REPO, swarmPath } from "@/lib/format";
import { IDEAS, ideaPath, idea } from "@/lib/learn/ideas";
import type { Source } from "@/lib/learn/types";
import { at } from "@/lib/learn/when";
import s from "./Learn.module.css";

/** A source in the code a statement on a page rests on: a file and, where it helps, the function that holds the rule. */
export type Note = { file: string; sym?: string; says: string };

/**
 * A page's notes, numbered in the order they are listed, which is the order the page first cites them: Cite marks a
 * statement with its notes' numbers, and Notes lists them at the end, each linked to its file in the repository.
 */
export function notes<K extends string>(list: Record<K, Note>) {
  const keys = Object.keys(list) as K[];
  const num = (k: K) => keys.indexOf(k) + 1;
  function Cite({ k }: { k: K | K[] }) {
    const ks = Array.isArray(k) ? k : [k];
    return (
      <sup className={s.cite}>
        {ks.map((x, i) => {
          const n = list[x];
          return (
            <span key={x}>
              {i > 0 && ", "}
              <a href={`#note-${x}`} aria-label={`Source ${num(x)}: ${n.file}${n.sym ? `, ${n.sym}` : ""}`}>
                {num(x)}
              </a>
            </span>
          );
        })}
      </sup>
    );
  }
  function Notes() {
    return (
      <section className={s.notes} aria-labelledby="notes-title">
        <h2 id="notes-title">Where each rule lives in the code</h2>
        <ol>
          {keys.map((k) => {
            const n = list[k];
            return (
              <li key={k} id={`note-${k}`}>
                <a href={`${REPO}/blob/main/${n.file}`}>
                  <code>{n.file}</code>
                </a>
                {n.sym && (
                  <>
                    {" "}
                    · <code>{n.sym}</code>
                  </>
                )}
                : {n.says}
              </li>
            );
          })}
        </ol>
      </section>
    );
  }
  return { Cite, Notes };
}

/** Where the page's examples come from, said plainly: the index now, or the fixed copy while it can't be read. */
export function SourceLine({ source }: { source: Source }) {
  const base = swarmPath(source.swarm);
  if (source.live)
    return (
      <p className={s.source}>
        <span className={s.liveDot} aria-hidden="true" />
        <span>
          Examples from <IntentLink href={base}>{source.swarm.name}</IntentLink>&apos;s log, as the index read it
          {source.at ? ` at ${at(new Date(source.at).toISOString())}` : ""}
        </span>
      </p>
    );
  return (
    <p className={s.source}>
      <span className={s.fixedDot} aria-hidden="true" />
      <span>
        {source.why === "older"
          ? "The index is older than these examples need, so they are "
          : "The index can't be read right now, so these examples are "}
        {source.swarm.name}&apos;s log as it stood at {at(source.at)}.
      </span>
    </p>
  );
}

/** A real thing that happened, set apart from the explanation. */
export function Example({ title = "In the log", children }: { title?: string; children: ReactNode }) {
  return (
    <div className={s.example}>
      <div className={s.exampleHead}>
        <span aria-hidden="true">◆</span> {title}
      </div>
      {children}
    </div>
  );
}

/** A diagram's frame: its title, and the figure itself. */
export function Figure({ title, aside, children, label }: { title: string; aside?: ReactNode; children: ReactNode; label?: string }) {
  return (
    <figure className={s.fig} aria-label={label ?? title}>
      <div className={s.figHead}>
        <figcaption className={s.figTitle}>{title}</figcaption>
        {aside}
      </div>
      <div className={s.figBody}>{children}</div>
    </figure>
  );
}

/** Every /learn page's frame: its place among the ideas, title and lede, the source of its examples, and the way on. */
export function Shell({ slug, lede, source, children }: { slug: string; lede: ReactNode; source?: Source; children: ReactNode }) {
  const me = idea(slug);
  const i = IDEAS.indexOf(me);
  const prev = IDEAS[i - 1];
  const next = IDEAS[i + 1];
  return (
    <div className={`wrap ${s.page}`}>
      <nav className={s.crumbs} aria-label="Breadcrumb">
        <IntentLink href="/learn">How it works</IntentLink>
        <span aria-hidden="true">/</span>
        <span>{me.title}</span>
      </nav>
      <header className={s.head}>
        <div className="eyebrow">
          How it works · {i + 1} of {IDEAS.length}
        </div>
        <h1>{me.title}</h1>
        <p className={s.lede}>{lede}</p>
        {source && <SourceLine source={source} />}
      </header>
      <div className={s.layout}>
        <div className={s.main}>{children}</div>
        <nav className={s.side} aria-label="How it works">
          <p className={s.sideTitle}>How it works</p>
          <ol className={s.sideList}>
            {IDEAS.map((x, j) => (
              <li key={x.slug}>
                <IntentLink href={ideaPath(x.slug)} aria-current={x.slug === slug ? "page" : undefined}>
                  <span className={s.sideNum}>{j + 1}</span>
                  <span>{x.title}</span>
                </IntentLink>
              </li>
            ))}
          </ol>
          <IntentLink href="/learn/glossary" className={s.sideWords}>
            Every word, in one sentence: the glossary
          </IntentLink>
        </nav>
      </div>
      <nav className={s.pager} aria-label="Next and previous">
        {prev ? (
          <IntentLink href={ideaPath(prev.slug)}>
            <span className={s.pagerLabel}>← Previous</span>
            <span className={s.pagerTitle}>{prev.title}</span>
          </IntentLink>
        ) : (
          <IntentLink href="/learn">
            <span className={s.pagerLabel}>← The map</span>
            <span className={s.pagerTitle}>How it works</span>
          </IntentLink>
        )}
        {next ? (
          <IntentLink href={ideaPath(next.slug)} className={s.next}>
            <span className={s.pagerLabel}>Next →</span>
            <span className={s.pagerTitle}>{next.title}</span>
          </IntentLink>
        ) : (
          <IntentLink href="/learn" className={s.next}>
            <span className={s.pagerLabel}>Back to →</span>
            <span className={s.pagerTitle}>The map of ideas</span>
          </IntentLink>
        )}
      </nav>
    </div>
  );
}
