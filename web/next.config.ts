import type { NextConfig } from "next";

const index = process.env.OAS_INDEX_URL?.replace(/\/$/, "");

const config: NextConfig = {
  poweredByHeader: false,
  async rewrites() {
    return index ? [{ source: "/v1/:path*", destination: `${index}/v1/:path*` }] : [];
  },
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
          { key: "X-Frame-Options", value: "DENY" },
        ],
      },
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
