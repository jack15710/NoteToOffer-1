import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  applyOperation,
  getOperations,
  getOutput,
  getScores,
  getVisibleOperations,
  unitsToText,
  updateUnitText,
} from "../lib/review";
import type { ReviewData, RevisionOperation, Unit } from "../lib/types";

const units: Unit[] = [
  { id: "R001", kind: "bullet", section: "experience", text: "- Built a service" },
  { id: "R002", kind: "bullet", section: "experience", text: "- Led a team" },
  { id: "R003", kind: "bullet", section: "experience", text: "- Old claim" },
];

function op(overrides: Partial<RevisionOperation>): RevisionOperation {
  return {
    revision_id: "E001",
    operation: "replace",
    target_source_id: "R001",
    replacement_text: "- Built a payments service",
    ...overrides,
  };
}

describe("review normalization", () => {
  it("normalizes both flat and nested review shapes", () => {
    const flat = {
      review_id: "rv1",
      status: "done",
      kind: "full",
      revision_operations: [
        { revision_id: "E001", target_source_id: "R001", operation: "replace" },
      ],
    } as unknown as ReviewData;
    const nested = {
      review_id: "rv2",
      status: "done",
      kind: "full",
      output: {
        revision_operations: [
          { revision_id: "E002", target_source_id: "R002", operation: "replace" },
        ],
      },
    } as unknown as ReviewData;

    assert.equal(getOperations(flat).length, 1);
    assert.equal(getOperations(nested).length, 1);
    assert.equal(getOperations(nested)[0].revision_id, "E002");
    assert.equal(getOutput(nested).revision_operations?.length, 1);
  });

  it("filters hidden and mismatched operations", () => {
    const review = {
      review_id: "rv",
      status: "done",
      kind: "full",
      revision_operations: [
        { revision_id: "E1", target_source_id: "R1", operation: "replace" },
        { revision_id: "E2", target_source_id: "R2", operation: "replace", hidden: true },
        { revision_id: "E3", target_source_id: "R3", operation: "replace", target_mismatch: true },
      ],
    } as unknown as ReviewData;
    assert.equal(getVisibleOperations(review).length, 1);
  });

  it("computes server score fallback from dimensions", () => {
    const review = {
      review_id: "rv",
      status: "done",
      kind: "full",
      scorecard: {
        dimensions: [
          { dimension_id: "JOB_ALIGNMENT", original_score: 50, projected_score: 70 },
          { dimension_id: "EVIDENCE_AND_CREDIBILITY", original_score: 60, projected_score: 80 },
          { dimension_id: "ACHIEVEMENT_AND_BUSINESS_IMPACT", original_score: 70, projected_score: 90 },
          { dimension_id: "SCREENING_READINESS", original_score: 60, projected_score: 80 },
          { dimension_id: "CLARITY_AND_POSITIONING", original_score: 50, projected_score: 70 },
        ],
      },
    } as unknown as ReviewData;
    const scores = getScores(review);
    assert.equal(scores.original, 58);
    assert.equal(scores.projected, 78);
    assert.equal(scores.delta, 20);
  });
});

describe("applying revision operations", () => {
  it("replaces the target block only", () => {
    const result = applyOperation(units, op({}));
    assert.equal(result.units[0].text, "- Built a payments service");
    assert.equal(result.units[1].text, "- Led a team");
  });

  it("inserts before and after with a stable local id", () => {
    const before = applyOperation(
      units,
      op({ revision_id: "E002", operation: "insert_before", replacement_text: "- New heading" }),
    );
    assert.equal(before.units[0].id, "local_E002");
    assert.equal(before.units[0].text, "- New heading");
    assert.equal(before.units[1].id, "R001");

    const after = applyOperation(
      units,
      op({ revision_id: "E003", operation: "insert_after", replacement_text: "- New bullet" }),
    );
    assert.equal(after.units[1].id, "local_E003");
    assert.equal(after.units[1].kind, "bullet");
  });

  it("deletes and moves blocks", () => {
    const deleted = applyOperation(units, op({ operation: "delete", replacement_text: null }));
    assert.deepEqual(
      deleted.units.map((unit) => unit.id),
      ["R002", "R003"],
    );
    const moved = applyOperation(units, op({ operation: "move", destination_source_id: "R003" }));
    assert.deepEqual(
      moved.units.map((unit) => unit.id),
      ["R002", "R001", "R003"],
    );
  });

  it("rejects operations without a target or replacement", () => {
    assert.throws(() => applyOperation(units, op({ target_source_id: "missing" })));
    assert.throws(() => applyOperation(units, op({ replacement_text: null })));
    assert.throws(() =>
      applyOperation(units, op({ operation: "delete", target_source_id: "missing" })),
    );
  });

  it("updates block text and serializes to text", () => {
    const updated = updateUnitText(units, "R002", "- Led a team of four");
    assert.equal(updated[1].text, "- Led a team of four");
    assert.ok(unitsToText(updated).includes("Led a team of four"));
  });
});
