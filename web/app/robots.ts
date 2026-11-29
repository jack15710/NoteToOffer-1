import type { MetadataRoute } from "next";

export const dynamic = "force-static";

const base = "https://app.notetooffer.com";

export default function robots(): MetadataRoute.Robots {
  return {
    rules: [
      {
        userAgent: "*",
        allow: "/",
        disallow: ["/app", "/review", "/report", "/account", "/login", "/register", "/api/"],
      },
    ],
    sitemap: `${base}/sitemap.xml`,
    host: base,
  };
}
