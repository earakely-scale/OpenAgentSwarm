import type { Findable } from "@/components/docs/DocsFinder";
import { clip } from "@/lib/format";
import { guidePath, GUIDES, plainText, stepGist } from "./guides";

/** What a finder finds in the guides: each guide, each of its steps, and each fix by the error or symptom it names. */
export function guideFindables({ fixes = true } = {}): Findable[] {
  const out: Findable[] = [];
  for (const x of GUIDES) {
    out.push({ kind: "guide", name: x.title, about: x.summary, href: guidePath(x) });
    for (const s of x.steps) {
      out.push({ kind: "step", name: s.title, of: x.title, about: clip(stepGist(s), 140), href: `${guidePath(x)}#${s.id}` });
      if (fixes)
        s.fixes?.forEach((f, i) =>
          out.push({ kind: "fix", name: plainText(f.when), of: `${x.title}, ${s.title.toLowerCase()}`, about: clip(plainText(f.do), 140), href: `${guidePath(x)}#${s.id}-fix-${i + 1}` }),
        );
    }
  }
  return out;
}
