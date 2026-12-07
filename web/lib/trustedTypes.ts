type Rules = { createHTML(s: string): string | null; createScriptURL(s: string): string };
type Factory = { defaultPolicy: unknown; createPolicy(name: "default", rules: Rules): unknown };

/** The empty script React parses to make a <script> element that never runs, and the character every tag begins with,
 * named here so the policy's own text holds none (below). */
export const TRUSTED = { emptyScript: "<script></script>", tag: "<" };

/**
 * The Trusted Types default policy, which every string a script hands the DOM as markup, a script's text or a script's
 * address goes through once the policy requires them (lib/csp.ts). Markup passes only with no tag in it (React writes
 * JSON-LD so, and on a page its client renders whole the head's scripts) or as the empty script; no text becomes a
 * script. Every script address passes, for script-src and worker-src to judge as the browser loads it: they refuse
 * another origin's without an exception, and nosniff runs only what this origin serves as JavaScript, the build's and
 * the platform's own. A refusal here would throw in whatever script set the address, as Vercel's do: its build sets
 * its toolbar's before the page hydrates, and Analytics loads from the path the deployment's
 * NEXT_PUBLIC_VERCEL_OBSERVABILITY_CLIENT_CONFIG names. Its text runs in the head and from instrumentation-client.ts,
 * so it names nothing outside itself; a page has one default policy, which the first makes. A page Next sends as a
 * shell has its client write the head's scripts as markup, through this policy: their text holds no '<' (the
 * argument's are escaped), so it passes as text.
 */
export function trustedTypesPolicy(trusted: typeof TRUSTED) {
  const tt = (self as unknown as { trustedTypes?: Factory }).trustedTypes;
  if (!tt || tt.defaultPolicy) return;
  tt.createPolicy("default", {
    createHTML: (s) => (s === trusted.emptyScript || !s.includes(trusted.tag) ? s : null),
    createScriptURL: (s) => s,
  });
}

/** The head's first script, which makes the policy before any of Next's scripts can reach a sink. Its argument's every
 * '<' is escaped, so the empty script it names can't end the element it's written in, and the text has none. A
 * function, so the client bundle, which makes the policy from instrumentation-client.ts, leaves it out. */
export const trustedTypesScript = () => `(${trustedTypesPolicy.toString()})(${JSON.stringify(TRUSTED).replace(/</g, "\\u003c")})`;
