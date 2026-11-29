import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  keywordCoverage,
  normalizeKeywords,
  termPresent,
  toTermList,
  uniqueTerms,
} from "../lib/keywords";
import type { Unit } from "../lib/types";

const units: Unit[] = [
  { id: "R001", kind: "bullet", text: "- Built A/B testing for the checkout flow" },
  { id: "R002", kind: "skills", text: "Python, SQL, AWS, Node.js, C++" },
];

describe("keyword coverage", () => {
  it("handles word boundaries without substring false positives", () => {
    assert.equal(termPresent("SQL", "Python, SQL, AWS"), true);
    assert.equal(termPresent("SQL", "MySQL and NoSQL"), false);
    assert.equal(termPresent("A/B testing", "Built A/B testing for checkout"), true);
    assert.equal(termPresent("C++", "C++ and Python"), true);
  });

  it("computes coverage and missing terms locally", () => {
    const coverage = keywordCoverage(units, [
      "A/B testing",
      "SQL",
      "roadmap",
      "stakeholder management",
    ]);
    assert.equal(coverage.total, 4);
    assert.deepEqual(coverage.found, ["A/B testing", "SQL"]);
    assert.deepEqual(coverage.missing, ["roadmap", "stakeholder management"]);
    assert.equal(coverage.ratio, 0.5);
  });

  it("accepts the P1 keyword object shapes", () => {
    assert.deepEqual(
      toTermList([
        { term: "SQL", target_source_id: "R002" },
        { text: "A/B testing" },
        "Kubernetes, Terraform",
      ]),
      ["SQL", "A/B testing", "Kubernetes", "Terraform"],
    );
  });

  it("deduplicates case-insensitively", () => {
    assert.deepEqual(uniqueTerms(["SQL", "sql", "Sql", "Python"]), ["SQL", "Python"]);
    assert.equal(normalizeKeywords("A/B  Testing!"), "a/b testing");
  });

  it("returns zero coverage for no terms", () => {
    const coverage = keywordCoverage(units, []);
    assert.equal(coverage.total, 0);
    assert.equal(coverage.ratio, 0);
  });
});
