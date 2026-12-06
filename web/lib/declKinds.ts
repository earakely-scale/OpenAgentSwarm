/** The kinds of declaration the search names, as its decl_kind filter takes them, with how the site writes them. */
export const DECL_KIND_LABEL: Record<string, string> = {
  theorem: "Theorem", lemma: "Lemma", def: "Def", abbrev: "Abbrev", instance: "Instance", structure: "Structure", class: "Class",
  inductive: "Inductive", axiom: "Axiom", opaque: "Opaque", example: "Example", irreducible_def: "Irreducible def", alias: "Alias",
  namespace: "Namespace",
};
