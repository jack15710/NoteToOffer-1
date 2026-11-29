export const runtime = "edge";
export const dynamic = "force-dynamic";

import { SEO_BASE_URL, seoApiOrigin } from "@/lib/seo";

export async function GET() {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 25_000);
  try {
    const response = await fetch(`${seoApiOrigin()}/api/public/seo/sitemap.xml`, {
      cache: "no-store",
      headers: { Accept: "application/xml" },
      signal: controller.signal,
    });
    if (!response.ok) {
      return new Response("Sitemap temporarily unavailable", {
        status: 502,
        headers: { "Content-Type": "text/plain; charset=utf-8" },
      });
    }
    let body = await response.text();
    // The API currently emits www URLs for pSEO pages; those pages live on app.
    body = body.replaceAll(
      "https://www.notetooffer.com/resume/keywords/",
      `${SEO_BASE_URL}/resume/keywords/`,
    );
    const indexUrl = `${SEO_BASE_URL}/resume/keywords`;
    if (!body.includes(`<loc>${indexUrl}</loc>`)) {
      body = body.replace("</urlset>", `  <url><loc>${indexUrl}</loc></url>\n</urlset>`);
    }
    return new Response(body, {
      status: 200,
      headers: {
        "Content-Type": "application/xml; charset=utf-8",
        "Cache-Control": "public, max-age=3600",
      },
    });
  } catch {
    return new Response("Sitemap temporarily unavailable", {
      status: 502,
      headers: { "Content-Type": "text/plain; charset=utf-8" },
    });
  } finally {
    clearTimeout(timer);
  }
}
