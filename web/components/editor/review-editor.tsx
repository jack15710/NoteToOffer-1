"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useReview } from "@/lib/use-review";
import type { ReviewData, RevisionOperation, Unit } from "@/lib/types";
import {
  applyOperation,
  dimensionLabel,
  getBlockedOperations,
  getKeywordTerms,
  getOperations,
  getScores,
  getScorecard,
  getVisibleOperations,
  isReviewDone,
  operationCategoryLabel,
  operationStatusLabel,
  updateUnitText,
} from "@/lib/review";
import {
  applyPlaceholderValue,
  extractPlaceholders,
  findPlaceholderTokens,
  type Placeholder,
} from "@/lib/placeholders";
import { keywordCoverage, type KeywordCoverage } from "@/lib/keywords";
import { cn } from "@/lib/cn";
import { formatDateTime } from "@/lib/format";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/components/i18n/i18n-provider";
import {
  ApiError,
  exportRewrite,
  fetchGenerateQuota,
  generateRewrite,
  getRewrite,
  submitReview,
} from "@/lib/api";
import { Button, ButtonLink } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { Spinner } from "@/components/ui/spinner";
import { ScoreRing, scoreTone } from "@/components/score-ring";
import { ReviewProgress } from "@/components/review/review-progress";
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  Check,
  CheckCircle,
  ChevronLeft,
  Download,
  Info,
  Layers,
  Lock,
  Redo,
  Sparkles,
  Target,
  Trash,
  Undo,
  X,
} from "@/components/icons";

const EDITOR_VERSION = 1;

interface SavedEditor {
  v: number;
  units: Unit[];
  applied: string[];
  rejected: string[];
  answers?: Record<string, string>;
  savedAt: string;
}

interface Snapshot {
  units: Unit[];
  applied: string[];
  rejected: string[];
  label: string;
  at: string;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max);
}

function loadLayout(): { left: number; right: number } {
  if (typeof window === "undefined") return { left: 330, right: 350 };
  try {
    const raw = window.localStorage.getItem("nto.editor.layout.v1");
    if (!raw) return { left: 330, right: 350 };
    const parsed = JSON.parse(raw) as { left?: number; right?: number };
    return {
      left: clamp(Number(parsed.left) || 330, 260, 460),
      right: clamp(Number(parsed.right) || 350, 280, 500),
    };
  } catch {
    return { left: 330, right: 350 };
  }
}

function storageKey(reviewId: string): string {
  return `nto.editor.${reviewId}.v1`;
}

function cloneUnits(units: Unit[]): Unit[] {
  return units.map((unit) => ({ ...unit }));
}

function loadSaved(reviewId: string, serverUnits: Unit[]): SavedEditor | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(storageKey(reviewId));
    if (!raw) return null;
    const parsed = JSON.parse(raw) as SavedEditor;
    if (parsed?.v !== EDITOR_VERSION || !Array.isArray(parsed.units)) return null;
    const valid = parsed.units.every(
      (unit) =>
        unit &&
        typeof unit.id === "string" &&
        typeof unit.text === "string" &&
        typeof unit.kind === "string",
    );
    if (!valid) return null;
    const serverIds = new Set(serverUnits.map((unit) => unit.id));
    const savedIds = new Set(parsed.units.map((unit) => unit.id));
    // A saved copy must at least contain the server's original blocks, unless
    // the user deleted them. Requiring a shared id keeps stale/corrupt data out.
    if (serverIds.size && ![...serverIds].some((id) => savedIds.has(id))) return null;
    return parsed;
  } catch {
    return null;
  }
}

export function ReviewEditor() {
  const { t } = useI18n();
  const searchParams = useSearchParams();
  const id = searchParams.get("id");
  const { review, units, loading, error, unitsError, unitsLoaded, polling, timedOut, demo, refresh } =
    useReview(id, { withUnits: true, poll: true });

  if (!id) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-warning" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("No review selected")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">{t("Open a review from the workspace.")}</p>
        <ButtonLink href="/app" variant="primary" className="mt-5">
          {t("Go to workspace")}
        </ButtonLink>
      </div>
    );
  }

  if (loading && !review) {
    return (
      <div className="space-y-4">
        <div className="skeleton h-10 w-72" />
        <div className="grid gap-4 lg:grid-cols-[320px_1fr_340px]">
          <div className="skeleton h-[520px]" />
          <div className="skeleton h-[520px]" />
          <div className="skeleton h-[520px]" />
        </div>
      </div>
    );
  }

  if (error) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-danger" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("We couldn't open this review")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">{error}</p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <Button variant="secondary" onClick={refresh}>
            {t("Try again")}
          </Button>
          <ButtonLink href="/app" variant="primary">
            {t("Back to workspace")}
          </ButtonLink>
        </div>
      </div>
    );
  }

  if (!review) return null;

  if (review.status === "failed") {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-danger" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("This review did not finish")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">
          {review.error || t("The review failed before the report was created.")}
        </p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <ButtonLink href="/app" variant="primary">
            {t("Start another review")}
          </ButtonLink>
          <ButtonLink href={`/report?id=${encodeURIComponent(review.review_id)}`} variant="secondary">
            {t("Open report")}
          </ButtonLink>
        </div>
      </div>
    );
  }

  if (!isReviewDone(review)) {
    return (
      <ReviewProgress
        review={review}
        polling={polling}
        timedOut={timedOut}
        onRefresh={refresh}
        id={id}
      />
    );
  }

  if (unitsError) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-warning" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("The editor data is unavailable")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">{unitsError}</p>
        <p className="mt-2 text-xs leading-5 text-ink-low">
          {t(
            "The report is still available. The editor needs the review units endpoint (/api/resume/reviews/<id>/units).",
          )}
        </p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <ButtonLink href={`/report?id=${encodeURIComponent(review.review_id)}`} variant="primary">
            {t("Open the report")}
          </ButtonLink>
          <ButtonLink href="/app" variant="secondary">
            {t("Back to workspace")}
          </ButtonLink>
        </div>
      </div>
    );
  }

  if (!unitsLoaded) {
    return (
      <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
        <Spinner /> {t("Loading resume blocks…")}
      </div>
    );
  }

  if (!units.length) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-warning" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("No resume blocks were returned")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">
          {t("This review has no editable block data. The report is still available.")}
        </p>
        <ButtonLink href={`/report?id=${encodeURIComponent(review.review_id)}`} variant="primary" className="mt-5">
          {t("Open the report")}
        </ButtonLink>
      </div>
    );
  }

  return (
    <EditorWorkspace
      key={review.review_id}
      review={review}
      serverUnits={units}
      demo={demo}
    />
  );
}

function EditorWorkspace({
  review,
  serverUnits,
  demo,
}: {
  review: ReviewData;
  serverUnits: Unit[];
  demo: boolean;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const saved = useMemo(() => loadSaved(review.review_id, serverUnits), [review.review_id, serverUnits]);
  const [units, setUnits] = useState<Unit[]>(() => (saved ? cloneUnits(saved.units) : cloneUnits(serverUnits)));
  const [applied, setApplied] = useState<Set<string>>(() => new Set(saved?.applied || []));
  const [rejected, setRejected] = useState<Set<string>>(() => new Set(saved?.rejected || []));
  const [history, setHistory] = useState<Snapshot[]>([]);
  const [future, setFuture] = useState<Snapshot[]>([]);
  const [selectedOpId, setSelectedOpId] = useState<string | null>(null);
  const [filter, setFilter] = useState<"all" | "ready" | "confirm" | "blocked">("all");
  const [activePane, setActivePane] = useState<"suggestions" | "resume" | "score">("resume");
  const [previewOpen, setPreviewOpen] = useState(false);
  const [paywallOpen, setPaywallOpen] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [answers, setAnswers] = useState<Record<string, string>>(() => saved?.answers || {});
  const [exporting, setExporting] = useState(false);
  const [exportStage, setExportStage] = useState("");
  const [exportError, setExportError] = useState("");
  const initialLayout = useMemo(loadLayout, []);
  const [leftWidth, setLeftWidth] = useState(initialLayout.left);
  const [rightWidth, setRightWidth] = useState(initialLayout.right);
  const [savedAt, setSavedAt] = useState<string>(saved?.savedAt || "");
  const editStartRef = useRef<Snapshot | null>(null);

  const operations = useMemo(() => getVisibleOperations(review), [review]);
  const blockedOperations = useMemo(() => getBlockedOperations(review), [review]);
  const keywordTerms = useMemo(() => getKeywordTerms(review), [review]);
  const coverage = useMemo(() => keywordCoverage(units, keywordTerms), [units, keywordTerms]);
  const placeholders = useMemo(() => extractPlaceholders(units.map((unit) => unit.text)), [units]);
  const placeholderCount = placeholders.reduce((sum, item) => sum + item.count, 0);
  const scores = useMemo(() => getScores(review), [review]);
  const scorecard = useMemo(() => getScorecard(review), [review]);
  const primaryIds = scorecard.primary_projection_revision_ids || [];
  const appliedPrimary = primaryIds.filter((id) => applied.has(id));
  const projectionActive = primaryIds.length > 0 && appliedPrimary.length === primaryIds.length;
  const currentScore = projectionActive
    ? (scores.projected ?? scores.original)
    : scores.original;
  const currentTone = scoreTone(currentScore);
  const canExport = placeholderCount === 0 && units.length > 0;

  const snapshot = useCallback(
    (label: string): Snapshot => ({
      units: cloneUnits(units),
      applied: [...applied],
      rejected: [...rejected],
      label,
      at: new Date().toISOString(),
    }),
    [units, applied, rejected],
  );

  const pushHistory = useCallback(
    (label: string) => {
      const entry = snapshot(label);
      setHistory((current) => [...current.slice(-49), entry]);
      setFuture([]);
    },
    [snapshot],
  );

  const restore = useCallback((entry: Snapshot) => {
    setUnits(cloneUnits(entry.units));
    setApplied(new Set(entry.applied));
    setRejected(new Set(entry.rejected));
  }, []);

  const undo = useCallback(() => {
    setHistory((current) => {
      if (!current.length) return current;
      const previous = current[current.length - 1];
      const currentSnapshot: Snapshot = {
        units: cloneUnits(units),
        applied: [...applied],
        rejected: [...rejected],
        label: t("Redo"),
        at: new Date().toISOString(),
      };
      setFuture((redo) => [currentSnapshot, ...redo].slice(0, 50));
      restore(previous);
      return current.slice(0, -1);
    });
  }, [applied, rejected, restore, t, units]);

  const redo = useCallback(() => {
    setFuture((current) => {
      if (!current.length) return current;
      const next = current[0];
      const currentSnapshot: Snapshot = {
        units: cloneUnits(units),
        applied: [...applied],
        rejected: [...rejected],
        label: t("Undo"),
        at: new Date().toISOString(),
      };
      setHistory((past) => [...past.slice(-49), currentSnapshot]);
      restore(next);
      return current.slice(1);
    });
  }, [applied, rejected, restore, t, units]);

  const persistNow = useCallback(
    (notify = false) => {
      try {
        const payload: SavedEditor = {
          v: EDITOR_VERSION,
          units,
          applied: [...applied],
          rejected: [...rejected],
          answers,
          savedAt: new Date().toISOString(),
        };
        window.localStorage.setItem(storageKey(review.review_id), JSON.stringify(payload));
        setSavedAt(payload.savedAt);
        if (notify) toast(t("Saved locally."), "success");
        return true;
      } catch {
        if (notify) toast(t("Local save failed; edits are still in memory."), "error");
        return false;
      }
    },
    [units, applied, rejected, answers, review.review_id, toast, t],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => persistNow(false), 350);
    return () => window.clearTimeout(timer);
  }, [persistNow]);

  useEffect(() => {
    try {
      window.localStorage.setItem(
        "nto.editor.layout.v1",
        JSON.stringify({ left: leftWidth, right: rightWidth }),
      );
    } catch {
      // ignore
    }
  }, [leftWidth, rightWidth]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const meta = event.metaKey || event.ctrlKey;
      if (!meta) return;
      const target = event.target as HTMLElement | null;
      const editing =
        target?.tagName === "INPUT" ||
        target?.tagName === "TEXTAREA" ||
        Boolean(target?.isContentEditable);
      const key = event.key.toLowerCase();
      if (key === "z") {
        if (editing) return;
        event.preventDefault();
        if (event.shiftKey) redo();
        else undo();
        return;
      }
      if (key === "s") {
        event.preventDefault();
        persistNow(true);
        return;
      }
      if (event.key === "Enter") {
        event.preventDefault();
        if (canExport) setPreviewOpen(true);
        else {
          focusPlaceholder();
          toast(t("Resolve the remaining placeholders before preview."), "info");
        }
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [canExport, focusPlaceholder, persistNow, redo, toast, undo]);

  function applyOne(operation: RevisionOperation) {
    if (applied.has(operation.revision_id)) return;
    try {
      pushHistory(t("Applied {0}", operation.revision_id));
      const result = applyOperation(units, operation);
      setUnits(result.units);
      setApplied((current) => new Set(current).add(operation.revision_id));
      setRejected((current) => {
        const next = new Set(current);
        next.delete(operation.revision_id);
        return next;
      });
      setSelectedOpId(operation.revision_id);
      if (operation.replacement_text && findPlaceholderTokens(operation.replacement_text).length) {
        toast(t("Applied. Fill the [CONFIRM] placeholder to unlock export."), "info");
      } else {
        toast(result.summary, "success");
      }
    } catch (error) {
      toast(error instanceof Error ? error.message : t("That suggestion could not be applied."), "error");
    }
  }

  function rejectOne(operation: RevisionOperation) {
    if (applied.has(operation.revision_id)) {
      toast(t("This suggestion is applied. Undo it first if you want to reject it."), "info");
      return;
    }
    pushHistory(t("Rejected {0}", operation.revision_id));
    setRejected((current) => {
      const next = new Set(current);
      if (next.has(operation.revision_id)) next.delete(operation.revision_id);
      else next.add(operation.revision_id);
      return next;
    });
  }

  function applyAllReady() {
    const ready = operations.filter(
      (operation) =>
        operation.application_status === "ready_to_apply" &&
        !applied.has(operation.revision_id) &&
        !rejected.has(operation.revision_id),
    );
    if (!ready.length) {
      toast(t("No ready suggestions left to apply."), "info");
      return;
    }
    pushHistory(t("Applied all ready suggestions"));
    let nextUnits = units;
    const nextApplied = new Set(applied);
    let failures = 0;
    for (const operation of ready) {
      try {
        nextUnits = applyOperation(nextUnits, operation).units;
        nextApplied.add(operation.revision_id);
      } catch {
        failures += 1;
      }
    }
    setUnits(nextUnits);
    setApplied(nextApplied);
    toast(
      failures
        ? t(
            "Applied {0} suggestions; {1} could not be applied.",
            ready.length - failures,
            failures,
          )
        : t("Applied {0} ready suggestions.", ready.length),
      failures ? "info" : "success",
    );
  }

  function resetAll() {
    pushHistory(t("Reset all edits"));
    setUnits(cloneUnits(serverUnits));
    setApplied(new Set());
    setRejected(new Set());
    setSelectedOpId(null);
    toast(t("Reset to the original review blocks."), "success");
  }

  function selectOperation(operation: RevisionOperation) {
    setSelectedOpId(operation.revision_id);
    if (typeof window !== "undefined" && window.matchMedia("(max-width: 1023px)").matches) {
      setActivePane("resume");
    }
    window.setTimeout(() => {
      document
        .getElementById(`unit-${operation.target_source_id}`)
        ?.scrollIntoView({ behavior: "smooth", block: "center" });
    }, 50);
  }

  function focusPlaceholder() {
    setActivePane("score");
    window.setTimeout(() => {
      document.getElementById("placeholders")?.scrollIntoView({ behavior: "smooth", block: "start" });
    }, 50);
  }

  function startEditing() {
    if (editStartRef.current) return;
    editStartRef.current = {
      units: cloneUnits(units),
      applied: [...applied],
      rejected: [...rejected],
      label: t("Edited a block"),
      at: new Date().toISOString(),
    };
  }

  function finishEditing() {
    const start = editStartRef.current;
    editStartRef.current = null;
    if (!start) return;
    if (JSON.stringify(start.units) === JSON.stringify(units)) return;
    setHistory((current) => [...current.slice(-49), start]);
    setFuture([]);
  }

  function resolvePlaceholder(token: string, value: string) {
    const trimmed = value.trim();
    if (!trimmed) return;
    pushHistory(t("Filled a placeholder"));
    setUnits((current) => applyPlaceholderValue(current, token, trimmed));
    setAnswers((current) => {
      const next = { ...current };
      for (const operation of operations) {
        for (const placeholder of operation.placeholder_tokens || []) {
          const placeholderToken = typeof placeholder === "string" ? placeholder : placeholder.token;
          const questionId = typeof placeholder === "string" ? "" : placeholder.question_id || "";
          if (placeholderToken === token && questionId) next[questionId] = trimmed;
        }
      }
      return next;
    });
    toast(t("Placeholder filled. Keyword coverage updated."), "success");
  }

  async function waitForRewrite(rewriteId: string) {
    const deadline = Date.now() + 5 * 60 * 1000;
    while (Date.now() < deadline) {
      const data = await getRewrite(rewriteId);
      if (data.status === "done") return data;
      if (data.status === "failed") {
        throw new Error(
          data.error ||
            t("The final resume could not be generated. The server refunds the generation credit."),
        );
      }
      setExportStage(
        data.status === "running" ? t("Writing the final resume…") : t("Waiting for the generator…"),
      );
      await new Promise((resolve) => setTimeout(resolve, 2000));
    }
    throw new Error(t("Generation timed out. Retry the download; the same submission is not charged twice."));
  }

  function downloadBlob(blob: Blob, filename: string) {
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = filename;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1500);
  }

  async function startExport(format: "pdf" | "docx") {
    setExportError("");
    const appliedOperations = operations.filter((operation) => applied.has(operation.revision_id));
    if (!appliedOperations.length) {
      setPreviewOpen(false);
      setExportError(t("Apply at least one suggestion before generating a downloadable resume."));
      return;
    }
    const requiredAnswers = appliedOperations.flatMap((operation) =>
      (operation.placeholder_tokens || []).map((placeholder) =>
        typeof placeholder === "string"
          ? { token: placeholder, questionId: "" }
          : { token: placeholder.token, questionId: placeholder.question_id || "" },
      ),
    );
    const missingAnswer = requiredAnswers.find(
      (item) => !item.questionId || !answers[item.questionId],
    );
    if (missingAnswer) {
      setPreviewOpen(false);
      setExportError(
        t("Resolve the placeholder {0} with a question id before generating.", missingAnswer.token),
      );
      return;
    }

    setPreviewOpen(false);
    setExporting(true);
    setExportStage(t("Checking generation credits…"));
    try {
      let quota: Awaited<ReturnType<typeof fetchGenerateQuota>> | null = null;
      try {
        quota = await fetchGenerateQuota();
      } catch (quotaError) {
        if (quotaError instanceof ApiError && quotaError.status !== 404) throw quotaError;
      }
      if (quota && typeof quota.generate_remaining === "number" && quota.generate_remaining <= 0) {
        setPaywallOpen(true);
        return;
      }

      setExportStage(t("Saving your approved suggestions…"));
      const submission = await submitReview(
        review.review_id,
        appliedOperations.map((operation) => operation.revision_id),
        Object.entries(answers).map(([question_id, answer]) => ({ question_id, answer })),
      );

      setExportStage(t("Creating the final resume…"));
      const generation = await generateRewrite(
        review.review_id,
        submission.submission_id,
        "ats_classic",
        String(review.resume_language || "en"),
      );
      if (!generation.rewrite_id) throw new Error(t("The server did not return a rewrite id."));
      const rewrite = await waitForRewrite(generation.rewrite_id);

      setExportStage(t("Preparing {0}…", format.toUpperCase()));
      const file = await exportRewrite(rewrite.rewrite_id, format);
      downloadBlob(file.blob, file.filename || `notetooffer-resume.${format}`);
      toast(t("{0} download started.", format.toUpperCase()), "success");
    } catch (error) {
      if (
        error instanceof ApiError &&
        (error.status === 402 || error.code === "PAYWALL_REQUIRED" || error.code === "QUOTA_EXCEEDED")
      ) {
        setPaywallOpen(true);
      } else if (error instanceof ApiError && error.code === "EMAIL_NOT_VERIFIED") {
        setExportError(
          t("The API has not recognized your verified email yet. Sign out and back in, or contact support if it persists."),
        );
      } else if (error instanceof ApiError && error.status === 404) {
        setExportError(
          t("The export pipeline is not available on this deployment yet. The backend owner is deploying the fixed build."),
        );
      } else {
        setExportError(error instanceof Error ? error.message : t("The final resume could not be exported."));
      }
    } finally {
      setExporting(false);
      setExportStage("");
    }
  }

  function removeBlock(unit: Unit) {
    pushHistory(t("Removed a block"));
    setUnits((current) => current.filter((item) => item.id !== unit.id));
    setApplied((current) => {
      const next = new Set(current);
      for (const operation of operations) {
        if (operation.target_source_id === unit.id) next.delete(operation.revision_id);
      }
      return next;
    });
    toast(t("Block removed. Undo is available."), "success");
  }

  function startResize(side: "left" | "right", event: React.PointerEvent<HTMLDivElement>) {
    event.preventDefault();
    const startX = event.clientX;
    const start = side === "left" ? leftWidth : rightWidth;
    const onMove = (move: PointerEvent) => {
      const delta = move.clientX - startX;
      if (side === "left") setLeftWidth(clamp(start + delta, 260, 460));
      else setRightWidth(clamp(start - delta, 280, 500));
    };
    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp, { once: true });
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
  }

  function resizeByKeyboard(side: "left" | "right", delta: number) {
    if (side === "left") setLeftWidth((value) => clamp(value + delta, 260, 460));
    else setRightWidth((value) => clamp(value - delta, 280, 500));
  }

  const visibleOperations = operations.filter((operation) => {
    if (filter === "ready") return operation.application_status === "ready_to_apply";
    if (filter === "confirm") return operation.application_status === "requires_confirmation";
    if (filter === "blocked") return operation.application_status === "blocked_pending_information";
    return true;
  });

  const selectedOperation = operations.find((operation) => operation.revision_id === selectedOpId);

  return (
    <div className="space-y-4">
      {demo ? (
        <div className="rounded-tile border border-info/20 bg-info-soft px-4 py-2.5 text-xs text-info">
          {t("Demo editor data. Changes stay in this browser and are not sent to a review service.")}
        </div>
      ) : null}

      {exportError ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{exportError}</p>
        </div>
      ) : null}

      {exporting ? (
        <div className="fixed bottom-6 left-1/2 z-[90] flex -translate-x-1/2 items-center gap-2 rounded-full border border-line bg-white px-4 py-2.5 text-xs font-medium text-ink shadow-lift">
          <Spinner size={15} className="text-accent" />
          {exportStage || t("Generating the final resume…")}
        </div>
      ) : null}

      <div className="flex flex-col gap-3 xl:flex-row xl:items-center xl:justify-between">
        <div className="flex min-w-0 items-center gap-3">
          <Link
            href={`/report?id=${encodeURIComponent(review.review_id)}`}
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-line bg-white text-ink-mid hover:text-ink"
            aria-label={t("Back to report")}
          >
            <ChevronLeft size={17} />
          </Link>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="truncate text-lg font-semibold text-ink">
                {review.target_role || t("Resume editor")}
              </h1>
              <span className="chip">{t("Full review")}</span>
              <span className="hidden text-[11px] text-ink-low sm:inline">
                {formatDateTime(review.completed_at || review.created_at)}
              </span>
            </div>
            <p className="mt-0.5 text-xs text-ink-low">
              {t("{0} blocks · {1} suggestions · local edits", units.length, operations.length)}
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center rounded-full border border-line bg-white p-0.5">
            <button
              type="button"
              onClick={undo}
              disabled={!history.length}
              className="flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-mid transition hover:bg-paper-sunk hover:text-ink disabled:opacity-35"
              aria-label={t("Undo")}
              title={t("Undo (Ctrl/Cmd+Z)")}
            >
              <Undo size={14} />
              <span className="hidden sm:inline">{t("Undo")}</span>
            </button>
            <button
              type="button"
              onClick={redo}
              disabled={!future.length}
              className="flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-mid transition hover:bg-paper-sunk hover:text-ink disabled:opacity-35"
              aria-label={t("Redo")}
              title={t("Redo (Shift+Ctrl/Cmd+Z)")}
            >
              <Redo size={14} />
              <span className="hidden sm:inline">{t("Redo")}</span>
            </button>
          </div>
          <button
            type="button"
            onClick={() => setHistoryOpen(true)}
            className="flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-mid transition hover:bg-paper-sunk hover:text-ink"
            title={t("Local edit history")}
          >
            <Layers size={13} />
            {t("History")}
          </button>
          <button
            type="button"
            onClick={resetAll}
            className="flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-low transition hover:bg-paper-sunk hover:text-ink"
            title={t("Reset all local edits")}
          >
            <Trash size={13} />
            {t("Reset")}
          </button>
          <span className="hidden items-center gap-1.5 text-[11px] text-ink-low sm:flex">
            <CheckCircle size={12} className="text-success" />
            {savedAt
              ? t(
                  "Saved locally {0}",
                  new Date(savedAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }),
                )
              : t("Saving locally…")}
          </span>
          <Button
            onClick={() => setPreviewOpen(true)}
            disabled={!canExport}
            size="sm"
            iconLeft={canExport ? <Download size={15} /> : <Lock size={15} />}
            title={
              canExport
                ? t("Preview the edited resume")
                : placeholderCount === 1
                  ? t("Resolve {0} placeholder before export", placeholderCount)
                  : t("Resolve {0} placeholders before export", placeholderCount)
            }
          >
            {canExport
              ? t("Preview & export")
              : placeholderCount === 1
                ? t("{0} placeholder blocks export", placeholderCount)
                : t("{0} placeholders block export", placeholderCount)}
          </Button>
        </div>
      </div>

      <div className="flex rounded-full border border-line bg-white p-1 lg:hidden" role="tablist" aria-label={t("Editor panels")}>
        {[
          ["suggestions", t("Suggestions"), <Sparkles key="s" size={14} />],
          ["resume", t("Resume"), <Layers key="r" size={14} />],
          ["score", t("Score & gaps"), <Target key="g" size={14} />],
        ].map(([key, label, icon]) => (
          <button
            key={key as string}
            type="button"
            role="tab"
            aria-selected={activePane === key}
            onClick={() => setActivePane(key as typeof activePane)}
            className={cn(
              "flex flex-1 items-center justify-center gap-1.5 rounded-full px-2 py-2 text-xs font-semibold transition",
              activePane === key ? "bg-ink text-paper" : "text-ink-mid",
            )}
          >
            {icon}
            {label}
          </button>
        ))}
      </div>

      <div
        className="overflow-hidden rounded-card border border-line bg-white shadow-card lg:grid lg:h-[calc(100vh-11rem)] lg:min-h-[560px]"
        style={{ gridTemplateColumns: `${leftWidth}px 10px minmax(0,1fr) 10px ${rightWidth}px` }}
      >
        <aside
          className={cn(
            "border-line bg-paper lg:block lg:h-full lg:overflow-y-auto lg:border-r",
            activePane === "suggestions" ? "block" : "hidden",
          )}
          aria-label={t("Suggestions")}
        >
          <div className="sticky top-0 z-10 border-b border-line bg-paper/95 px-4 py-3 backdrop-blur">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-sm font-semibold text-ink">{t("Suggestions")}</h2>
              <span className="text-[11px] text-ink-low">
                {t(
                  "{0}/{1} applied",
                  operations.filter((op) => applied.has(op.revision_id)).length,
                  operations.length,
                )}
              </span>
            </div>
            <div className="mt-2 flex flex-wrap gap-1">
              {[
                ["all", t("All {0}", operations.length)],
                ["ready", t("Ready {0}", operations.filter((op) => op.application_status === "ready_to_apply").length)],
                ["confirm", t("Confirm {0}", operations.filter((op) => op.application_status === "requires_confirmation").length)],
                ["blocked", t("Blocked {0}", operations.filter((op) => op.application_status === "blocked_pending_information").length)],
              ].map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  onClick={() => setFilter(key as typeof filter)}
                  className={cn(
                    "rounded-full px-2 py-1 text-[10px] font-semibold transition",
                    filter === key ? "bg-ink text-paper" : "bg-white text-ink-low hover:text-ink",
                  )}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className="mt-2 flex items-center gap-2">
              <Button size="sm" variant="secondary" onClick={applyAllReady} className="flex-1">
                {t("Apply all ready")}
              </Button>
            </div>
          </div>

          <div className="space-y-2 p-3">
            {visibleOperations.length ? (
              visibleOperations.map((operation) => (
                <SuggestionCard
                  key={operation.revision_id}
                  operation={operation}
                  applied={applied.has(operation.revision_id)}
                  rejected={rejected.has(operation.revision_id)}
                  selected={selectedOpId === operation.revision_id}
                  onSelect={() => selectOperation(operation)}
                  onApply={() => applyOne(operation)}
                  onReject={() => rejectOne(operation)}
                />
              ))
            ) : (
              <div className="rounded-card border border-line bg-white p-4 text-center">
                <CheckCircle size={20} className="mx-auto text-success" />
                <p className="mt-2 text-sm font-semibold text-ink">{t("Nothing in this filter")}</p>
                <p className="mt-1 text-xs leading-5 text-ink-low">
                  {t("Try “All” or apply the ready suggestions first.")}
                </p>
              </div>
            )}

            {blockedOperations.length ? (
              <div className="rounded-tile border border-warning/20 bg-warning-soft px-3 py-2.5 text-[11px] leading-5 text-warning">
                {blockedOperations.length === 1
                  ? t(
                      "{0} suggestion hidden because the target block changed or cannot be matched. The report still contains the finding.",
                      blockedOperations.length,
                    )
                  : t(
                      "{0} suggestions hidden because the target block changed or cannot be matched. The report still contains the finding.",
                      blockedOperations.length,
                    )}
              </div>
            ) : null}

            {selectedOperation ? (
              <div className="rounded-tile border border-accent/15 bg-accent-soft/50 px-3 py-2 text-[11px] leading-5 text-accent-ink">
                {t("Showing the target block for")}{" "}
                <span className="font-semibold">{selectedOperation.revision_id}</span>{" "}
                {t("in the resume.")}
              </div>
            ) : null}
          </div>
        </aside>

        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={t("Resize suggestions panel")}
          tabIndex={0}
          onPointerDown={(event) => startResize("left", event)}
          onKeyDown={(event) => {
            if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
              event.preventDefault();
              resizeByKeyboard("left", event.key === "ArrowLeft" ? -16 : 16);
            }
          }}
          className="hidden cursor-col-resize touch-none items-center justify-center border-r border-line bg-paper transition hover:bg-accent-soft lg:flex"
        >
          <span className="h-12 w-0.5 rounded-full bg-line-strong" />
        </div>

        <main
          className={cn(
            "min-w-0 bg-paper-sunk/30 lg:block lg:h-full lg:overflow-y-auto",
            activePane === "resume" ? "block" : "hidden",
          )}
          aria-label={t("Resume blocks")}
        >
          <div className="sticky top-0 z-10 flex items-center justify-between border-b border-line bg-white/95 px-4 py-3 backdrop-blur">
            <div>
              <h2 className="text-sm font-semibold text-ink">{t("Resume blocks")}</h2>
              <p className="text-[11px] text-ink-low">
                {t("Edit any block. Formatting is handled by export.")}
              </p>
            </div>
            <span className="chip">
              <Layers size={12} /> {t("{0} blocks", units.length)}
            </span>
          </div>

          <div className="space-y-2 p-3 sm:p-4">
            {units.map((unit) => (
              <ResumeUnit
                key={unit.id}
                unit={unit}
                selected={
                  Boolean(selectedOperation) &&
                  selectedOperation?.target_source_id === unit.id
                }
                hasPlaceholder={findPlaceholderTokens(unit.text).length > 0}
                onFocus={startEditing}
                onBlur={finishEditing}
                onChange={(value) =>
                  setUnits((current) => updateUnitText(current, unit.id, value))
                }
                onRemove={() => removeBlock(unit)}
                onResolve={focusPlaceholder}
              />
            ))}
            <p className="px-2 py-3 text-center text-[11px] leading-5 text-ink-low">
              {t("Blocks are local until export. The server snapshot is never changed by the editor.")}
            </p>
          </div>
        </main>

        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={t("Resize score panel")}
          tabIndex={0}
          onPointerDown={(event) => startResize("right", event)}
          onKeyDown={(event) => {
            if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
              event.preventDefault();
              resizeByKeyboard("right", event.key === "ArrowLeft" ? -16 : 16);
            }
          }}
          className="hidden cursor-col-resize touch-none items-center justify-center border-l border-line bg-paper transition hover:bg-accent-soft lg:flex"
        >
          <span className="h-12 w-0.5 rounded-full bg-line-strong" />
        </div>

        <aside
          className={cn(
            "border-line bg-paper lg:block lg:h-full lg:overflow-y-auto lg:border-l",
            activePane === "score" ? "block" : "hidden",
          )}
          aria-label={t("Score and keyword gaps")}
        >
          <div className="space-y-3 p-3 sm:p-4">
            <div className="card-surface p-4">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold text-ink">{t("Score")}</h2>
                <span className="rounded-full bg-paper-sunk px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-ink-low">
                  {t("Server projection")}
                </span>
              </div>
              <div className="mt-3 flex items-center gap-4">
                <ScoreRing score={currentScore} size={92} />
                <div className="min-w-0">
                  <p className={cn("text-sm font-semibold", currentTone.text)}>
                    {t(currentTone.band)}
                  </p>
                  <p className="mt-1 text-[11px] leading-5 text-ink-low">
                    {projectionActive
                      ? t("All primary edits are applied. Showing the server's projected score.")
                      : scores.projected !== null
                        ? t(
                            "Projected {0} after {1} primary edits ({2} applied).",
                            Math.round(scores.projected),
                            primaryIds.length,
                            appliedPrimary.length,
                          )
                        : t("The report did not include a projected score.")}
                  </p>
                  {scores.projected !== null && !projectionActive ? (
                    <div className="mt-2 flex items-center gap-1.5 text-[11px] text-ink-low">
                      <span className="h-1.5 w-1.5 rounded-full bg-accent" />
                      {t("Original {0}", scores.original === null ? "—" : Math.round(scores.original))}
                      <ArrowRight size={11} />
                      <span className="font-semibold text-success">
                        {Math.round(scores.projected)}
                      </span>
                    </div>
                  ) : null}
                </div>
              </div>
              {scores.dimensions.length ? (
                <div className="mt-4 space-y-2">
                  {scores.dimensions.map((dimension) => (
                    <div key={dimension.dimension_id}>
                      <div className="flex items-center justify-between text-[10px]">
                        <span className="text-ink-mid">{t(dimensionLabel(dimension.dimension_id))}</span>
                        <span className="font-mono text-ink-low">
                          {typeof dimension.original_score === "number"
                            ? Math.round(dimension.original_score)
                            : "—"}
                          {typeof dimension.projected_score === "number" ? (
                            <>
                              {" → "}
                              <span className="text-success">{Math.round(dimension.projected_score)}</span>
                            </>
                          ) : null}
                        </span>
                      </div>
                      <div className="mt-1 h-1 overflow-hidden rounded-full bg-paper-deep">
                        {typeof dimension.original_score === "number" ? (
                          <div
                            className="h-full rounded-full bg-accent/45"
                            style={{ width: `${Math.max(0, Math.min(100, dimension.original_score))}%` }}
                          />
                        ) : null}
                      </div>
                    </div>
                  ))}
                </div>
              ) : null}
              <p className="mt-3 border-t border-line pt-2 text-[10px] leading-4 text-ink-low">
                {t("Manual text edits are not re-scored. The projection assumes the listed review operations.")}
              </p>
            </div>

            <KeywordCoverageCard coverage={coverage} terms={keywordTerms} />

            <PlaceholderResolver
              placeholders={placeholders}
              onResolve={resolvePlaceholder}
            />

            <div className="rounded-card border border-line bg-white p-4">
              <div className="flex items-center justify-between gap-2">
                <h2 className="text-sm font-semibold text-ink">{t("Export")}</h2>
                {canExport ? (
                  <span className="inline-flex items-center gap-1 rounded-full bg-success-soft px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-success">
                    <Check size={10} /> {t("Ready")}
                  </span>
                ) : (
                  <span className="inline-flex items-center gap-1 rounded-full bg-warning-soft px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-warning">
                    <Lock size={10} /> {t("Blocked")}
                  </span>
                )}
              </div>
              <p className="mt-2 text-[11px] leading-5 text-ink-low">
                {canExport
                  ? t("Free preview is watermarked. PDF/DOCX downloads are part of Standard membership.")
                  : placeholderCount === 1
                    ? t("{0} placeholder remains. Resolve every [CONFIRM] fact before previewing or exporting.", placeholderCount)
                    : t("{0} placeholders remain. Resolve every [CONFIRM] fact before previewing or exporting.", placeholderCount)}
              </p>
              <Button
                onClick={() => setPreviewOpen(true)}
                disabled={!canExport}
                fullWidth
                className="mt-3"
                size="sm"
                variant="secondary"
                iconLeft={canExport ? <Download size={14} /> : <Lock size={14} />}
              >
                {t("Open watermarked preview")}
              </Button>
              {!canExport ? (
                <button
                  type="button"
                  onClick={focusPlaceholder}
                  className="mt-2 w-full text-center text-[11px] font-semibold text-accent hover:underline"
                >
                  {t("Resolve placeholders")}
                </button>
              ) : null}
            </div>
          </div>
        </aside>
      </div>

      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 px-1 text-[11px] text-ink-low">
        <span className="inline-flex items-center gap-1.5">
          <CheckCircle size={12} className="text-success" /> {t("Local edits survive refresh in this browser")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Info size={12} /> {t("Server projection is used for the score; manual edits are not re-scored")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Lock size={12} /> {t("Placeholders block export")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Info size={12} /> {t("⌘Z undo · ⌘↵ preview · ⌘S save")}
        </span>
      </div>

      <Modal
        open={historyOpen}
        onClose={() => setHistoryOpen(false)}
        title={t("Edit history")}
        description={t("Local snapshots from this browser session. Restoring replaces the current blocks; undo is still available.")}
        size="lg"
        footer={
          <Button variant="secondary" onClick={() => setHistoryOpen(false)}>
            {t("Close")}
          </Button>
        }
      >
        <div className="space-y-2">
          <div className="rounded-tile border border-accent/20 bg-accent-soft/50 px-3.5 py-3">
            <div className="flex items-center justify-between gap-3">
              <p className="text-sm font-semibold text-ink">{t("Current")}</p>
              <span className="text-[10px] font-semibold uppercase tracking-wide text-accent">
                {t("Active")}
              </span>
            </div>
            <p className="mt-0.5 text-[11px] text-ink-low">
              {placeholderCount === 1
                ? t("{0} blocks · {1} applied · {2} placeholder", units.length, applied.size, placeholderCount)
                : t("{0} blocks · {1} applied · {2} placeholders", units.length, applied.size, placeholderCount)}
            </p>
          </div>
          {history.length ? (
            history
              .slice()
              .reverse()
              .map((entry, index) => (
                <div
                  key={`${entry.at}-${index}`}
                  className="flex flex-col gap-2 rounded-tile border border-line bg-paper px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="min-w-0">
                    <p className="truncate text-xs font-semibold text-ink">{entry.label}</p>
                    <p className="mt-0.5 text-[10px] text-ink-low">
                      {new Date(entry.at).toLocaleTimeString([], {
                        hour: "2-digit",
                        minute: "2-digit",
                        second: "2-digit",
                      })}{" "}
                      · {t("{0} blocks · {1} applied", entry.units.length, entry.applied.length)}
                    </p>
                  </div>
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => {
                      pushHistory(t("Restored: {0}", entry.label));
                      restore(entry);
                      setHistoryOpen(false);
                      toast(t("Snapshot restored. Undo is available."), "success");
                    }}
                  >
                    {t("Restore")}
                  </Button>
                </div>
              ))
          ) : (
            <p className="rounded-tile border border-line bg-paper px-3.5 py-4 text-center text-xs text-ink-low">
              {t("No earlier snapshots yet. Apply a suggestion or edit a block to create one.")}
            </p>
          )}
          <p className="pt-1 text-[10px] leading-4 text-ink-low">
            {t("Server-side versions (PDF/DOCX exports) will appear here once the review export API is available.")}
          </p>
        </div>
      </Modal>

      <ExportPreviewModal
        open={previewOpen}
        onClose={() => setPreviewOpen(false)}
        onDownload={(format) => void startExport(format)}
        review={review}
        units={units}
        currentScore={currentScore}
      />
      <PaywallModal open={paywallOpen} onClose={() => setPaywallOpen(false)} />
    </div>
  );
}

function SuggestionCard({
  operation,
  applied,
  rejected,
  selected,
  onSelect,
  onApply,
  onReject,
}: {
  operation: RevisionOperation;
  applied: boolean;
  rejected: boolean;
  selected: boolean;
  onSelect: () => void;
  onApply: () => void;
  onReject: () => void;
}) {
  const { t } = useI18n();
  const placeholders = findPlaceholderTokens(operation.replacement_text || "");
  const blocked = operation.application_status === "blocked_pending_information";
  const priority = operation.priority || "P3";
  const priorityClass =
    priority === "P1"
      ? "bg-danger-soft text-danger"
      : priority === "P2"
        ? "bg-warning-soft text-warning"
        : "bg-paper-sunk text-ink-low";

  return (
    <article
      className={cn(
        "rounded-card border bg-white p-3 transition",
        selected ? "border-accent shadow-card" : "border-line hover:border-accent/30",
        rejected && "opacity-60",
      )}
    >
      <button type="button" onClick={onSelect} className="w-full text-left">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={cn("rounded-full px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wide", priorityClass)}>
            {priority}
          </span>
          <span className="rounded-full bg-paper-sunk px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-ink-low">
            {t(operationCategoryLabel(operation))}
          </span>
          {applied ? (
            <span className="rounded-full bg-success-soft px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-success">
              {t("Applied")}
            </span>
          ) : rejected ? (
            <span className="rounded-full bg-paper-deep px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-ink-low">
              {t("Rejected")}
            </span>
          ) : (
            <span className="text-[9px] font-medium text-ink-faint">
              {t(operationStatusLabel(operation))}
            </span>
          )}
        </div>
        <p className="mt-1.5 text-[12px] font-semibold leading-5 text-ink">
          {operation.reason || operation.target_text_head || t("Improve this block.")}
        </p>
        {operation.target_text_head ? (
          <p className="mt-1 truncate font-mono text-[10px] text-ink-faint">
            {operation.target_text_head}
          </p>
        ) : null}
        {operation.replacement_text ? (
          <p className="mt-1.5 line-clamp-3 rounded-tile bg-paper px-2 py-1.5 text-[11px] leading-5 text-ink-mid">
            {operation.replacement_text}
          </p>
        ) : null}
        {placeholders.length ? (
          <div className="mt-1.5 flex flex-wrap gap-1">
            {placeholders.map((token) => (
              <span
                key={token}
                className="rounded-full border border-warning/20 bg-warning-soft px-1.5 py-0.5 text-[9px] font-medium text-warning"
              >
                {token}
              </span>
            ))}
          </div>
        ) : null}
      </button>

      <div className="mt-2 flex flex-wrap items-center gap-1.5">
        {applied ? (
          <span className="inline-flex items-center gap-1 text-[10px] font-medium text-success">
            <CheckCircle size={11} /> {t("In the resume")}
          </span>
        ) : (
          <>
            <Button
              size="sm"
              onClick={onApply}
              disabled={blocked}
              className="min-h-7 px-2.5 py-1 text-[10px]"
            >
              {t("Apply")}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={onReject}
              className="min-h-7 px-2 py-1 text-[10px]"
            >
              {rejected ? t("Un-reject") : t("Reject")}
            </Button>
          </>
        )}
        <button
          type="button"
          onClick={onSelect}
          className="ml-auto text-[10px] font-medium text-accent hover:underline"
        >
          {t("Show block")}
        </button>
      </div>
      {blocked ? (
        <p className="mt-1.5 text-[10px] leading-4 text-warning">
          {t("This edit needs information that is not in the resume yet. Use the report questions first.")}
        </p>
      ) : null}
    </article>
  );
}

function ResumeUnit({
  unit,
  selected,
  hasPlaceholder,
  onFocus,
  onBlur,
  onChange,
  onRemove,
  onResolve,
}: {
  unit: Unit;
  selected: boolean;
  hasPlaceholder: boolean;
  onFocus: () => void;
  onBlur: () => void;
  onChange: (value: string) => void;
  onRemove: () => void;
  onResolve: () => void;
}) {
  const { t } = useI18n();
  const isHeading = unit.kind === "heading" || /^#\s/.test(unit.text);
  const isEntry = unit.kind === "entry_heading";
  const isBullet = unit.kind === "bullet" || /^[-•*]\s/.test(unit.text);
  const placeholderTokens = findPlaceholderTokens(unit.text);
  const rows = Math.max(2, Math.min(14, Math.ceil(unit.text.length / 72)));

  return (
    <div
      id={`unit-${unit.id}`}
      className={cn(
        "group rounded-card border bg-white p-2 transition",
        selected ? "border-accent shadow-card ring-2 ring-accent/10" : "border-line",
      )}
    >
      <div className="flex items-center justify-between gap-2 px-1.5 pb-1">
        <div className="flex items-center gap-1.5">
          <span className="font-mono text-[9px] font-semibold uppercase tracking-wide text-ink-faint">
            {unit.id}
          </span>
          <span className="text-[9px] uppercase tracking-wide text-ink-faint">{t(unit.kind)}</span>
            {hasPlaceholder ? (
            <button
              type="button"
              onClick={onResolve}
              className="rounded-full bg-warning-soft px-1.5 py-0.5 text-[9px] font-semibold text-warning hover:bg-warning/15"
            >
              {t("placeholder")}
            </button>
          ) : null}
        </div>
        <button
          type="button"
          onClick={onRemove}
          className="rounded p-1 text-ink-faint opacity-0 transition hover:bg-danger-soft hover:text-danger group-hover:opacity-100 focus:opacity-100"
          aria-label={t("Remove {0}", unit.id)}
          title={t("Remove this block")}
        >
          <Trash size={11} />
        </button>
      </div>
      <textarea
        value={unit.text}
        onFocus={onFocus}
        onBlur={onBlur}
        onChange={(event) => onChange(event.target.value)}
        rows={rows}
        aria-label={t("Resume block {0}", unit.id)}
        className={cn(
          "w-full resize-none rounded-tile border border-transparent bg-transparent px-2 py-1 text-ink outline-none transition focus:border-accent/30 focus:bg-white focus:ring-2 focus:ring-accent/10",
          isHeading && "text-[13px] font-bold uppercase tracking-wide text-ink",
          isEntry && "text-[13px] font-semibold",
          isBullet && "text-[13px] leading-6",
          !isHeading && !isEntry && !isBullet && "text-[13px] leading-6",
          hasPlaceholder && "bg-warning-soft/20",
        )}
      />
      {placeholderTokens.length ? (
        <p className="px-1.5 pb-1 text-[10px] leading-4 text-warning">
          {placeholderTokens.length === 1
            ? t("{0} unresolved placeholder in this block.", placeholderTokens.length)
            : t("{0} unresolved placeholders in this block.", placeholderTokens.length)}
        </p>
      ) : null}
    </div>
  );
}

function KeywordCoverageCard({
  coverage,
  terms,
}: {
  coverage: KeywordCoverage;
  terms: string[];
}) {
  const { t } = useI18n();
  const pct = Math.round(coverage.ratio * 100);
  return (
    <div className="card-surface p-4">
      <div className="flex items-center justify-between gap-2">
        <h2 className="flex items-center gap-1.5 text-sm font-semibold text-ink">
          <Target size={14} className="text-accent" />
          {t("Keyword coverage")}
        </h2>
        <span className={cn("text-sm font-semibold", pct >= 60 ? "text-success" : pct >= 35 ? "text-accent" : "text-danger")}>
          {pct}%
        </span>
      </div>
      <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-paper-deep">
        <div
          className={cn("h-full rounded-full", pct >= 60 ? "bg-success" : pct >= 35 ? "bg-accent" : "bg-danger")}
          style={{ width: `${Math.max(2, pct)}%` }}
        />
      </div>
      <p className="mt-1 text-[10px] text-ink-low">
        {t(
          "{0}/{1} plan terms appear in the current blocks. Local calculation, updated as you edit.",
          coverage.found.length,
          coverage.total,
        )}
      </p>
      {terms.length ? (
        <div className="mt-3 space-y-1">
          {coverage.missing.length ? (
            <>
              <p className="text-[9px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                {t("Missing — add only with evidence")}
              </p>
              <div className="flex flex-wrap gap-1">
                {coverage.missing.map((term) => (
                  <span key={term} className="rounded-full border border-warning/20 bg-warning-soft px-1.5 py-0.5 text-[10px] text-warning">
                    + {term}
                  </span>
                ))}
              </div>
            </>
          ) : null}
          {coverage.found.length ? (
            <>
              <p className="mt-2 text-[9px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                {t("Covered")}
              </p>
              <div className="flex flex-wrap gap-1">
                {coverage.found.slice(0, 12).map((term) => (
                  <span key={term} className="inline-flex items-center gap-1 rounded-full border border-success/15 bg-success-soft px-1.5 py-0.5 text-[10px] text-success">
                    <Check size={8} /> {term}
                  </span>
                ))}
              </div>
            </>
          ) : null}
        </div>
      ) : (
        <p className="mt-2 text-[11px] leading-5 text-ink-low">
          {t("This report did not include a keyword plan, so coverage cannot be calculated.")}
        </p>
      )}
    </div>
  );
}

function PlaceholderResolver({
  placeholders,
  onResolve,
}: {
  placeholders: Placeholder[];
  onResolve: (token: string, value: string) => void;
}) {
  const { t } = useI18n();
  const [values, setValues] = useState<Record<string, string>>({});
  const total = placeholders.reduce((sum, item) => sum + item.count, 0);

  return (
    <div id="placeholders" className="card-surface scroll-mt-4 p-4">
      <div className="flex items-center justify-between gap-2">
        <h2 className="flex items-center gap-1.5 text-sm font-semibold text-ink">
          {total ? <AlertTriangle size={14} className="text-warning" /> : <CheckCircle size={14} className="text-success" />}
          {t("Facts to confirm")}
        </h2>
        <span className="text-[10px] font-semibold uppercase tracking-wide text-ink-low">
          {total ? t("{0} unresolved", total) : t("All resolved")}
        </span>
      </div>
      {total ? (
        <>
          <p className="mt-1 text-[11px] leading-5 text-ink-low">
            {t("Replace every bracketed fact with something you can defend. Export stays locked until this list is empty.")}
          </p>
          <div className="mt-3 space-y-2">
            {placeholders.map((placeholder) => (
              <div key={placeholder.token} className="rounded-tile border border-line bg-paper p-2.5">
                <p className="text-[10px] font-semibold leading-4 text-warning">
                  {placeholder.label}
                </p>
                <p className="mt-0.5 break-all font-mono text-[9px] text-ink-faint">{placeholder.token}</p>
                <div className="mt-1.5 flex gap-1.5">
                  <input
                    value={values[placeholder.token] || ""}
                    onChange={(event) =>
                      setValues((current) => ({ ...current, [placeholder.token]: event.target.value }))
                    }
                    placeholder={t("Your verified answer")}
                    aria-label={t("Value for {0}", placeholder.token)}
                    className="min-w-0 flex-1 rounded-tile border border-line-strong bg-white px-2 py-1.5 text-[11px] focus:border-accent focus:outline-none focus:ring-2 focus:ring-accent/10"
                  />
                  <Button
                    size="sm"
                    className="min-h-8 px-2.5 py-1 text-[10px]"
                    disabled={!values[placeholder.token]?.trim()}
                    onClick={() => {
                      const value = values[placeholder.token];
                      onResolve(placeholder.token, value);
                      setValues((current) => {
                        const next = { ...current };
                        delete next[placeholder.token];
                        return next;
                      });
                    }}
                  >
                    {t("Fill")}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </>
      ) : (
        <p className="mt-1.5 text-[11px] leading-5 text-success">
          {t("Every [CONFIRM] placeholder has been replaced. Preview and export are unlocked.")}
        </p>
      )}
    </div>
  );
}

function ResumePreviewBody({ units }: { units: Unit[] }) {
  const blocks: React.ReactNode[] = [];
  let bulletBuffer: string[] = [];
  let bulletKey = 0;

  const flushBullets = () => {
    if (!bulletBuffer.length) return;
    blocks.push(
      <ul key={`ul-${bulletKey++}`} className="my-1 list-disc space-y-0.5 pl-4">
        {bulletBuffer.map((text, index) => (
          <li key={index}>{text}</li>
        ))}
      </ul>,
    );
    bulletBuffer = [];
  };

  units.forEach((unit, index) => {
    const text = unit.text.trim();
    if (!text) return;
    if (unit.kind === "bullet" || /^[-•*]\s/.test(text)) {
      bulletBuffer.push(text.replace(/^[-•*]\s*/, ""));
      return;
    }
    flushBullets();
    if (unit.kind === "heading" || /^#\s/.test(text)) {
      blocks.push(
        <h2 key={index} className="mt-4 border-b border-[#e4dfd7] pb-1 text-[12px] font-bold uppercase tracking-[0.08em] text-[#1c1917] first:mt-0">
          {text.replace(/^#\s*/, "")}
        </h2>,
      );
      return;
    }
    if (unit.kind === "entry_heading") {
      blocks.push(
        <h3 key={index} className="mt-2 text-[12.5px] font-semibold text-[#1c1917]">
          {text}
        </h3>,
      );
      return;
    }
    if (unit.kind === "skills" || unit.section === "skills") {
      blocks.push(
        <p key={index} className="mt-1 text-[12px] leading-5 text-[#57534e]">
          {text}
        </p>,
      );
      return;
    }
    blocks.push(
      <p key={index} className="mt-1 text-[12px] leading-5 text-[#57534e]">
        {text}
      </p>,
    );
  });
  flushBullets();

  return <div className="space-y-0.5">{blocks}</div>;
}

function ExportPreviewModal({
  open,
  onClose,
  onDownload,
  review,
  units,
  currentScore,
}: {
  open: boolean;
  onClose: () => void;
  onDownload: (format: "pdf" | "docx") => void;
  review: ReviewData;
  units: Unit[];
  currentScore: number | null;
}) {
  const { t } = useI18n();
  const headerUnits = units.filter((unit) => unit.section === "header");
  const firstHeader = headerUnits[0]?.text || "";
  const nameParts = firstHeader.split("·").map((part) => part.trim());
  const displayName = nameParts[0] || review.target_role || t("Resume");
  const contactParts = [
    ...nameParts.slice(1),
    ...headerUnits.slice(1).map((unit) => unit.text),
  ].filter(Boolean);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("Watermarked preview")}
      description={t("Free accounts see this watermarked preview. Downloads generate the final file from your approved suggestions; non-members receive the paywall.")}
      size="xl"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("Close")}
          </Button>
          <Button variant="secondary" onClick={() => onDownload("pdf")} iconLeft={<Lock size={14} />}>
            {t("Download PDF")}
          </Button>
          <Button onClick={() => onDownload("docx")} iconLeft={<Lock size={14} />}>
            {t("Download DOCX")}
          </Button>
        </>
      }
    >
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-tile border border-warning/20 bg-warning-soft px-3 py-2 text-[11px] text-warning">
        <span className="inline-flex items-center gap-1.5">
          <Lock size={13} /> {t("Preview only — not for distribution")}
        </span>
        <span>
          {t(
            "{0} · score {1}",
            review.target_role || t("Resume"),
            currentScore === null ? "—" : Math.round(currentScore),
          )}
        </span>
      </div>
      <div className="watermark rounded-tile border border-line bg-white p-4 sm:p-8">
        <div className="resume-paper !shadow-none">
          <header className="border-b border-[#e4dfd7] pb-3">
            <h1 className="font-serif text-[22px] font-semibold text-[#1c1917]">{displayName}</h1>
            {review.target_role ? (
              <p className="mt-0.5 text-[11px] font-medium uppercase tracking-[0.08em] text-[#C2410C]">
                {review.target_role}
              </p>
            ) : null}
            {contactParts.length ? (
              <p className="mt-1.5 text-[10.5px] leading-4 text-[#57534e]">{contactParts.join(" · ")}</p>
            ) : null}
          </header>
          <div className="mt-4">
            <ResumePreviewBody units={units.filter((unit) => unit.section !== "header")} />
          </div>
          <footer className="mt-6 border-t border-[#e4dfd7] pt-2 text-[9px] text-[#9c938a]">
            {t("Preview generated from local edits. Verify every fact before sharing.")}
          </footer>
        </div>
      </div>
    </Modal>
  );
}

function PaywallModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("Downloads are part of Standard")}
      description={t("Free accounts can preview the edited resume with a watermark. PDF and DOCX downloads are a paid feature.")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("Keep editing")}
          </Button>
          <ButtonLink
            href="mailto:support@notetooffer.com?subject=Web%20membership%20waitlist"
            variant="primary"
          >
            {t("Join the waitlist")}
          </ButtonLink>
        </>
      }
    >
      <div className="space-y-3 text-sm leading-6 text-ink-mid">
        <p>
          {t(
            "Web checkout is rolling out. When it opens, Standard memberships will unlock PDF and DOCX downloads, and the export will use the same server-rendered templates as the iOS app.",
          )}
        </p>
        <div className="rounded-tile border border-line bg-paper p-3.5 text-xs leading-5">
          <p className="font-semibold text-ink">{t("Already have an invite code?")}</p>
          <p className="mt-0.5">
            {t("Redeem it on the")}{" "}
            <Link href="/account" className="font-semibold text-accent hover:underline">
              {t("Account page")}
            </Link>
            . {t("Invites can include Standard access while payments are invite-only.")}
          </p>
        </div>
        <p className="text-xs text-ink-low">
          {t("We do not take card details on this site yet. Nothing is charged from this preview.")}
        </p>
      </div>
    </Modal>
  );
}
