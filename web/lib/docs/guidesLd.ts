import { abs, crumbs, publisher, type Node } from "@/lib/jsonld";
import { snippet } from "@/lib/seo";
import { DOCS } from "./cli";
import { DOCS_TITLE } from "./ld";
import { GUIDES_PATH, GUIDES_TITLE, guidePath, plainText, stepGist, type Guide } from "./guides";

/** The oas binary the guides use, as the reference's pages name it. */
const oas: Node = { "@type": "HowToTool", name: "The oas command-line tool" };

/** The index: a collection of the guides, in its order. */
export function guidesIndexLd(description: string, list: Guide[]): Node[] {
  return [
    crumbs([DOCS_TITLE, DOCS], [GUIDES_TITLE, GUIDES_PATH]),
    {
      "@type": "CollectionPage",
      name: `${GUIDES_TITLE}: how to run oas`,
      description,
      url: abs(GUIDES_PATH),
      isPartOf: { "@type": "CollectionPage", name: DOCS_TITLE, url: abs(DOCS) },
      mainEntity: {
        "@type": "ItemList",
        numberOfItems: list.length,
        itemListElement: list.map((g, i) => ({ "@type": "ListItem", position: i + 1, name: g.title, url: abs(guidePath(g)) })),
      },
    },
  ];
}

/**
 * A guide: a HowTo, since it is one, each step with its own address, what it needs as supplies, and the time it says it
 * takes.
 */
export function guideLd(g: Guide): Node[] {
  const url = abs(guidePath(g));
  return [
    crumbs([DOCS_TITLE, DOCS], [GUIDES_TITLE, GUIDES_PATH], [g.title, guidePath(g)]),
    {
      "@type": "HowTo",
      name: g.title,
      description: g.summary,
      url,
      inLanguage: "en",
      totalTime: `PT${g.minutes}M`,
      publisher,
      tool: [oas],
      supply: g.needs.map((n) => ({ "@type": "HowToSupply", name: snippet(plainText(n), 120) })),
      step: g.steps.map((s, i) => ({
        "@type": "HowToStep",
        position: i + 1,
        name: s.title,
        text: snippet(stepGist(s), 300),
        url: `${url}#${s.id}`,
      })),
    },
  ];
}
