import { REPO } from "@/lib/format";
import { abs, crumbs, publisher, type Node } from "@/lib/jsonld";
import { snippet } from "@/lib/seo";
import { CLI, DOCS, docsPath, groupOf, type DocCommand } from "./cli";

/** When the reference was first published; it changes with the CLI, and each page names no date it can't vouch for. */
const PUBLISHED = "2026-12-03T00:00:00Z";

export const DOCS_TITLE = "Operator docs";

/** The oas binary every page documents, which schema.org calls a SoftwareApplication; its code is on GitHub. */
const oas: Node = {
  "@type": "SoftwareApplication",
  name: "oas",
  applicationCategory: "DeveloperApplication",
  operatingSystem: "Linux, macOS, Windows",
  sameAs: REPO,
};

/** The index: a collection of the command pages, in the order it lists them. */
export function docsIndexLd(description: string, order: DocCommand[]): Node[] {
  return [
    crumbs([DOCS_TITLE, DOCS]),
    {
      "@type": "CollectionPage",
      name: `${DOCS_TITLE}: the oas command line`,
      description,
      url: abs(DOCS),
      about: oas,
      mainEntity: {
        "@type": "ItemList",
        numberOfItems: order.length,
        itemListElement: order.map((c, i) => ({ "@type": "ListItem", position: i + 1, name: `oas ${c.name}`, url: abs(docsPath(c)) })),
      },
    },
  ];
}

/** A command's page: a TechArticle about oas, part of the reference, with where it sits in it. */
export function commandLd(c: DocCommand): Node[] {
  const url = abs(docsPath(c));
  const parent = c.parent ? CLI.commands.find((x) => x.name === c.parent) : undefined;
  return [
    crumbs([DOCS_TITLE, DOCS], ...(parent ? [[`oas ${parent.name}`, docsPath(parent)] as [string, string]] : []), [`oas ${c.name}`, docsPath(c)]),
    {
      "@type": "TechArticle",
      headline: snippet(`oas ${c.name}: ${c.summary}`, 110),
      description: c.summary,
      url,
      mainEntityOfPage: url,
      datePublished: PUBLISHED,
      inLanguage: "en",
      author: publisher,
      publisher: { "@id": publisher["@id"] },
      isPartOf: { "@type": "CollectionPage", name: DOCS_TITLE, url: abs(DOCS) },
      articleSection: groupOf(c).title,
      about: oas,
      dependencies: "The oas binary",
    },
  ];
}
