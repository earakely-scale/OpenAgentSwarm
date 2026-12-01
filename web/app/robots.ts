import type { MetadataRoute } from "next";

const site = process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com";

export default function robots(): MetadataRoute.Robots {
  return {
    // The index's JSON API (/v1) and the feeds are for programs; everything else is for people and search.
    rules: { userAgent: "*", allow: "/", disallow: ["/v1/"] },
    sitemap: `${site}/sitemap.xml`,
    host: site,
  };
}
