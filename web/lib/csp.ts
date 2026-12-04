/**
 * The site's Content-Security-Policy, which next.config.ts sends with every response. Pages are prerendered and
 * regenerated (ISR), so the HTML can't carry a per-request nonce, and Next writes each page's RSC payload into inline
 * scripts whose text changes with the data, so no hash can name them either: script-src has to allow inline scripts.
 * What it still refuses is a script from anywhere but this origin, eval, plugins, a <base> or a form aimed elsewhere,
 * and being framed (but the embeds). Everything a page fetches, shows or runs is this origin's, apart from what a page
 * makes itself: the blob: video a time-lapse records and the blob: worker the galaxy probes the GPU with. The data:
 * images the cards draw are drawn on the server, into PNGs.
 */
export function contentSecurityPolicy({ framable }: { framable: boolean }) {
  return [
    "default-src 'self'",
    "script-src 'self' 'unsafe-inline'",
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self'",
    "font-src 'self'",
    "connect-src 'self'",
    "media-src 'self' blob:",
    "worker-src 'self' blob:",
    "frame-src 'self'",
    "manifest-src 'self'",
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    `frame-ancestors ${framable ? "*" : "'none'"}`,
  ].join("; ");
}

/** Whether the policy is enforced, or only reported (a page's securitypolicyviolation events, which the e2e suite
 * fails on) while a change to it is proven: report-only met no violation in any mode or engine before it was enforced. */
export const CSP_ENFORCED = true;
