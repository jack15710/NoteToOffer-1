import type {
  CandidateQuestion,
  Finding,
  KeywordPlan,
  ReviewData,
  RevisionOperation,
  ScoreDimension,
  Scorecard,
  Unit,
} from "./types";
import { toTermList } from "./keywords";

export function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

export function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

export function asString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

export function asNumber(value: unknown): number | null {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : null;
  }
  return null;
}

/**
 * The live /api/resume/reviews/{id} response is flat (review fields + P1 output
 * fields at the top level). The contract also documents a nested `output`.
 * Normalize both so the UI does not depend on one deployment shape.
 */
export function getOutput(review: ReviewData | null | undefined): ReviewData {
  if (!review) return {} as ReviewData;
  if (review.output && typeof review.output === "object") {
    return { ...review, ...review.output };
  }
  return review;
}

export function getOperations(review: ReviewData | null | undefined): RevisionOperation[] {
  const output = getOutput(review);
  const raw = asArray(output.revision_operations);
  const seen = new Set<string>();
  const operations: RevisionOperation[] = [];
  for (const item of raw) {
    const record = asRecord(item);
    if (!record) continue;
    const revisionId = asString(record.revision_id) || asString(record.id);
    const target = asString(record.target_source_id) || asString(record.target_unit_id);
    if (!revisionId || !target || seen.has(revisionId)) continue;
    seen.add(revisionId);
    const placeholderTokens = asArray(record.placeholder_tokens)
      .map((token) => {
        if (typeof token === "string") return { token };
        const tokenRecord = asRecord(token);
        if (!tokenRecord) return null;
        const value = asString(tokenRecord.token);
        return value ? { token: value, question_id: asString(tokenRecord.question_id) || undefined } : null;
      })
      .filter((token): token is { token: string; question_id?: string } => Boolean(token));

    operations.push({
      ...(record as unknown as RevisionOperation),
      revision_id: revisionId,
      target_source_id: target,
      operation: asString(record.operation) || "replace",
      replacement_text:
        typeof record.replacement_text === "string"
          ? record.replacement_text
          : record.replacement_text === null
            ? null
            : undefined,
      placeholder_tokens: placeholderTokens,
      finding_ids: asArray(record.finding_ids).map(asString).filter(Boolean),
      depends_on_revision_ids: asArray(record.depends_on_revision_ids).map(asString).filter(Boolean),
      priority: asString(record.priority) || "P3",
      application_order: asNumber(record.application_order) ?? 999,
      hidden: Boolean(record.hidden),
      target_mismatch: Boolean(record.target_mismatch),
    });
  }
  return operations.sort((a, b) => (a.application_order || 999) - (b.application_order || 999));
}

export function getVisibleOperations(review: ReviewData | null | undefined): RevisionOperation[] {
  return getOperations(review).filter(
    (operation) => !operation.hidden && !operation.target_mismatch && Boolean(operation.target_source_id),
  );
}

export function getBlockedOperations(review: ReviewData | null | undefined): RevisionOperation[] {
  return getOperations(review).filter((operation) => operation.hidden || operation.target_mismatch);
}

export function getScorecard(review: ReviewData | null | undefined): Scorecard {
  const output = getOutput(review);
  const raw = asRecord(output.scorecard);
  if (!raw) return {};
  const dimensions = asArray(raw.dimensions).flatMap<ScoreDimension>((item) => {
    const record = asRecord(item);
    if (!record) return [];
    const dimensionId = asString(record.dimension_id) || asString(record.id);
    if (!dimensionId) return [];
    return [
      {
        dimension_id: dimensionId,
        original_score: asNumber(record.original_score) ?? undefined,
        projected_score: asNumber(record.projected_score) ?? undefined,
        conditional_projected_score: asNumber(record.conditional_projected_score) ?? undefined,
      },
    ];
  });

  const primary = asArray(raw.primary_projection_revision_ids).map(asString).filter(Boolean);
  return {
    ...(raw as Scorecard),
    dimensions,
    original_overall: asNumber(raw.original_overall) ?? undefined,
    projected_overall: asNumber(raw.projected_overall) ?? undefined,
    conditional_overall: asNumber(raw.conditional_overall) ?? undefined,
    overall_delta: asNumber(raw.overall_delta) ?? undefined,
    assessed_weight_percent: asNumber(raw.assessed_weight_percent) ?? undefined,
    primary_projection_revision_ids: primary,
  };
}

const DIMENSION_WEIGHTS: Record<string, number> = {
  JOB_ALIGNMENT: 30,
  EVIDENCE_AND_CREDIBILITY: 25,
  ACHIEVEMENT_AND_BUSINESS_IMPACT: 20,
  SCREENING_READINESS: 15,
  CLARITY_AND_POSITIONING: 10,
};

const DIMENSION_LABELS: Record<string, string> = {
  JOB_ALIGNMENT: "Job alignment",
  EVIDENCE_AND_CREDIBILITY: "Evidence & credibility",
  ACHIEVEMENT_AND_BUSINESS_IMPACT: "Achievement & impact",
  SCREENING_READINESS: "Screening readiness",
  CLARITY_AND_POSITIONING: "Clarity & positioning",
};

export function dimensionLabel(id: string): string {
  return DIMENSION_LABELS[id] || id.replaceAll("_", " ").toLowerCase().replace(/^\w/, (c) => c.toUpperCase());
}

export function dimensionWeight(id: string): number {
  return DIMENSION_WEIGHTS[id] ?? 0;
}

function weightedScore(
  dimensions: ScoreDimension[],
  field: "original_score" | "projected_score" | "conditional_projected_score",
): number | null {
  let sum = 0;
  let weight = 0;
  for (const dimension of dimensions) {
    const value = dimension[field];
    if (typeof value !== "number" || !Number.isFinite(value)) continue;
    const w = dimensionWeight(dimension.dimension_id) || 1;
    sum += value * w;
    weight += w;
  }
  if (!weight) return null;
  return Math.round((sum / weight) * 10) / 10;
}

export interface ReviewScores {
  original: number | null;
  projected: number | null;
  conditional: number | null;
  delta: number | null;
  dimensions: ScoreDimension[];
}

export function getScores(review: ReviewData | null | undefined): ReviewScores {
  const scorecard = getScorecard(review);
  const dimensions = scorecard.dimensions || [];
  const original =
    scorecard.original_overall ?? weightedScore(dimensions, "original_score") ?? null;
  const projected =
    scorecard.projected_overall ?? weightedScore(dimensions, "projected_score") ?? null;
  const conditional =
    scorecard.conditional_overall ?? weightedScore(dimensions, "conditional_projected_score") ?? null;
  const delta =
    scorecard.overall_delta ??
    (original !== null && projected !== null ? Math.round((projected - original) * 10) / 10 : null);
  return { original, projected, conditional, delta, dimensions };
}

export function getFindings(review: ReviewData | null | undefined): Finding[] {
  const output = getOutput(review);
  return asArray(output.findings)
    .map((item) => asRecord(item))
    .filter((item): item is Record<string, unknown> => Boolean(item))
    .map((item) => item as unknown as Finding);
}

export function getQuestions(review: ReviewData | null | undefined): CandidateQuestion[] {
  const output = getOutput(review);
  const list = asArray(output.questions).length
    ? asArray(output.questions)
    : asArray(output.candidate_questions);
  return list
    .map((item) => asRecord(item))
    .filter((item): item is Record<string, unknown> => Boolean(item))
    .map((item) => item as unknown as CandidateQuestion);
}

export function getKeywordPlan(review: ReviewData | null | undefined): KeywordPlan {
  const output = getOutput(review);
  const record = asRecord(output.keyword_plan);
  return (record as KeywordPlan) || {};
}

export function getKeywordTerms(review: ReviewData | null | undefined): string[] {
  const plan = getKeywordPlan(review);
  const terms = toTermList(plan.terms_to_add_or_strengthen);
  if (terms.length) return terms;
  return getNoEvidenceTerms(review);
}

export function getNoEvidenceTerms(review: ReviewData | null | undefined): string[] {
  const output = getOutput(review);
  return toTermList(output.no_evidence_terms);
}

export function getOperationPlaceholders(operation: RevisionOperation): string[] {
  const tokens = (operation.placeholder_tokens || [])
    .map((token) => (typeof token === "string" ? token : token.token))
    .filter(Boolean);
  return Array.from(new Set(tokens));
}

export function operationStatusLabel(operation: RevisionOperation): string {
  switch (operation.application_status) {
    case "ready_to_apply":
      return "Ready to apply";
    case "requires_confirmation":
      return "Needs your confirmation";
    case "blocked_pending_information":
      return "Blocked — missing facts";
    default:
      return "Suggestion";
  }
}

export function operationCategoryLabel(operation: RevisionOperation): string {
  const category = operation.category || "edit";
  return category.replaceAll("_", " ");
}

export function operationReason(operation: RevisionOperation): string {
  return operation.reason || operation.target_text_head || "Improve this block.";
}

export interface ApplyResult {
  units: Unit[];
  summary: string;
}

/**
 * Apply one P1 operation to the local unit list. The backend owns the truth;
 * this is the editor's optimistic projection used for local preview + export.
 */
export function applyOperation(units: Unit[], operation: RevisionOperation): ApplyResult {
  const index = units.findIndex((unit) => unit.id === operation.target_source_id);
  if (index < 0) {
    throw new Error("This suggestion points to a block that is no longer in the resume.");
  }
  const target = units[index];
  const replacement = operation.replacement_text ?? "";
  const next = units.map((unit) => ({ ...unit }));

  switch (operation.operation) {
    case "replace": {
      if (!operation.replacement_text) {
        throw new Error("This suggestion has no replacement text yet.");
      }
      next[index] = { ...target, text: replacement };
      return { units: next, summary: "Replaced block" };
    }
    case "insert_before":
    case "insert_after": {
      if (!replacement.trim()) {
        throw new Error("This suggestion has no text to insert yet.");
      }
      const localId = `local_${operation.revision_id}`;
      if (next.some((unit) => unit.id === localId)) {
        throw new Error("This suggestion has already been applied.");
      }
      const inserted: Unit = {
        id: localId,
        kind: target.kind,
        section: target.section,
        text: replacement,
      };
      const insertAt = operation.operation === "insert_before" ? index : index + 1;
      next.splice(insertAt, 0, inserted);
      return {
        units: next,
        summary: operation.operation === "insert_before" ? "Inserted block before target" : "Inserted block after target",
      };
    }
    case "delete": {
      next.splice(index, 1);
      return { units: next, summary: "Removed block" };
    }
    case "move": {
      const destination = operation.destination_source_id;
      if (!destination) throw new Error("This move is missing its destination.");
      if (destination === target.id) throw new Error("A block cannot be moved before itself.");
      const destinationIndex = next.findIndex((unit) => unit.id === destination);
      if (destinationIndex < 0) throw new Error("The move destination is no longer in the resume.");
      const [removed] = next.splice(index, 1);
      const adjustedDestination = index < destinationIndex ? destinationIndex - 1 : destinationIndex;
      next.splice(adjustedDestination, 0, removed);
      return { units: next, summary: "Moved block" };
    }
    default:
      throw new Error(`Unsupported suggestion type: ${operation.operation}`);
  }
}

export function updateUnitText(units: Unit[], id: string, text: string): Unit[] {
  return units.map((unit) => (unit.id === id ? { ...unit, text } : unit));
}

export function unitsToText(units: Unit[]): string {
  return units.map((unit) => unit.text).join("\n");
}

export function getReviewError(review: ReviewData | null | undefined): string {
  if (!review) return "";
  return review.error || review.error_detail || "";
}

export function isReviewFailed(review: ReviewData | null | undefined): boolean {
  return review?.status === "failed";
}

export function isReviewDone(review: ReviewData | null | undefined): boolean {
  return review?.status === "done";
}

export function getPriorityRank(priority?: string): number {
  if (priority === "P1") return 1;
  if (priority === "P2") return 2;
  return 3;
}

export function getPrimaryOperationIds(review: ReviewData | null | undefined): string[] {
  return getScorecard(review).primary_projection_revision_ids || [];
}

const EXPERT_LABELS: Record<string, string> = {
  AI_SCREENING_EXPERT: "AI screening",
  HR_EXPERT: "HR",
  INITIAL_INTERVIEWER: "Interviewer",
  HIRING_MANAGER: "Hiring manager",
  COMPANY_EXECUTIVE: "Executive",
};

export function expertLabel(id: string): string {
  return EXPERT_LABELS[id] || id.replaceAll("_", " ").toLowerCase().replace(/^\w/, (c) => c.toUpperCase());
}

export function recommendationLabel(value: unknown): string {
  switch (value) {
    case "advance":
      return "Advance";
    case "advance_with_reservations":
      return "Advance with reservations";
    case "hold":
      return "Hold";
    case "do_not_advance":
      return "Do not advance";
    default:
      return typeof value === "string" ? value.replaceAll("_", " ") : "Panel summary";
  }
}

export function priorityTone(priority?: string): "danger" | "warning" | "neutral" {
  if (priority === "P1") return "danger";
  if (priority === "P2") return "warning";
  return "neutral";
}

export function findingText(finding: Finding): string {
  return (
    finding.explanation ||
    finding.statement ||
    finding.observation ||
    finding.summary ||
    finding.description ||
    ""
  );
}

export function questionText(question: CandidateQuestion): string {
  return question.question || question.text || "Question";
}
