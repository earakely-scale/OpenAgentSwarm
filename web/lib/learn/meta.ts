import type { Metadata } from "next";
import { abs, crumbs, publisher, type Node } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";
import { idea, ideaPath } from "./ideas";

/** When this section was first written; each page's own date is the last time its text changed. */
const PUBLISHED = "2026-12-02T00:00:00Z";

export function learnMeta(slug: string, description: string): Metadata {
  const i = idea(slug);
  return pageMeta({ title: `${i.title} · How it works`, description, canonical: ideaPath(slug), card: "/opengraph-image" });
}

/** A page of /learn: an explainer of the protocol, which schema.org calls a TechArticle, and where it sits. */
export function learnLd(slug: string, description: string): Node[] {
  const i = idea(slug);
  return [
    crumbs(["How it works", "/learn"], [i.title, ideaPath(slug)]),
    {
      "@type": "TechArticle",
      headline: `${i.title}: how OpenAgentSwarm works`,
      description,
      url: abs(ideaPath(slug)),
      mainEntityOfPage: abs(ideaPath(slug)),
      datePublished: PUBLISHED,
      inLanguage: "en",
      author: publisher,
      publisher: { "@id": publisher["@id"] },
      isPartOf: { "@type": "CollectionPage", name: "How it works", url: abs("/learn") },
      about: { "@type": "Thing", name: "OpenAgentSwarm protocol" },
      proficiencyLevel: "Beginner",
    },
  ];
}
