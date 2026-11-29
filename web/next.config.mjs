/**
 * Web v1 is deployed to Cloudflare Pages with @cloudflare/next-on-pages.
 * The legacy static export remains available with NEXT_EXPORT=1 for local preview.
 *
 * Browser API traffic always goes to same-origin `/api/*`:
 *   - production: the next-on-pages worker rewrites /api/* to API_ORIGIN
 *   - local dev:  the Next.js rewrite below proxies to API_ORIGIN
 *
 * The backend does not currently send CORS headers, so going direct from the
 * browser is opt-in only (`NEXT_PUBLIC_API_PROXY=0` + a backend allowlist).
 */
const isStaticExport = process.env.NEXT_EXPORT === "1";
const apiOrigin =
  process.env.API_ORIGIN ||
  process.env.NEXT_PUBLIC_API_BASE ||
  "https://api.notetooffer.com";

/** @type {import('next').NextConfig} */
const nextConfig = {
  ...(isStaticExport ? { output: "export" } : {}),
  trailingSlash: true,
  skipTrailingSlashRedirect: true,
  images: { unoptimized: true },
  poweredByHeader: false,
  reactStrictMode: true,
  devIndicators: false,
  ...(isStaticExport
    ? {}
    : {
        async redirects() {
          return [
            { source: "/quick-check", destination: "/ats-resume-checker", permanent: true },
            { source: "/quick-check/", destination: "/ats-resume-checker", permanent: true },
            { source: "/resume-keywords", destination: "/resume/keywords", permanent: true },
            { source: "/resume-keywords/", destination: "/resume/keywords", permanent: true },
          ];
        },
        async rewrites() {
          return [
            {
              source: "/api/:path*",
              destination: `${apiOrigin.replace(/\/$/, "")}/api/:path*`,
            },
          ];
        },
      }),
};

export default nextConfig;
