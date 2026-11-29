import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { translate, interpolate } from "../lib/i18n";
import { LOCALES, LOCALE_LABELS, isLocale, toReportLanguage } from "../lib/i18n/config";

const dictionary = JSON.parse(
  readFileSync(join(process.cwd(), "lib/i18n/messages/zh-Hans.json"), "utf8"),
) as Record<string, string>;

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    const stat = statSync(path);
    if (stat.isDirectory()) return files(path);
    return /\.(ts|tsx)$/.test(name) ? [path] : [];
  });
}

function literalKeys(): string[] {
  const keys = new Set<string>();
  for (const root of ["app", "components"]) {
    for (const file of files(root)) {
      const source = readFileSync(file, "utf8");
      for (const match of source.matchAll(/\bt\(\s*"((?:[^"\\]|\\.)*)"/g)) {
        keys.add(JSON.parse(`"${match[1]}"`));
      }
    }
  }
  return [...keys];
}

describe("i18n engine", () => {
  it("uses English source strings for en and the table for zh-Hans", () => {
    assert.equal(translate("en", {}, "Review credits left: {0}", [3]), "Review credits left: 3");
    assert.equal(translate("zh-Hans", { "Review credits left: {0}": "剩余评审次数：{0}" }, "Review credits left: {0}", [3]), "剩余评审次数：3");
  });

  it("falls back to the English key when a translation is missing", () => {
    assert.equal(translate("zh-Hans", {}, "Not translated yet"), "Not translated yet");
    assert.equal(interpolate("Saved {0} of {1}", [2, 4]), "Saved 2 of 4");
  });

  it("keeps report language separate from interface language", () => {
    assert.deepEqual([...LOCALES], ["en", "zh-Hans"]);
    assert.equal(LOCALE_LABELS["zh-Hans"], "中文（简体）");
    assert.equal(isLocale("zh-Hans"), true);
    assert.equal(isLocale("zh"), false);
    assert.equal(toReportLanguage("zh-Hans"), "zh");
    assert.equal(toReportLanguage("en"), "en");
  });
});

describe("Chinese coverage", () => {
  it("has a zh-Hans entry for every literal t() key in app/components", () => {
    const missing = literalKeys().filter((key) => !(key in dictionary));
    assert.deepEqual(missing, [], `Missing Chinese keys:\n${missing.join("\n")}`);
  });

  it("preserves interpolation placeholders between English key and Chinese value", () => {
    const bad: string[] = [];
    for (const key of literalKeys()) {
      const value = dictionary[key];
      if (!value) continue;
      const expected = [...key.matchAll(/\{(\d+)\}/g)].map((match) => match[1]).sort();
      const actual = [...value.matchAll(/\{(\d+)\}/g)].map((match) => match[1]).sort();
      if (expected.join(",") !== actual.join(",")) bad.push(`${key} -> ${value}`);
    }
    assert.deepEqual(bad, [], `Placeholder mismatches:\n${bad.join("\n")}`);
  });
});
