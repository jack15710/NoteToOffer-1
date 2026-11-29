import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";

const ROOTS = ["app", "components", "lib"];
const FORBIDDEN = [
  "answer-audio",
  "audio_b64",
  "interview/audio",
  "MediaRecorder",
  "getUserMedia",
  "mediaDevices",
  "audio/webm",
  "audio/wav",
];

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    const stat = statSync(path);
    if (stat.isDirectory()) return files(path);
    return /\.(ts|tsx)$/.test(name) ? [path] : [];
  });
}

describe("Web interviews stay text-only", () => {
  it("never references recording or audio upload endpoints", () => {
    const hits: string[] = [];
    for (const root of ROOTS) {
      for (const file of files(root)) {
        const source = readFileSync(file, "utf8");
        for (const needle of FORBIDDEN) {
          if (source.includes(needle)) hits.push(`${file}: ${needle}`);
        }
      }
    }
    assert.deepEqual(hits, [], `Audio/recording references found:\n${hits.join("\n")}`);
  });
});
