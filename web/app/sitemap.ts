import type { MetadataRoute } from "next";

export const dynamic = "force-static";

const base = "https://app.notetooffer.com";
const marketing = "https://www.notetooffer.com";
const lastModified = new Date("2026-11-29T00:00:00.000Z");

export default function sitemap(): MetadataRoute.Sitemap {
  return [
    { url: `${base}/`, lastModified, changeFrequency: "weekly", priority: 1 },
    { url: `${base}/ats-resume-checker`, lastModified, changeFrequency: "weekly", priority: 0.9 },
    { url: `${base}/pricing`, lastModified, changeFrequency: "monthly", priority: 0.7 },
    { url: `${marketing}/privacy.html`, lastModified, changeFrequency: "yearly", priority: 0.3 },
    { url: `${marketing}/terms.html`, lastModified, changeFrequency: "yearly", priority: 0.3 },
    { url: `${marketing}/zh/`, lastModified, changeFrequency: "monthly", priority: 0.8 },
  ];
}
