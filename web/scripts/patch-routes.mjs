import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

/**
 * next-on-pages routes every request through `_worker.js` (`include: ["/*"]`).
 * That makes legacy public files (/privacy.html, /zh/, /assets/*) go through
 * Next routing instead of being served as static assets. Add explicit excludes
 * so Cloudflare Pages serves them without redirect loops, while /api/*, RSC
 * payloads and dynamic Next routes still go through the worker.
 */
const file = join(process.cwd(), ".vercel/output/static/_routes.json");
const current = JSON.parse(readFileSync(file, "utf8"));
const exclude = new Set([
  ...(current.exclude || []),
  "/_next/static/*",
  "/assets/*",
  "/*.html",
  "/zh/*",
  "/privacy*",
  "/terms*",
  "/styles.css",
  "/theme-warm.css",
  "/app.js",
  "/favicon.ico",
  "/pdf.worker.min.mjs",
  "/*.txt",
  "/*.xml",
  "/manifest.webmanifest",
  "/cdn-cgi/*",
]);

writeFileSync(file, `${JSON.stringify({ version: 1, include: current.include || ["/*"], exclude: [...exclude] }, null, 0)}\n`);
console.log("[patch-routes] wrote", file, "excludes:", [...exclude].length);
