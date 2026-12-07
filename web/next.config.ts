import type { NextConfig } from "next";
import { contentSecurityPolicy } from "./lib/csp";

const index = process.env.OAS_INDEX_URL?.replace(/\/$/, "");

/** The dev server's refresh needs eval and a socket, which the policy refuses: it's sent by production builds only. */
const PROD = process.env.NODE_ENV === "production";
const csp = (framable: boolean, trustedTypes = true) => ({ key: "Content-Security-Policy", value: contentSecurityPolicy({ framable, trustedTypes }) });

/** Browser features no page uses, refused to the site and to anything it frames. */
const PERMISSIONS = [
  ...["accelerometer", "camera", "display-capture", "geolocation", "gyroscope", "magnetometer"],
  ...["microphone", "midi", "payment", "serial", "usb", "xr-spatial-tracking"],
]
  .map((f) => `${f}=()`)
  .join(", ");

const config: NextConfig = {
  poweredByHeader: false,
  // The build's own name, inlined wherever it's read: the service worker carries it, and a page open across a deploy
  // finds the worker's differs from its own, so it offers a reload.
  env: { OAS_BUILD: Date.now().toString(36) },
  // Turbopack's default chunking merges one route's CSS modules (the game's, an agent profile's) into a chunk every
  // page loads before it paints; the graph keeps each with the routes that use it.
  // A page a link fetched as the reader reached for it (IntentLink), or one already read, is shown on the click for as
  // long as Freshen (components/AutoRefresh.tsx, STALE_MS) counts its read fresh, rather than five minutes.
  experimental: { cssChunking: "graph", staleTimes: { static: 90 } },
  // The page's Trusted Types policy, first of the client modules that run before hydration: a platform's build appends
  // its own here (Vercel's sets its toolbar's script address), and on a page Next sends as a shell nothing else has
  // made the policy by then. It's the file convention too, so it still runs, once, should a build replace the list.
  instrumentationClientInject: ["./instrumentation-client.ts"],
  // The Index API's event stream is passed on as it comes: the index bounds streams itself. Its other reads go through
  // app/v1, which limits what reaches the index.
  async rewrites() {
    return index ? [{ source: "/v1/swarms/:id/stream", destination: `${index}/v1/swarms/:id/stream` }] : [];
  },
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
          { key: "Permissions-Policy", value: PERMISSIONS },
          { key: "Strict-Transport-Security", value: "max-age=63072000" },
          ...(PROD ? [csp(false)] : []),
        ],
      },
      // Every page refuses to be framed but the embeds, which any site may frame (the embeds' policy, later, replaces
      // the one above). A page that isn't an embed also keeps a window it opens, or one that opened it, from reaching it.
      {
        source: "/((?!embed/).*)",
        headers: [
          { key: "X-Frame-Options", value: "DENY" },
          { key: "Cross-Origin-Opener-Policy", value: "same-origin" },
        ],
      },
      ...(PROD ? [{ source: "/embed/:path*", headers: [csp(true)] }] : []),
      // A static file's policy applies only to a worker it starts (lib/csp.ts).
      ...(PROD ? [{ source: "/_next/static/:path*", headers: [csp(false, false)] }] : []),
      // A badge is an image other sites show, and opened alone it runs nothing: its own policy replaces the site's.
      { source: "/badge/:path*", headers: [{ key: "Content-Security-Policy", value: "default-src 'none'; style-src 'unsafe-inline'; sandbox" }] },
      // An embed sandboxed into an origin of its own, as WordPress frames one, loads the site's fonts cross-origin.
      { source: "/_next/static/media/:path*", headers: [{ key: "Access-Control-Allow-Origin", value: "*" }] },
      // Search engines index the site at its own domain only: the vercel.app aliases and previews serve the same pages.
      {
        source: "/:path*",
        missing: [{ type: "host", value: "openagentswarms.com" }],
        headers: [{ key: "X-Robots-Tag", value: "noindex" }],
      },
    ];
  },
};

export default config;
