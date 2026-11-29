"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import {
  ApiError,
  createReview,
  createSnapshot,
  directionCheck,
  fetchHomeStatus,
  fetchPromoMe,
} from "@/lib/api";
import { extractResumeFile, formatFileSize, ResumeFileError } from "@/lib/extract";
import { useAuth } from "@/components/auth/auth-provider";
import { useI18n } from "@/components/i18n/i18n-provider";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input, Select, Textarea } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/cn";
import type {
  CreateReviewInput,
  CreateReviewResponse,
  Direction,
  DirectionResult,
  HomeStatus,
  PromoMe,
  ReviewKind,
} from "@/lib/types";
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle,
  FileText,
  Info,
  Lock,
  Sparkles,
  Target,
  Upload,
  X,
} from "@/components/icons";

type Track = "student" | "early" | "professional";

interface DirectionGateState {
  title: string;
  source: "server" | "choice";
}

interface PendingConfirmation {
  idempotencyKey: string;
  snapshotId: string;
  kind: ReviewKind;
  message: string;
}

interface RecentReview {
  id: string;
  kind: string;
  role: string;
  status: string;
  createdAt: string;
}

const RECENT_KEY = "nto.recent_reviews";
const TRACK_KEY = "nto.track";

const FALLBACK_ROLES = [
  "Software Engineer",
  "Product Manager",
  "Data Analyst",
  "UX Designer",
  "Marketing Manager",
  "Financial Analyst",
];

function loadRecent(): RecentReview[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(RECENT_KEY);
    const parsed = raw ? (JSON.parse(raw) as RecentReview[]) : [];
    return Array.isArray(parsed) ? parsed.slice(0, 5) : [];
  } catch {
    return [];
  }
}

function saveRecent(items: RecentReview[]) {
  try {
    window.localStorage.setItem(RECENT_KEY, JSON.stringify(items.slice(0, 5)));
  } catch {
    // ignore
  }
}

function makeIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `web-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function StepHeader({
  step,
  title,
  description,
  status,
}: {
  step: number;
  title: string;
  description: string;
  status?: "done" | "active" | "pending";
}) {
  return (
    <div className="flex items-start gap-3">
      <span
        className={cn(
          "mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full border text-xs font-semibold",
          status === "done"
            ? "border-success/20 bg-success-soft text-success"
            : status === "active"
              ? "border-accent/20 bg-accent-soft text-accent"
              : "border-line bg-paper text-ink-low",
        )}
      >
        {status === "done" ? <Check size={14} /> : step}
      </span>
      <div>
        <h2 className="text-[15px] font-semibold text-ink">{title}</h2>
        <p className="mt-0.5 text-xs leading-5 text-ink-low">{description}</p>
      </div>
    </div>
  );
}

export function ReviewWizard() {
  const { account } = useAuth();
  const { t } = useI18n();
  const router = useRouter();
  const searchParams = useSearchParams();
  const { toast } = useToast();
  const welcome = searchParams.get("welcome") === "1";

  const [track, setTrack] = useState<Track>("professional");
  const [resumeText, setResumeText] = useState("");
  const [fileName, setFileName] = useState("");
  const [fileSize, setFileSize] = useState(0);
  const [extracting, setExtracting] = useState(false);
  const [targetRole, setTargetRole] = useState("");
  const [company, setCompany] = useState("");
  const [jd, setJd] = useState("");
  const [includeJd, setIncludeJd] = useState(true);
  const [reportLanguage, setReportLanguage] = useState<"en" | "zh">("en");
  const [resumeLanguage, setResumeLanguage] = useState<"en" | "zh">("en");
  const [kind, setKind] = useState<ReviewKind>("full");
  const [promo, setPromo] = useState<PromoMe | null>(null);
  const [home, setHome] = useState<HomeStatus | null>(null);
  const [creditsLoading, setCreditsLoading] = useState(true);
  const [creditsError, setCreditsError] = useState("");
  const [recent, setRecent] = useState<RecentReview[]>([]);
  const [direction, setDirection] = useState<DirectionResult | null>(null);
  const [directionError, setDirectionError] = useState("");
  const [checkingDirection, setCheckingDirection] = useState(false);
  const [selectedDirection, setSelectedDirection] = useState<Direction | null>(null);
  const [gate, setGate] = useState<DirectionGateState | null>(null);
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [submitStep, setSubmitStep] = useState("");
  const [pendingConfirmation, setPendingConfirmation] = useState<PendingConfirmation | null>(null);
  const [quotaModal, setQuotaModal] = useState<{ title: string; body: string } | null>(null);
  const [verificationIssue, setVerificationIssue] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const snapshotRef = useRef<{ text: string; id: string } | null>(null);

  useEffect(() => {
    setRecent(loadRecent());
    const storedTrack = window.localStorage.getItem(TRACK_KEY);
    if (storedTrack === "student" || storedTrack === "early" || storedTrack === "professional") {
      setTrack(storedTrack);
    }
  }, []);

  useEffect(() => {
    let alive = true;
    async function loadCredits() {
      setCreditsLoading(true);
      try {
        const [promoResult, homeResult] = await Promise.allSettled([
          fetchPromoMe(),
          fetchHomeStatus(),
        ]);
        if (!alive) return;
        if (promoResult.status === "fulfilled") {
          setPromo(promoResult.value);
          setCreditsError("");
        } else {
          setCreditsError("Credit balance is unavailable on this deployment.");
        }
        if (homeResult.status === "fulfilled") {
          setHome(homeResult.value);
          const recentReview = homeResult.value.recent_review;
          if (recentReview?.review_id) {
            setRecent((current) => {
              const exists = current.some((item) => item.id === recentReview.review_id);
              if (exists) return current;
              const merged = [
                {
                  id: recentReview.review_id,
                  kind: recentReview.kind || "full",
                  role: "Recent review",
                  status: recentReview.status || "done",
                  createdAt: recentReview.created_at || new Date().toISOString(),
                },
                ...current,
              ].slice(0, 5);
              saveRecent(merged);
              return merged;
            });
          }
        }
      } finally {
        if (alive) setCreditsLoading(false);
      }
    }
    void loadCredits();
    return () => {
      alive = false;
    };
  }, []);

  const resumeLength = Array.from(resumeText.trim()).length;
  const alignCredits = promo?.credits?.align ?? 0;
  const reviewRemaining = typeof home?.review_remaining === "number" ? home.review_remaining : null;

  const canSubmit = useMemo(() => {
    return Boolean(
      gate &&
        resumeLength >= 50 &&
        targetRole.trim() &&
        !submitting &&
        (kind === "full" || alignCredits > 0),
    );
  }, [alignCredits, gate, kind, resumeLength, submitting, targetRole]);

  const selectTrack = (nextTrack: Track) => {
    if (nextTrack !== "professional") {
      toast(
        t(
          "The student and 0–2 year tracks are coming to Web in v1.1. Use the professional track for now.",
        ),
        "info",
      );
      return;
    }
    setTrack(nextTrack);
    try {
      window.localStorage.setItem(TRACK_KEY, nextTrack);
    } catch {
      // ignore
    }
  };

  const resetGate = useCallback(() => {
    setGate(null);
    setDirection(null);
    setSelectedDirection(null);
    setDirectionError("");
  }, []);

  async function handleFile(file: File) {
    setError("");
    setExtracting(true);
    try {
      const extracted = await extractResumeFile(file);
      setResumeText(extracted.text);
      setFileName(extracted.fileName);
      setFileSize(file.size);
      snapshotRef.current = null;
      if (extracted.warnings.length) toast(extracted.warnings[0], "info");
    } catch (extractError) {
      setError(
        extractError instanceof ResumeFileError
          ? extractError.message
          : t("We couldn't read that file. Paste the text instead."),
      );
    } finally {
      setExtracting(false);
    }
  }

  async function checkDirection(input = targetRole) {
    const value = input.trim();
    if (!value) {
      setDirectionError(t("Enter the role you are targeting."));
      return;
    }
    setCheckingDirection(true);
    setDirectionError("");
    setDirection(null);
    setSelectedDirection(null);
    setGate(null);
    try {
      const result = await directionCheck(value);
      setDirection(result);
      if (result.kind === "single" && !result.needs_choice) {
        const title = result.normalized_title || result.directions[0]?.normalized_title || value;
        setGate({ title, source: "server" });
        setTargetRole(title);
      }
    } catch (checkError) {
      setDirectionError(
        checkError instanceof ApiError
          ? checkError.status === 404
            ? t("The direction check is not available on this deployment yet. Please try again later.")
            : checkError.message
          : t("The direction check could not run. Please try again."),
      );
    } finally {
      setCheckingDirection(false);
    }
  }

  function confirmSelectedDirection() {
    if (!selectedDirection) return;
    const title = selectedDirection.normalized_title || selectedDirection.raw;
    setGate({ title, source: "choice" });
    setTargetRole(title);
    setDirectionError("");
  }

  function invalidateGate() {
    if (gate) resetGate();
  }

  function rememberReview(review: RecentReview) {
    setRecent((current) => {
      const next = [review, ...current.filter((item) => item.id !== review.id)].slice(0, 5);
      saveRecent(next);
      return next;
    });
  }

  async function getSnapshot(): Promise<string> {
    const text = resumeText.trim();
    if (snapshotRef.current && snapshotRef.current.text === text) return snapshotRef.current.id;
    setSubmitStep(t("Saving your resume snapshot…"));
    const snapshot = await createSnapshot(text, resumeLanguage);
    snapshotRef.current = { text, id: snapshot.snapshot_id };
    return snapshot.snapshot_id;
  }

  async function submitReview(idempotencyKey?: string, snapshotId?: string, confirmSimilar = false) {
    setError("");
    setVerificationIssue(false);
    if (!gate) {
      setError(t("Check the target direction before starting the review."));
      return;
    }
    if (resumeLength < 50) {
      setError(t("Add at least 50 characters of resume text first."));
      return;
    }
    if (kind === "align" && alignCredits <= 0) {
      setQuotaModal({
        title: t("No quick-alignment credits"),
        body: t(
          "Quick alignment uses an align credit. Your account currently has none. Full reviews use the free review quota, or you can redeem an invite code on the Account page.",
        ),
      });
      return;
    }

    setSubmitting(true);
    setSubmitStep(t("Preparing the review…"));
    const key = idempotencyKey || makeIdempotencyKey();
    try {
      const activeSnapshot = snapshotId || (await getSnapshot());
      setSubmitStep(t("Starting the review…"));
      const payload: CreateReviewInput = {
        snapshot_id: activeSnapshot,
        target_role: gate.title || targetRole.trim(),
        jd_text: includeJd ? jd.trim() : "",
        company_name: company.trim(),
        kind,
        report_language: reportLanguage,
        resume_language: resumeLanguage,
        output_language: resumeLanguage,
        confirm_similar: confirmSimilar,
        idempotency_key: key,
      };
      const response: CreateReviewResponse = await createReview(payload);
      if (response.requires_confirmation) {
        setPendingConfirmation({
          idempotencyKey: key,
          snapshotId: activeSnapshot,
          kind,
          message:
            response.message ||
            t(
              "This resume is very similar to a review you already ran. Running another review uses one credit.",
            ),
        });
        return;
      }
      if (!response.review_id) {
        throw new ApiError(500, "INTERNAL", t("The review was created without an id."));
      }
      rememberReview({
        id: response.review_id,
        kind,
        role: gate.title || targetRole.trim(),
        status: response.status || "queued",
        createdAt: new Date().toISOString(),
      });
      router.push(
        kind === "align"
          ? `/report?id=${encodeURIComponent(response.review_id)}&align=1`
          : `/review?id=${encodeURIComponent(response.review_id)}`,
      );
    } catch (submitError) {
      if (submitError instanceof ApiError) {
        if (submitError.code === "EMAIL_NOT_VERIFIED") {
          setVerificationIssue(true);
        } else if (submitError.code === "QUOTA_EXCEEDED" || submitError.status === 402) {
          setQuotaModal({
            title: kind === "align" ? t("No alignment credit left") : t("Review quota used"),
            body:
              submitError.message ||
              t(
                "You have used the available credits for this feature. Full reviews fall back to the free review quota; quick alignment requires an align credit.",
              ),
          });
        } else if (submitError.status === 404) {
          setError(
            t(
              "This API route is not available on the deployed backend yet. The Web client is built against the documented contract; the backend needs to be deployed.",
            ),
          );
        } else {
          setError(submitError.message);
        }
      } else {
        setError(t("The review could not start. Please try again."));
      }
    } finally {
      setSubmitting(false);
      setSubmitStep("");
    }
  }

  async function confirmSimilarity() {
    if (!pendingConfirmation) return;
    const pending = pendingConfirmation;
    setPendingConfirmation(null);
    await submitReview(pending.idempotencyKey, pending.snapshotId, true);
  }

  const trackStatus = track === "professional" ? "done" : "active";
  const directionStatus = gate ? "done" : direction ? "active" : "pending";
  const reviewStatus = gate && resumeLength >= 50 ? "active" : "pending";

  return (
    <div className="space-y-6">
      {welcome ? (
        <div className="card-surface relative overflow-hidden border-accent/15 bg-accent-soft/50 p-5 sm:p-6">
          <button
            type="button"
            onClick={() => router.replace("/app")}
            className="absolute right-4 top-4 rounded-full p-1.5 text-accent-ink/60 hover:bg-white/60 hover:text-accent-ink"
            aria-label={t("Dismiss welcome")}
          >
            <X size={16} />
          </button>
          <p className="eyebrow">{t("You're in")}</p>
          <h1 className="display mt-2 text-2xl font-semibold text-ink sm:text-3xl">
            {t("Start with one honest review.")}
          </h1>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            {t(
              "Paste a resume, pick one target direction, and let the panel read it. The first full review uses your free review quota. Your suggestions live in the editor, where every edit can be undone.",
            )}
          </p>
        </div>
      ) : (
        <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <p className="eyebrow">{t("Workspace")}</p>
            <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
              {t("Start a review.")}
            </h1>
            <p className="mt-2 max-w-xl text-sm leading-6 text-ink-mid">
              {t(
                "One resume, one target direction. We create a snapshot, validate the direction, then run the panel.",
              )}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="chip">
              <Sparkles size={13} className="text-accent" />
              {reviewRemaining === null
                ? t("Review quota")
                : t("{0} reviews left", reviewRemaining)}
            </span>
            <span className="chip">
              <Target size={13} className="text-accent" />
              {creditsLoading ? t("Loading credits…") : t("{0} align credits", alignCredits)}
            </span>
          </div>
        </div>
      )}

      {creditsError ? (
        <div className="flex items-start gap-2.5 rounded-card border border-warning/20 bg-warning-soft px-4 py-3 text-sm text-warning">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <div>
            <p className="font-semibold">{t(creditsError)}</p>
            <p className="mt-0.5 text-xs leading-5">
              {t("You can still start a full review. Quick alignment needs a credit balance.")}
            </p>
          </div>
        </div>
      ) : null}

      {recent.length ? (
        <div className="card-surface p-4 sm:p-5">
          <div className="flex items-center justify-between gap-3">
            <h2 className="text-sm font-semibold text-ink">{t("Continue a review")}</h2>
            <span className="text-[11px] text-ink-low">
              {t("This browser + your latest server review")}
            </span>
          </div>
          <div className="mt-3 grid gap-2 sm:grid-cols-2">
            {recent.map((item) => (
              <Link
                key={item.id}
                href={item.kind === "align" ? `/report?id=${encodeURIComponent(item.id)}&align=1` : `/review?id=${encodeURIComponent(item.id)}`}
                className="flex items-center justify-between gap-3 rounded-tile border border-line bg-paper px-3.5 py-3 transition hover:border-accent/30 hover:bg-accent-soft/40"
              >
                <div className="min-w-0">
                  <p className="truncate text-sm font-semibold text-ink">
                    {item.role === "Recent review" ? t("Recent review") : item.role}
                  </p>
                  <p className="mt-0.5 text-[11px] text-ink-low">
                    {item.kind === "align" ? t("Quick alignment") : t("Full review")} · {item.status}
                  </p>
                </div>
                <ArrowRight size={16} className="shrink-0 text-accent" />
              </Link>
            ))}
          </div>
        </div>
      ) : null}

      {/* Step 1: resume */}
      <section className="card-surface p-5 sm:p-6">
        <StepHeader
          step={1}
          title={t("Your resume")}
          description={t("Paste the text or upload a PDF/DOCX. Files are parsed on this device.")}
          status={resumeLength >= 50 ? "done" : "active"}
        />
        <div className="mt-4">
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              onClick={() => inputRef.current?.click()}
              loading={extracting}
              iconLeft={!extracting ? <Upload size={15} /> : undefined}
            >
              {t("Upload PDF / DOCX")}
            </Button>
            {fileName ? (
              <span className="inline-flex max-w-full items-center gap-1.5 rounded-full bg-success-soft px-2.5 py-1 text-xs text-success">
                <FileText size={13} />
                <span className="truncate">{fileName}</span>
                <span className="text-success">· {formatFileSize(fileSize)}</span>
              </span>
            ) : null}
            <span className="text-xs text-ink-low">
              {t("{0} characters", resumeLength.toLocaleString())}
            </span>
          </div>
          <input
            ref={inputRef}
            type="file"
            accept=".pdf,.docx,.txt,.md,application/pdf,application/vnd.openxmlformats-officedocument.wordprocessingml.document,text/plain"
            className="sr-only"
            onChange={(event) => {
              const file = event.target.files?.[0];
              if (file) void handleFile(file);
              event.target.value = "";
            }}
          />
          <Textarea
            value={resumeText}
            onChange={(event) => {
              setResumeText(event.target.value);
              setFileName("");
              setFileSize(0);
              snapshotRef.current = null;
            }}
            placeholder={t("Paste your full resume here…")}
            aria-label={t("Resume text")}
            className="mt-3 min-h-[260px] text-[13px] leading-6"
          />
          <p className="help">
            {t(
              "At least 50 characters. The full review works best with the complete resume, including contact details, experience, education, and skills.",
            )}
          </p>
        </div>
      </section>

      {/* Step 2: track */}
      <section className="card-surface p-5 sm:p-6">
        <StepHeader
          step={2}
          title={t("Which review standard applies?")}
          description={t("The rubric changes by career stage. This is not a cosmetic preference.")}
          status={trackStatus}
        />
        <div className="mt-4 grid gap-2 sm:grid-cols-3">
          {[
            {
              id: "student" as Track,
              title: "Student / new grad",
              body: "Courses, projects, competitions, and internships.",
              disabled: true,
            },
            {
              id: "early" as Track,
              title: "0–2 years",
              body: "Work leads; coursework fills the gaps.",
              disabled: true,
            },
            {
              id: "professional" as Track,
              title: "Professional (2+ years)",
              body: "Scope, ownership, and outcomes against the role.",
              disabled: false,
            },
          ].map((item) => {
            const active = track === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => selectTrack(item.id)}
                aria-pressed={active}
                aria-disabled={item.disabled}
                className={cn(
                  "rounded-tile border p-3.5 text-left transition",
                  active
                    ? "border-accent bg-accent-soft/60"
                    : "border-line bg-paper hover:border-accent/30",
                  item.disabled && "cursor-not-allowed opacity-60",
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[13px] font-semibold text-ink">{t(item.title)}</span>
                  {active ? <CheckCircle size={15} className="text-accent" /> : null}
                  {item.disabled ? (
                    <span className="rounded-full bg-paper-deep px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-ink-low">
                      {t("Soon")}
                    </span>
                  ) : null}
                </div>
                <p className="mt-1 text-[11px] leading-5 text-ink-low">{t(item.body)}</p>
              </button>
            );
          })}
        </div>
        <div className="mt-3 rounded-tile border border-warning/20 bg-warning-soft px-3.5 py-3">
          <p className="flex items-start gap-2 text-xs font-medium leading-5 text-warning">
            <AlertTriangle size={15} className="mt-0.5 shrink-0" />
            <span>
              {t(
                "This choice decides which review standard is used. Choosing wrong makes the whole review inaccurate.",
              )}
            </span>
          </p>
        </div>
        <p className="mt-2 text-[11px] leading-5 text-ink-low">
          {t(
            "Student and 0–2 year tracks use a separate student review service. It is not wired into Web v1 yet; professional reviews are fully available.",
          )}
        </p>
      </section>

      {/* Step 3: direction */}
      <section className="card-surface p-5 sm:p-6">
        <StepHeader
          step={3}
          title={t("Target direction")}
          description={t(
            "One feasible direction only. Multiple roles or vague inputs must be narrowed before a review.",
          )}
          status={directionStatus}
        />
        <div className="mt-4 grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
          <Field
            label={t("Target role")}
            htmlFor="target-role"
            hint={t("Example: Senior Backend Engineer, Product Manager, Data Analyst.")}
          >
            <Input
              id="target-role"
              value={targetRole}
              onChange={(event) => {
                setTargetRole(event.target.value);
                invalidateGate();
              }}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  void checkDirection();
                }
              }}
              placeholder={t("e.g. Senior Software Engineer")}
              autoComplete="off"
            />
          </Field>
          <Button
            variant="secondary"
            onClick={() => void checkDirection()}
            loading={checkingDirection}
            className="mb-[1px]"
          >
            {gate ? t("Re-check") : t("Check direction")}
          </Button>
        </div>

        {gate ? (
          <div className="mt-3 flex items-start gap-2.5 rounded-tile border border-success/20 bg-success-soft px-3.5 py-3">
            <CheckCircle size={17} className="mt-0.5 shrink-0 text-success" />
            <div>
              <p className="text-sm font-semibold text-success">
                {t("Direction confirmed: {0}", gate.title)}
              </p>
              <p className="mt-0.5 text-xs leading-5 text-success">
                {gate.source === "server"
                  ? t("The direction check resolved this to one standard role.")
                  : t("You selected one direction from the options. The review will use this title.")}
              </p>
            </div>
          </div>
        ) : null}

        {direction && !gate ? (
          <div className="mt-3 rounded-tile border border-warning/20 bg-warning-soft p-3.5">
            <p className="flex items-center gap-2 text-xs font-semibold text-warning">
              <AlertTriangle size={14} />
              {direction.kind === "multiple"
                ? t("More than one direction was detected. Pick exactly one.")
                : direction.kind === "unclear"
                  ? t("This direction is not specific enough. Pick one or rephrase it.")
                  : t("This does not resolve to a job direction. Rephrase it or pick one.")}
            </p>
            {direction.note ? (
              <p className="mt-1 text-[11px] leading-5 text-warning">{direction.note}</p>
            ) : null}

            {direction.directions.length ? (
              <div className="mt-3 space-y-2">
                {direction.directions.map((item, index) => (
                  <label
                    key={`${item.normalized_title}-${index}`}
                    className={cn(
                      "flex cursor-pointer items-start gap-2.5 rounded-tile border bg-white px-3 py-2.5 transition",
                      selectedDirection?.normalized_title === item.normalized_title
                        ? "border-accent bg-accent-soft/40"
                        : "border-line hover:border-accent/30",
                    )}
                  >
                    <input
                      type="radio"
                      name="direction-choice"
                      checked={selectedDirection?.normalized_title === item.normalized_title}
                      onChange={() => setSelectedDirection(item)}
                      className="mt-0.5 h-4 w-4 border-line-strong text-accent focus:ring-accent"
                    />
                    <span className="min-w-0 flex-1">
                      <span className="block text-[13px] font-semibold text-ink">
                        {item.normalized_title || item.raw}
                      </span>
                      <span className="mt-0.5 block text-[11px] text-ink-low">
                        {t(
                          "“{0}” · {1} · {2} confidence",
                          item.raw,
                          item.level,
                          item.confidence,
                        )}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            ) : (
              <div className="mt-3">
                <p className="text-[11px] font-semibold uppercase tracking-wide text-warning">
                  {t("Common directions")}
                </p>
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {FALLBACK_ROLES.map((role) => (
                    <button
                      key={role}
                      type="button"
                      onClick={() => {
                        setTargetRole(role);
                        void checkDirection(role);
                      }}
                      className="rounded-full border border-line bg-white px-2.5 py-1 text-xs font-medium text-ink-mid hover:border-accent hover:text-accent"
                    >
                      {t(role)}
                    </button>
                  ))}
                </div>
              </div>
            )}

            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                onClick={confirmSelectedDirection}
                disabled={!selectedDirection}
                iconRight={<ArrowRight size={14} />}
              >
                {t("Use the selected direction")}
              </Button>
              <span className="text-[11px] text-warning">
                {t("One role only. “Engineer or PM” is not a direction.")}
              </span>
            </div>
          </div>
        ) : null}

        {directionError ? (
          <div className="mt-3 flex items-start gap-2.5 rounded-tile border border-danger/20 bg-danger-soft px-3.5 py-3 text-sm text-danger" role="alert">
            <AlertTriangle size={16} className="mt-0.5 shrink-0" />
            <p>{directionError}</p>
          </div>
        ) : null}

        {!gate && !direction && !directionError ? (
          <div className="mt-3 rounded-tile border border-line bg-paper px-3.5 py-3">
            <p className="flex items-start gap-2 text-xs leading-5 text-ink-mid">
              <Info size={15} className="mt-0.5 shrink-0 text-accent" />
              {t(
                "The review will not start until this passes. A multi-direction or gibberish input is a hard gate — not a warning.",
              )}
            </p>
          </div>
        ) : null}
      </section>

      {/* Step 4: review settings */}
      <section className="card-surface p-5 sm:p-6">
        <StepHeader
          step={4}
          title={t("Review setup")}
          description={t(
            "Full review for the panel report and editor; quick alignment for a JD coverage read.",
          )}
          status={reviewStatus}
        />
        <div className="mt-4 grid gap-2 sm:grid-cols-2">
          <button
            type="button"
            onClick={() => setKind("full")}
            className={cn(
              "rounded-tile border p-3.5 text-left transition",
              kind === "full" ? "border-accent bg-accent-soft/60" : "border-line bg-paper hover:border-accent/30",
            )}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-semibold text-ink">{t("Full review")}</span>
              {kind === "full" ? <CheckCircle size={15} className="text-accent" /> : null}
            </div>
            <p className="mt-1 text-[11px] leading-5 text-ink-low">
              {t(
                "Five-seat panel report, evidence findings, scorecard, and the three-pane editor. Uses the full-review quota.",
              )}
            </p>
          </button>
          <button
            type="button"
            onClick={() => setKind("align")}
            disabled={alignCredits <= 0}
            className={cn(
              "rounded-tile border p-3.5 text-left transition disabled:cursor-not-allowed disabled:opacity-60",
              kind === "align" ? "border-accent bg-accent-soft/60" : "border-line bg-paper hover:border-accent/30",
            )}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-semibold text-ink">{t("Quick alignment")}</span>
              {kind === "align" ? (
                <CheckCircle size={15} className="text-accent" />
              ) : (
                <span className="rounded-full bg-paper-deep px-2 py-0.5 text-[10px] font-semibold text-ink-low">
                  {t("{0} credits", alignCredits)}
                </span>
              )}
            </div>
            <p className="mt-1 text-[11px] leading-5 text-ink-low">
              {alignCredits <= 0
                ? t(
                    "Paste a JD and see coverage plus the top gaps. Uses one align credit. None available right now.",
                  )
                : t("Paste a JD and see coverage plus the top gaps. Uses one align credit.")}
            </p>
          </button>
        </div>

        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <Field label={t("Company")} htmlFor="company" optional>
            <Input
              id="company"
              value={company}
              onChange={(event) => setCompany(event.target.value)}
              placeholder={t("e.g. Stripe")}
            />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label={t("Report language")} htmlFor="report-language">
              <Select
                id="report-language"
                value={reportLanguage}
                onChange={(event) => setReportLanguage(event.target.value as "en" | "zh")}
              >
                <option value="en">{t("English")}</option>
                <option value="zh">{t("Chinese")}</option>
              </Select>
            </Field>
            <Field label={t("Resume language")} htmlFor="resume-language">
              <Select
                id="resume-language"
                value={resumeLanguage}
                onChange={(event) => setResumeLanguage(event.target.value as "en" | "zh")}
              >
                <option value="en">{t("English")}</option>
                <option value="zh">{t("Chinese")}</option>
              </Select>
            </Field>
          </div>
        </div>

        <div className="mt-4 rounded-card border border-line bg-paper p-4">
          <label className="flex cursor-pointer items-start gap-3">
            <input
              type="checkbox"
              checked={includeJd}
              onChange={(event) => setIncludeJd(event.target.checked)}
              className="mt-0.5 h-4 w-4 rounded border-line-strong text-accent focus:ring-accent"
            />
            <span>
              <span className="block text-sm font-semibold text-ink">
                {t("Add the job description")}
              </span>
              <span className="mt-0.5 block text-xs leading-5 text-ink-low">
                {t("Strongly recommended for a full review and required for a useful quick alignment.")}
              </span>
            </span>
          </label>
          {includeJd ? (
            <Textarea
              value={jd}
              onChange={(event) => setJd(event.target.value)}
              placeholder={t("Paste the job description here…")}
              aria-label={t("Job description")}
              className="mt-3 min-h-[150px] bg-white text-[13px]"
            />
          ) : null}
        </div>
      </section>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      {verificationIssue ? (
        <div className="rounded-card border border-warning/20 bg-warning-soft px-4 py-3 text-sm text-warning">
          <p className="font-semibold">{t("The API did not recognize your verified email.")}</p>
          <p className="mt-1 text-xs leading-5">
            {t(
              "This is a server-session bug in the current backend build: the access-token lookup does not load the verification timestamp. Your account is verified, but review creation is blocked until the backend is updated. Please email",
            )}{" "}
            <a href="mailto:support@notetooffer.com" className="font-semibold underline">
              support@notetooffer.com
            </a>{" "}
            {t("and include the time you saw this.")}
          </p>
          <Button
            variant="secondary"
            size="sm"
            className="mt-3"
            onClick={() => {
              setVerificationIssue(false);
              router.push("/account");
            }}
          >
            {t("Open account")}
          </Button>
        </div>
      ) : null}

      <div className="flex flex-col gap-3 rounded-card border border-line bg-white p-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="text-xs leading-5 text-ink-low">
          {gate ? (
            <span className="inline-flex items-center gap-1.5 font-medium text-success">
              <CheckCircle size={14} />{" "}
              {t(
                kind === "align" ? "Quick alignment ready · {0}" : "Full review ready · {0}",
                gate.title,
              )}
            </span>
          ) : (
            <span className="inline-flex items-center gap-1.5">
              <Lock size={14} /> {t("Direction gate not passed yet")}
            </span>
          )}
          <p className="mt-1">
            {kind === "align"
              ? t("Uses 1 align credit. Full review quota is untouched.")
              : t("Uses 1 full review from your quota. Failed reviews are refunded by the server.")}
          </p>
        </div>
        <Button
          onClick={() => void submitReview()}
          disabled={!canSubmit}
          loading={submitting}
          size="lg"
          iconRight={!submitting ? <ArrowRight size={17} /> : undefined}
        >
          {submitting
            ? submitStep || t("Starting…")
            : kind === "align"
              ? t("Start quick alignment")
              : t("Start full review")}
        </Button>
      </div>

      <Modal
        open={Boolean(pendingConfirmation)}
        onClose={() => setPendingConfirmation(null)}
        title={t("A similar review already exists")}
        description={pendingConfirmation?.message}
        footer={
          <>
            <Button variant="secondary" onClick={() => setPendingConfirmation(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void confirmSimilarity()} loading={submitting}>
              {t("Run anyway")}
            </Button>
          </>
        }
      >
        <p className="text-sm leading-6 text-ink-mid">
          {t(
            "Reusing the same idempotency key confirms this run and prevents a duplicate charge. If you cancel, no review is created.",
          )}
        </p>
      </Modal>

      <Modal
        open={Boolean(quotaModal)}
        onClose={() => setQuotaModal(null)}
        title={quotaModal?.title || t("Quota")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setQuotaModal(null)}>
              {t("Close")}
            </Button>
            <ButtonLink href="/account" variant="primary">
              {t("Account & credits")}
            </ButtonLink>
          </>
        }
      >
        <p className="text-sm leading-6 text-ink-mid">{quotaModal?.body}</p>
      </Modal>
    </div>
  );
}
