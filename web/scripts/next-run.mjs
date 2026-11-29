import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { resolve } from "node:path";

/**
 * Next 15 ships a native SWC binary, but on some macOS sandboxes the binary's
 * code signature is rejected by the host process. Force the official WASM
 * fallback on darwin; Linux CI (Cloudflare Pages) uses the native binary.
 */
const command = process.argv[2] || "build";
const env = { ...process.env };
const isStatic = command === "build:static";
const nextCommand = isStatic ? "build" : command;

if (isStatic) env.NEXT_EXPORT = "1";

if (process.platform === "darwin") {
  const wasmPackage = resolve(process.cwd(), "node_modules/@next/swc-wasm-nodejs");
  if (!existsSync(resolve(wasmPackage, "wasm.js"))) {
    console.error(
      "[next-run] @next/swc-wasm-nodejs is missing. Run `pnpm install` (it is a devDependency).",
    );
    process.exit(1);
  }
  env.NEXT_TEST_WASM_DIR = wasmPackage;
}

const nextBin = resolve(process.cwd(), "node_modules/next/dist/bin/next");
const result = spawnSync(process.execPath, [nextBin, nextCommand], {
  env,
  stdio: "inherit",
});

process.exit(result.status ?? 1);
