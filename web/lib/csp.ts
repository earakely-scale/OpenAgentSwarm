/** Where browsers send each violation of the policy (app/api/csp-report), which writes it to the site's log. */
export const CSP_REPORT_PATH = "/api/csp-report";

/**
 * The site's Content-Security-Policy, which next.config.ts sends with every response. A script runs only from this
 * origin, and an inline one only as an element: no event handler attribute runs, however it reached the page.
 *
 * script-src keeps 'unsafe-inline' for elements because pages are prerendered and regenerated (ISR): Next writes each
 * page's RSC payload into inline scripts (`self.__next_f.push([1, …])`) whose text is the page's data, so no hash
 * sent in a header can name them, and a nonce needs a render per request. Next's experimental.sri hashes only the
 * external chunks. The site's own inline scripts (the head's two, Next's bootstrap and Turbopack's chunk list) are
 * constant, but a hash beside 'unsafe-inline' turns it off, which would refuse the payload. So what keeps a member's
 * script out of the HTML is escaping (React, lib/jsonld.ts); the policy refuses everything else: handlers, scripts
 * from anywhere else, eval, plugins, a <base> or form aimed elsewhere, and being framed (but the embeds).
 *
 * With `trustedTypes`, a script can't hand the DOM a string as markup, a script's text or a script's address but
 * through the default policy (lib/trustedTypes.ts), which no other policy may replace. Static files leave it out:
 * their policy applies only to a worker one starts, and Turbopack's worker loads its chunks by plain address.
 *
 * Everything a page fetches, shows or runs is this origin's, apart from what a page makes itself: the blob: video a
 * time-lapse records and the blob: workers it and the galaxy start. The data: images the cards draw are drawn on the
 * server, into PNGs. A violation is reported to CSP_REPORT_PATH, with up to 40 characters of a script or a string
 * refused ('none' takes no 'report-sample' beside it, so a handler's own text isn't sent).
 */
export function contentSecurityPolicy({ framable, trustedTypes }: { framable: boolean; trustedTypes: boolean }) {
  return [
    "default-src 'self'",
    "script-src 'self' 'unsafe-inline' 'report-sample'",
    "script-src-attr 'none'",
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
    ...(trustedTypes ? ["require-trusted-types-for 'script'", "trusted-types default"] : []),
    `report-uri ${CSP_REPORT_PATH}`,
  ].join("; ");
}

/** The policy enforced while the one above is only reported (a page's securitypolicyviolation events, which the e2e
 * suite fails on, and the report endpoint's log). */
export function previousPolicy({ framable }: { framable: boolean }) {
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

/** A policy as it's only reported: report-only ignores frame-ancestors, and browsers say so in the console. */
export const reportOnly = (policy: string) =>
  policy
    .split("; ")
    .filter((d) => !d.startsWith("frame-ancestors"))
    .join("; ");
