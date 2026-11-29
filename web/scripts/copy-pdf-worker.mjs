import { copyFileSync, existsSync, mkdirSync, statSync } from "node:fs";
import { dirname, join } from "node:path";

/**
 * PDF.js needs its worker as a standalone asset. We copy it into public/ at
 * dev/build time instead of committing a ~1 MB generated file.
 */
const root = process.cwd();
const source = join(root, "node_modules", "pdfjs-dist", "build", "pdf.worker.min.mjs");
const target = join(root, "public", "pdf.worker.min.mjs");

if (!existsSync(source)) {
  console.error(`[pdf-worker] missing ${source}; run pnpm install first.`);
  process.exit(1);
}

mkdirSync(dirname(target), { recursive: true });
copyFileSync(source, target);
const kb = Math.round(statSync(target).size / 1024);
console.log(`[pdf-worker] copied pdf.worker.min.mjs (${kb} KB) -> public/`);
