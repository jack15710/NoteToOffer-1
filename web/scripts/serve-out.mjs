import { createReadStream, existsSync, readFileSync, statSync } from "node:fs";
import { createServer } from "node:http";
import { extname, join, normalize, resolve, sep } from "node:path";
import { gzipSync } from "node:zlib";

/**
 * Minimal static server for the exported `out/` directory.
 * Used for local Lighthouse runs (`pnpm preview`), not for production.
 * It gzips text assets and mirrors the `_headers` cache policy so CWV numbers
 * are closer to Cloudflare Pages than a bare Python static server.
 */
const root = resolve(process.cwd(), "out");
const port = Number(process.env.PORT || 4173);
const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".webp": "image/webp",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
  ".xml": "application/xml; charset=utf-8",
  ".pdf": "application/pdf",
  ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
};
const compressible = new Set([".html", ".js", ".mjs", ".css", ".json", ".svg", ".txt", ".xml"]);
const gzipCache = new Map();

if (!existsSync(root)) {
  console.error("[preview] out/ not found. Run `pnpm build` first.");
  process.exit(1);
}

function cacheControl(pathname, type) {
  if (pathname.startsWith("/_next/static/") || pathname.startsWith("/assets/")) {
    return "public, max-age=31536000, immutable";
  }
  if (type.includes("text/html")) return "public, max-age=0, must-revalidate";
  return "public, max-age=60";
}

function send(req, res, status, file, pathname, head = false) {
  const type = types[extname(file)] || "application/octet-stream";
  const headers = {
    "Content-Type": type,
    "Cache-Control": cacheControl(pathname, type),
    "X-Content-Type-Options": "nosniff",
  };
  const acceptsGzip = String(req.headers["accept-encoding"] || "").includes("gzip");
  const ext = extname(file);
  if (acceptsGzip && compressible.has(ext)) {
    let body = gzipCache.get(file);
    if (!body) {
      body = gzipSync(readFileSync(file));
      gzipCache.set(file, body);
    }
    headers["Content-Encoding"] = "gzip";
    headers["Content-Length"] = String(body.length);
    headers["Vary"] = "Accept-Encoding";
    res.writeHead(status, headers);
    if (head) return res.end();
    return res.end(body);
  }
  headers["Content-Length"] = String(statSync(file).size);
  res.writeHead(status, headers);
  if (head) return res.end();
  createReadStream(file).pipe(res);
}

createServer((req, res) => {
  const url = new URL(req.url || "/", `http://${req.headers.host || "localhost"}`);
  let pathname;
  try {
    pathname = decodeURIComponent(url.pathname);
  } catch {
    return send(req, res, 400, join(root, "404.html"), "/404.html", req.method === "HEAD");
  }
  const safe = normalize(pathname).replace(/^(\.\.[/\\])+/, "");
  let file = resolve(join(root, safe));
  if (!file.startsWith(root + sep) && file !== root) {
    return send(req, res, 403, join(root, "404.html"), "/404.html", req.method === "HEAD");
  }
  if (existsSync(file) && statSync(file).isDirectory()) file = join(file, "index.html");
  if (!existsSync(file) && !extname(file)) file = join(root, safe, "index.html");
  if (!existsSync(file)) {
    return send(req, res, 404, join(root, "404.html"), "/404.html", req.method === "HEAD");
  }
  return send(req, res, 200, file, pathname, req.method === "HEAD");
}).listen(port, "127.0.0.1", () => {
  console.log(`[preview] http://127.0.0.1:${port}/`);
});
