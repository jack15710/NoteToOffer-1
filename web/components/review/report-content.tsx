"use client";

import Link from "next/link";
import type { ReviewData } from "@/lib/types";
import {
  asArray,
  asRecord,
  asString,
  dimensionLabel,
  expertLabel,
  findingText,
  getFindings,
  getKeywordPlan,
  getOutput,
  getQuestions,
  getScores,
  getVisibleOperations,
  priorityTone,
  questionText,
  recommendationLabel,
} from "@/lib/review";
import { toTermList } from "@/lib/keywords";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/components/i18n/i18n-provider";
import { ScoreRing, scoreTone } from "@/components/score-ring";
import { ButtonLink } from "@/components/ui/button";
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle,
  Info,
  Layers,
  Quote,
  Shield,
  Sparkles,
  Target,
} from "@/components/icons";

interface KeywordDetail {
  term: string;
  targetSourceId?: string;
  requiresConfirmation: boolean;
}

function keywordDetails(review: ReviewData): { add: KeywordDetail[]; avoid: string[] } {
  const plan = getKeywordPlan(review);
  const add = asArray(plan.terms_to_add_or_strengthen)
    .map((item) => {
      if (typeof item === "string") return { term: item, requiresConfirmation: false };
      const record = asRecord(item);
      if (!record) return null;
      const term =
        asString(record.term) ||
        asString(record.text) ||
        asString(record.keyword) ||
        asString(record.canonical_term);
      if (!term) return null;
      return {
        term,
        targetSourceId: asString(record.target_source_id) || undefined,
        requiresConfirmation: Boolean(record.requires_candidate_confirmation),
      } satisfies KeywordDetail;
    })
    .filter((item): item is KeywordDetail => Boolean(item));
  const avoid = toTermList(plan.terms_not_to_claim_without_evidence);
  return { add, avoid };
}

function PriorityBadge({ priority }: { priority?: string }) {
  const tone = priorityTone(priority);
  const classes =
    tone === "danger"
      ? "bg-danger-soft text-danger"
      : tone === "warning"
        ? "bg-warning-soft text-warning"
        : "bg-paper-sunk text-ink-mid";
  return (
    <span className={`rounded-full px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${classes}`}>
      {priority || "P3"}
    </span>
  );
}

function DimensionBar({ label, original, projected }: { label: string; original?: number | null; projected?: number | null }) {
  const hasOriginal = typeof original === "number";
  const hasProjected = typeof projected === "number";
  return (
    <div>
      <div className="flex items-center justify-between gap-3 text-xs">
        <span className="font-medium text-ink">{label}</span>
        <span className="font-mono text-[11px] text-ink-low">
          {hasOriginal ? Math.round(original) : "—"}
          {hasProjected ? (
            <>
              {" → "}
              <span className="text-success">{Math.round(projected)}</span>
            </>
          ) : null}
        </span>
      </div>
      <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-paper-deep">
        {hasOriginal ? (
          <div className="h-full rounded-full bg-accent/40" style={{ width: `${Math.max(0, Math.min(100, original))}%` }} />
        ) : null}
      </div>
      {hasProjected ? (
        <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-paper-deep">
          <div className="h-full rounded-full bg-success/70" style={{ width: `${Math.max(0, Math.min(100, projected))}%` }} />
        </div>
      ) : null}
    </div>
  );
}

export function ReportContent({
  review,
  kind,
  demo = false,
}: {
  review: ReviewData;
  kind: string;
  demo?: boolean;
}) {
  const { t } = useI18n();
  const output = getOutput(review);
  const scores = getScores(review);
  const findings = getFindings(review).sort((a, b) => {
    const rank = (priority?: string) => (priority === "P1" ? 1 : priority === "P2" ? 2 : 3);
    return rank(a.priority) - rank(b.priority);
  });
  const questions = getQuestions(review);
  const keywords = keywordDetails(review);
  const operations = getVisibleOperations(review);
  const synthesis = asRecord(output.synthesis);
  const recommendation = recommendationLabel(synthesis?.overall_recommendation);
  const rationale = asString(synthesis?.recommendation_rationale);
  const agreement = asString(synthesis?.agreement_summary);
  const limitations = asArray(output.limitations).map(asString).filter(Boolean);
  const isAlign = kind === "align";
  const tone = scoreTone(scores.original);

  return (
    <div className="mx-auto max-w-6xl space-y-6">
      {demo ? (
        <div className="rounded-tile border border-info/20 bg-info-soft px-4 py-2.5 text-xs text-info">
          {t("Demo data. This report is a local fixture, not a real review.")}
        </div>
      ) : null}

      <div className="flex flex-col gap-4 lg:flex-row lg:items-end lg:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <p className="eyebrow">{isAlign ? t("Quick alignment report") : t("Full review report")}</p>
            <span className="chip">{review.review_id}</span>
            {review.status === "done" ? (
              <span className="inline-flex items-center gap-1 rounded-full bg-success-soft px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-success">
                <Check size={11} /> {t("Done")}
              </span>
            ) : null}
          </div>
          <h1 className="display mt-2 text-3xl font-semibold leading-tight text-ink sm:text-4xl">
            {review.target_role || t("Resume review")}
          </h1>
          <p className="mt-1.5 text-sm text-ink-mid">
            {review.company_name ? `${review.company_name} · ` : ""}
            {formatDateTime(review.completed_at || review.created_at)}
            {review.report_language === "zh" ? ` · ${t("Chinese report")}` : ""}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <ButtonLink href="/app" variant="secondary">
            {t("New review")}
          </ButtonLink>
          {!isAlign ? (
            <ButtonLink
              href={`/review?id=${encodeURIComponent(review.review_id)}`}
              variant="primary"
              iconRight={<ArrowRight size={16} />}
            >
              {t("Open the editor")}
            </ButtonLink>
          ) : (
            <ButtonLink href="/app" variant="primary" iconRight={<ArrowRight size={16} />}>
              {t("Run a full review")}
            </ButtonLink>
          )}
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-[1.05fr_0.95fr]">
        <div className="card-surface p-5 sm:p-6">
          <div className="flex flex-wrap items-center gap-6">
            <ScoreRing score={scores.original} size={132} showBand />
            <div className="min-w-0 flex-1">
              <p className="text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">
                {t("Original score")}
              </p>
              <p className={`mt-1 text-sm font-semibold ${tone.text}`}>{t(tone.band)}</p>
              <p className="mt-1 text-sm leading-6 text-ink-mid">{t(tone.description)}</p>
              {scores.projected !== null ? (
                <div className="mt-3 inline-flex items-center gap-2 rounded-full border border-success/20 bg-success-soft px-3 py-1.5 text-xs text-success">
                  <Sparkles size={13} />
                  {t("Projected after suggested edits:")} <strong>{Math.round(scores.projected)}</strong>
                  {scores.delta !== null && scores.delta > 0 ? <span>(+{scores.delta})</span> : null}
                </div>
              ) : null}
              {scores.conditional !== null && scores.conditional !== scores.projected ? (
                <p className="mt-2 text-[11px] leading-5 text-ink-low">
                  {t(
                    "If the unconfirmed facts cannot be verified, the conditional projection is {0}.",
                    Math.round(scores.conditional),
                  )}
                </p>
              ) : null}
            </div>
          </div>
          <p className="mt-4 border-t border-line pt-3 text-[11px] leading-5 text-ink-low">
            {t(
              "The projected score comes from the server's scorecard after the suggested edits. It is an estimate, not a promise of an interview.",
            )}
          </p>
        </div>

        <div className="card-surface p-5 sm:p-6">
          <p className="flex items-center gap-2 text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">
            <Sparkles size={14} className="text-accent" />
            {t("Panel recommendation")}
          </p>
          <p className="display mt-3 text-2xl font-semibold text-ink">{t(recommendation)}</p>
          {rationale ? <p className="mt-2 text-sm leading-6 text-ink-mid">{rationale}</p> : null}
          {agreement ? (
            <p className="mt-3 rounded-tile border border-line bg-paper px-3 py-2.5 text-xs leading-5 text-ink-mid">
              <strong className="font-semibold text-ink">{t("Agreement:")}</strong> {agreement}
            </p>
          ) : null}
          <div className="mt-4 flex flex-wrap gap-2">
            <span className="chip">
              <Layers size={12} /> {t("{0} findings", findings.length)}
            </span>
            <span className="chip">
              <Target size={12} /> {t("{0} suggested edits", operations.length)}
            </span>
            {questions.length ? <span className="chip">{t("{0} open questions", questions.length)}</span> : null}
          </div>
        </div>
      </div>

      {scores.dimensions.length ? (
        <div className="card-surface p-5 sm:p-6">
          <div className="flex items-center justify-between gap-3">
            <h2 className="text-sm font-semibold text-ink">{t("Scorecard")}</h2>
            <span className="text-[11px] text-ink-low">{t("Original (coral) vs projected (green)")}</span>
          </div>
          <div className="mt-4 grid gap-4 sm:grid-cols-2">
            {scores.dimensions.map((dimension) => (
              <DimensionBar
                key={dimension.dimension_id}
                label={t(dimensionLabel(dimension.dimension_id))}
                original={dimension.original_score}
                projected={dimension.projected_score}
              />
            ))}
          </div>
        </div>
      ) : null}

      <div className="grid gap-4 lg:grid-cols-[1.3fr_0.7fr]">
        <div className="space-y-4">
          <div className="card-surface p-5 sm:p-6">
            <div className="flex items-center justify-between gap-3">
              <h2 className="text-sm font-semibold text-ink">{t("What the panel found")}</h2>
              <span className="text-[11px] text-ink-low">{t("Ordered by priority")}</span>
            </div>
            {findings.length ? (
              <ul className="mt-4 space-y-3">
                {findings.map((finding, index) => (
                  <li key={finding.finding_id || index} className="rounded-card border border-line bg-paper p-4">
                    <div className="flex flex-wrap items-center gap-2">
                      <PriorityBadge priority={finding.priority} />
                      {finding.finding_id ? (
                        <span className="font-mono text-[10px] text-ink-faint">{finding.finding_id}</span>
                      ) : null}
                      {finding.evidence_status ? (
                        <span className="text-[10px] uppercase tracking-wide text-ink-faint">
                          {finding.evidence_status.replaceAll("_", " ")}
                        </span>
                      ) : null}
                    </div>
                    <h3 className="mt-2 text-[15px] font-semibold text-ink">
                      {finding.title || t("Finding")}
                    </h3>
                    {findingText(finding) ? (
                      <p className="mt-1.5 text-[13px] leading-6 text-ink-mid">{findingText(finding)}</p>
                    ) : null}
                    {finding.practical_impact ? (
                      <p className="mt-2 rounded-tile bg-white px-3 py-2 text-xs leading-5 text-ink-mid">
                        <strong className="font-semibold text-ink">{t("Why it matters:")}</strong>{" "}
                        {finding.practical_impact}
                      </p>
                    ) : null}
                    {finding.recommendation ? (
                      <p className="mt-2 text-xs leading-5 text-accent-ink">
                        <strong className="font-semibold">{t("Suggested action:")}</strong> {finding.recommendation}
                      </p>
                    ) : null}
                    {finding.expert_ids?.length ? (
                      <div className="mt-2 flex flex-wrap gap-1.5">
                        {finding.expert_ids.map((expert) => (
                          <span key={expert} className="rounded-full border border-line bg-white px-2 py-0.5 text-[10px] text-ink-low">
                            {t(expertLabel(expert))}
                          </span>
                        ))}
                      </div>
                    ) : null}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="mt-3 text-sm leading-6 text-ink-mid">
                {t(
                  "The panel did not return any consolidated findings. That usually means the resume was too short or the input could not be assessed.",
                )}
              </p>
            )}
          </div>

          {questions.length ? (
            <div className="card-surface p-5 sm:p-6">
              <h2 className="text-sm font-semibold text-ink">{t("Questions only you can answer")}</h2>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t(
                  "These facts are not in the resume yet. The editor uses [CONFIRM] placeholders for the same gaps.",
                )}
              </p>
              <ul className="mt-4 space-y-3">
                {questions.map((question, index) => (
                  <li key={question.question_id || index} className="rounded-card border border-warning/15 bg-warning-soft/50 p-4">
                    <div className="flex flex-wrap items-center gap-2">
                      <PriorityBadge priority={question.priority} />
                      {question.question_id ? (
                        <span className="font-mono text-[10px] text-ink-faint">{question.question_id}</span>
                      ) : null}
                    </div>
                    <p className="mt-1.5 text-[13px] font-semibold leading-6 text-ink">
                      {questionText(question)}
                    </p>
                    {question.why_it_matters ? (
                      <p className="mt-1 text-xs leading-5 text-ink-mid">{question.why_it_matters}</p>
                    ) : null}
                    {question.suggested_answer ? (
                      <p className="mt-2 rounded-tile bg-white px-3 py-2 text-xs leading-5 text-ink-mid">
                        <span className="font-semibold text-ink">{t("Draft answer (edit before using):")}</span>{" "}
                        {question.suggested_answer}
                      </p>
                    ) : null}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>

        <div className="space-y-4">
          {keywords.add.length || keywords.avoid.length ? (
            <div className="card-surface p-5">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Target size={15} className="text-accent" />
                {t("Keyword plan")}
              </h2>
              {keywords.add.length ? (
                <div className="mt-3">
                  <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                    {t("Add or strengthen where supported")}
                  </p>
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {keywords.add.map((keyword) => (
                      <span
                        key={keyword.term}
                        className="inline-flex items-center gap-1 rounded-full border border-success/20 bg-success-soft px-2.5 py-1 text-[11px] text-success"
                        title={keyword.requiresConfirmation ? t("Only claim this if the evidence is real") : t("Evidence already supports this term")}
                      >
                        <Check size={11} />
                        {keyword.term}
                        {keyword.requiresConfirmation ? (
                          <span className="rounded-full bg-white/60 px-1 text-[9px] uppercase">{t("confirm")}</span>
                        ) : null}
                      </span>
                    ))}
                  </div>
                </div>
              ) : null}
              {keywords.avoid.length ? (
                <div className="mt-4">
                  <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                    {t("Do not claim without evidence")}
                  </p>
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {keywords.avoid.map((term) => (
                      <span key={term} className="inline-flex items-center gap-1 rounded-full border border-warning/20 bg-warning-soft px-2.5 py-1 text-[11px] text-warning">
                        <Shield size={11} />
                        {term}
                      </span>
                    ))}
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}

          {operations.length ? (
            <div className="card-surface p-5">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Sparkles size={15} className="text-accent" />
                {t("Edits awaiting you")}
              </h2>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t(
                  "{0} suggestions are ready in the editor. Blocked or unconfirmed facts stay as placeholders until you answer them.",
                  operations.length,
                )}
              </p>
              <ButtonLink
                href={`/review?id=${encodeURIComponent(review.review_id)}`}
                variant="secondary"
                fullWidth
                className="mt-3"
                iconRight={<ArrowRight size={15} />}
              >
                {t("Open the editor")}
              </ButtonLink>
            </div>
          ) : null}

          {limitations.length ? (
            <div className="card-surface p-5">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Info size={15} className="text-accent" />
                {t("Limitations")}
              </h2>
              <ul className="mt-3 space-y-2">
                {limitations.map((limitation) => (
                  <li key={limitation} className="flex gap-2 text-xs leading-5 text-ink-mid">
                    <span className="mt-1.5 h-1 w-1 shrink-0 rounded-full bg-ink-faint" />
                    {limitation}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          <div className="rounded-card border border-line bg-paper p-5">
            <p className="flex items-center gap-2 text-sm font-semibold text-ink">
              <CheckCircle size={15} className="text-success" />
              {t("What happens next")}
            </p>
            <p className="mt-1.5 text-xs leading-5 text-ink-mid">
              {t(
                "Open the editor to apply suggestions, confirm missing facts, and preview the result. Export stays locked until every [CONFIRM] placeholder is resolved.",
              )}
            </p>
            {!isAlign ? (
              <ButtonLink
                href={`/review?id=${encodeURIComponent(review.review_id)}`}
                variant="primary"
                fullWidth
                className="mt-3"
                iconRight={<ArrowRight size={15} />}
              >
                {t("Open the three-pane editor")}
              </ButtonLink>
            ) : (
              <ButtonLink href="/app" variant="primary" fullWidth className="mt-3">
                {t("Start a full review")}
              </ButtonLink>
            )}
            <p className="mt-2 text-center text-[11px] text-ink-low">
              {t("Questions?")}{" "}
              <Link href="mailto:support@notetooffer.com" className="font-medium text-accent hover:underline">
                support@notetooffer.com
              </Link>
            </p>
          </div>
        </div>
      </div>
    </div>
  );
}
