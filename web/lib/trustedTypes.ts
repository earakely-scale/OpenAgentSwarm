type Rules = { createHTML(s: string): string | null; createScriptURL(s: string): string | null };
type Factory = { defaultPolicy: unknown; createPolicy(name: "default", rules: Rules): unknown };

/**
 * What the policy lets through by name: the empty script React parses to make a <script> element that never runs, and
 * the scripts of this origin a page's own scripts start by address (the build's chunks and its workers, the service
 * worker, and Vercel Analytics' script, which @vercel/analytics/next loads from /_vercel unless the page names another
 * base path, and this site's doesn't). `tag` is the character every tag begins with, named here so the policy's own
 * text holds none (below).
 */
export const TRUSTED = {
  emptyScript: "<script></script>",
  tag: "<",
  prefixes: ["/_next/static/"],
  paths: ["/sw.js", "/_vercel/insights/script.js"],
};

/**
 * The Trusted Types default policy, which every string a script hands the DOM as markup or as a script's address goes
 * through once the policy requires them (lib/csp.ts). It passes what the site and its libraries hand it and nothing an
 * attacker's string could turn into code: markup with no tag in it (React writes JSON-LD, and on a page its client
 * renders whole the head's scripts, as text), what `trusted` names, and workers from this page's own blobs. It makes
 * no script from text, so a script whose text was set from a string never runs. Its text runs in the head and from
 * instrumentation-client.ts, so it names nothing outside itself; a page has one default policy, which the first makes.
 * A page Next sends as a shell has its client write the head's scripts as markup, through this policy: their text
 * holds no '<' (the argument's are escaped), so it passes as text.
 */
export function trustedTypesPolicy(trusted: typeof TRUSTED) {
  const tt = (self as unknown as { trustedTypes?: Factory }).trustedTypes;
  if (!tt || tt.defaultPolicy) return;
  tt.createPolicy("default", {
    createHTML: (s) => (s === trusted.emptyScript || !s.includes(trusted.tag) ? s : null),
    createScriptURL: (s) => {
      if (s.startsWith(`blob:${self.origin}/`)) return s;
      const u = new URL(s, location.href);
      const named = trusted.paths.includes(u.pathname) || trusted.prefixes.some((p) => u.pathname.startsWith(p));
      return u.origin === location.origin && named ? s : null;
    },
  });
}

/** The head's first script, which makes the policy before any of Next's scripts can reach a sink. Its argument's every
 * '<' is escaped, so the empty script it names can't end the element it's written in, and the text has none. A
 * function, so the client bundle, which makes the policy from instrumentation-client.ts, leaves it out. */
export const trustedTypesScript = () => `(${trustedTypesPolicy.toString()})(${JSON.stringify(TRUSTED).replace(/</g, "\\u003c")})`;
