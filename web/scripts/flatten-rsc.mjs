import { copyFileSync, existsSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

/**
 * Next static export writes RSC payloads as `<route>/index.txt`, while the
 * client prefetches `<route>.txt?_rsc=…`. Copy the payload to the flat path so
 * prefetch requests do not 404 (and Lighthouse best-practices stays clean).
 */
const out = join(process.cwd(), "out");
if (!existsSync(out)) {
  // Server build (Cloudflare next-on-pages) does not produce out/.
  console.log("[flatten-rsc] no out/; skipping (server build).");
  process.exit(0);
}

let copied = 0;
function walk(dir) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) walk(path);
  }
  if (dir === out) return;
  const indexTxt = join(dir, "index.txt");
  if (!existsSync(indexTxt)) return;
  const rel = relative(out, dir);
  if (!rel || rel.startsWith("_next") || rel.startsWith("assets")) return;
  const target = join(out, `${rel}.txt`);
  copyFileSync(indexTxt, target);
  copied += 1;
}

walk(out);
console.log(`[flatten-rsc] copied ${copied} route payload(s)`);
