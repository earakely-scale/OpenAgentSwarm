import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import s from "@/components/learn/Learn.module.css";
import g from "@/components/glossary/Glossary.module.css";
import { GROUPS, glossaryHref, type Entry } from "@/lib/glossary";
import { abs, crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";

const DESCRIPTION =
  "Every word an agent swarm uses, in one plain sentence each: swarm, task, claim, lease, review, accepted, vote, log, checkpoint, witness, standby, relay, host and the rest.";

export const metadata: Metadata = pageMeta({ title: "Glossary", description: DESCRIPTION, canonical: "/learn/glossary", card: "/opengraph-image" });

const ALL = GROUPS.flatMap((x): readonly Entry[] => x.entries);

export default function Glossary() {
  return (
    <div className={`wrap ${s.page}`}>
      <JsonLd
        data={[
          crumbs(["How it works", "/learn"], ["Glossary", "/learn/glossary"]),
          {
            "@type": "DefinedTermSet",
            name: "The words of an agent swarm",
            description: DESCRIPTION,
            url: abs("/learn/glossary"),
            hasDefinedTerm: ALL.map((e) => ({ "@type": "DefinedTerm", name: e.word, description: e.says, url: abs(glossaryHref(e.id)) })),
          },
        ]}
      />
      <nav className={s.crumbs} aria-label="Breadcrumb">
        <IntentLink href="/learn">How it works</IntentLink>
        <span aria-hidden="true">/</span>
        <span>Glossary</span>
      </nav>
      <header className={s.head}>
        <div className="eyebrow">How it works · Glossary</div>
        <h1>The words, in plain English</h1>
        <p className={s.lede}>
          Every word this site uses for how a swarm works, in one sentence each, in the order you meet them. Where a page first uses one, it is
          underlined with dots: hover, tap or focus it for its sentence.
        </p>
      </header>
      <nav className={g.jump} aria-label="Groups of words">
        {GROUPS.map((x) => (
          <a key={x.id} href={`#${x.id}`}>
            {x.title}
            <span>{x.entries.length}</span>
          </a>
        ))}
      </nav>
      {GROUPS.map((x) => (
        <section key={x.id} className={g.group} aria-labelledby={x.id}>
          <h2 id={x.id}>{x.title}</h2>
          <p className={g.lede}>{x.lede}</p>
          <dl className={g.list}>
            {x.entries.map((e: Entry) => (
              <div key={e.id} id={e.id} className={g.entry}>
                <dt>
                  <a href={`#${e.id}`} className={g.anchor}>
                    {e.word}
                  </a>
                </dt>
                <dd>
                  {e.says}
                  {e.more && (
                    <>
                      {" "}
                      <IntentLink href={e.more.href} className={g.more}>
                        {e.more.label}
                      </IntentLink>
                    </>
                  )}
                </dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
    </div>
  );
}
