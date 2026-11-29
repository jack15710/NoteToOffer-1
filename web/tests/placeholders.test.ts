import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  applyPlaceholderValue,
  extractPlaceholders,
  extractPlaceholdersFromUnits,
  findPlaceholderTokens,
  replacePlaceholder,
  splitPlaceholders,
  unresolvedPlaceholderCount,
} from "../lib/placeholders";
import type { Unit } from "../lib/types";

const units: Unit[] = [
  { id: "R001", kind: "bullet", text: "- Built it, saving [CONFIRM: hours per week] per week" },
  { id: "R002", kind: "bullet", text: "- Cut latency by [ADD VERIFIED METRIC: percent]" },
  { id: "R003", kind: "bullet", text: "- Led a team of [CONFIRM: team size] engineers" },
];

describe("placeholders", () => {
  it("detects CONFIRM and metric placeholders", () => {
    assert.deepEqual(findPlaceholderTokens("saved [CONFIRM: hours per week]"), [
      "[CONFIRM: hours per week]",
    ]);
    assert.deepEqual(findPlaceholderTokens("reduced by [ADD VERIFIED METRIC: percent]"), [
      "[ADD VERIFIED METRIC: percent]",
    ]);
    assert.deepEqual(findPlaceholderTokens("draft [suggest: number]"), ["[suggest: number]"]);
  });

  it("does not flag normal bracketed text without a fact prefix", () => {
    assert.deepEqual(findPlaceholderTokens("Use [Python, SQL] for this role."), []);
    assert.deepEqual(findPlaceholderTokens("[remote] is a location."), []);
  });

  it("counts duplicate placeholders and extracts labels", () => {
    const found = extractPlaceholders([
      "[CONFIRM: team size] and [CONFIRM: team size]",
      "[ADD VERIFIED METRIC: percent]",
    ]);
    assert.equal(found.length, 2);
    assert.equal(found.find((item) => item.token === "[CONFIRM: team size]")?.count, 2);
    assert.equal(
      found.find((item) => item.token === "[ADD VERIFIED METRIC: percent]")?.label,
      "percent",
    );
  });

  it("counts unresolved placeholders in units", () => {
    assert.equal(unresolvedPlaceholderCount(units), 3);
    assert.equal(extractPlaceholdersFromUnits(units).length, 3);
  });

  it("replaces every occurrence and clears the gate", () => {
    const resolved = units.map((unit) => ({
      ...unit,
      text: replacePlaceholder(unit.text, "[CONFIRM: team size]", "4"),
    }));
    assert.equal(unresolvedPlaceholderCount(resolved), 2);

    const all = applyPlaceholderValue(
      applyPlaceholderValue(
        applyPlaceholderValue(units, "[CONFIRM: hours per week]", "6"),
        "[ADD VERIFIED METRIC: percent]",
        "40%",
      ),
      "[CONFIRM: team size]",
      "4",
    );
    assert.equal(unresolvedPlaceholderCount(all), 0);
    assert.ok(all[0].text.includes("saving 6 per week"));
    assert.ok(all[2].text.includes("team of 4 engineers"));
  });

  it("splits text into placeholder and non-placeholder segments", () => {
    const segments = splitPlaceholders("Saved [CONFIRM: hours] per week");
    assert.deepEqual(
      segments.map((segment) => segment.type),
      ["text", "placeholder", "text"],
    );
    assert.equal(segments[1].value, "[CONFIRM: hours]");
  });
});
