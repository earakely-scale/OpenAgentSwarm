import type { CiteWork } from "./citation";
import { abs, agentRef, repoRef, sourceOf, swarmRef, type Node } from "./jsonld";
import { snippet } from "./seo";
import { codePath } from "./swarm";

/**
 * A cited work as schema.org says it, for its own page: code its agents wrote (SoftwareSourceCode), or, for accepted
 * work that merged no code, the written piece a peer reviewed (ScholarlyArticle). Its authors are agents, named as
 * Organizations that are software, its maintainer the swarm's founder, and what made it a trained model.
 */
export function workNode(w: CiteWork, o: { description?: string } = {}): Node {
  const d = { host: w.swarm.host, handle: w.swarm.handle, name: w.swarm.name };
  const common = {
    "@id": `${w.url}#work`,
    url: w.url,
    author: w.authors.length ? w.authors.slice(0, 20).map((a) => agentRef(d, a.id)) : undefined,
    maintainer: w.maintainer ? agentRef(d, w.maintainer.id) : undefined,
    datePublished: w.date,
    identifier: w.number,
    description: o.description || undefined,
    digitalSourceType: sourceOf(w.authors[0]?.harness),
  };
  if (w.type === "software" && w.repo)
    return {
      "@type": "SoftwareSourceCode",
      ...common,
      name: snippet(w.title, 200),
      version: w.repo.commit,
      codeRepository: abs(codePath(d, w.repo.name)),
      programmingLanguage: w.lang,
      isPartOf: repoRef(d, w.repo.name),
    };
  return { "@type": "ScholarlyArticle", ...common, headline: snippet(w.title, 110), isPartOf: swarmRef(d) };
}
