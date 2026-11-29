"use client";

import { useMemo, useRef, useState } from "react";
import Link from "next/link";
import { quickCheck, ApiError } from "@/lib/api";
import type { QuickCheckResult } from "@/lib/types";
import { extractResumeFile, formatFileSize, MAX_RESUME_FILE_BYTES, ResumeFileError } from "@/lib/extract";
import { cn } from "@/lib/cn";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { ScoreRing, scoreTone } from "@/components/score-ring";
import { Turnstile, turnstileEnabled } from "@/components/auth/turnstile";
import { currentTurnstileToken } from "@/lib/turnstile-token";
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

const SAMPLE_RESUME = `Alex Chen
San Francisco, CA | alex.chen@example.com | (415) 555-0123

EXPERIENCE
Software Engineer, Acme Corp (2021 - 2024)
- Built a payment reconciliation service processing 50,000 transactions daily, reducing failures from 2% to 0.5%
- Led migration of the reporting pipeline to Python and SQL, cutting runtime by 40%
- Partnered with product and design to launch three customer-facing features

EDUCATION
B.S. Computer Science, University of California (2017 - 2021)

SKILLS
Python, SQL, JavaScript, React, AWS, Docker, data analysis`;

interface FileState {
  name: string;
  size: number;
  pages?: number;
  warnings: string[];
}

function collectIssues(result: QuickCheckResult): Array<{ severity: "warning" | "error"; text: string }> {
  const issues: Array<{ severity: "warning" | "error"; text: string }> = [];
  for (const issue of result.structure?.issues || []) {
    issues.push({ severity: "error", text: issue });
  }
  for (const warning of result.parse?.warnings || []) {
    issues.push({ severity: "warning", text: warning });
  }
  const seen = new Set<string>();
  return issues.filter((issue) => {
    if (seen.has(issue.text)) return false;
    seen.add(issue.text);
    return true;
  });
}

export function QuickCheckClient() {
  const { t } = useI18n();
  const [mode, setMode] = useState<"paste" | "upload">("paste");
  const [resumeText, setResumeText] = useState("");
  const [jd, setJd] = useState("");
  const [includeJd, setIncludeJd] = useState(false);
  const [fileState, setFileState] = useState<FileState | null>(null);
  const [extracting, setExtracting] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<QuickCheckResult | null>(null);
  const [turnstileToken, setTurnstileToken] = useState("");
  const [turnstileReset, setTurnstileReset] = useState(0);
  const [dragging, setDragging] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const resultRef = useRef<HTMLDivElement>(null);

  const charCount = Array.from(resumeText).length;
  const issueList = useMemo(() => (result ? collectIssues(result) : []), [result]);
  const tone = result ? scoreTone(result.score) : null;
  const hasJd = includeJd && jd.trim().length > 0;

  async function handleFile(file: File) {
    setError("");
    if (file.size > MAX_RESUME_FILE_BYTES) {
      setError("Files must be 5 MB or smaller.");
      return;
    }
    setExtracting(true);
    setResult(null);
    try {
      const extracted = await extractResumeFile(file);
      setResumeText(extracted.text);
      setFileState({
        name: extracted.fileName,
        size: file.size,
        pages: extracted.pages,
        warnings: extracted.warnings,
      });
      setMode("upload");
    } catch (extractError) {
      setFileState(null);
      setError(
        extractError instanceof ResumeFileError
          ? extractError.message
          : "We couldn't read that file. Try another PDF/DOCX or paste the text.",
      );
    } finally {
      setExtracting(false);
    }
  }

  function resetCheck() {
    setResult(null);
    setError("");
    setTurnstileToken("");
    setTurnstileReset((value) => value + 1);
  }

  async function submit() {
    setError("");
    const length = Array.from(resumeText.trim()).length;
    if (length < 80) {
      setError("Add at least 80 characters of resume text — a full resume works best.");
      return;
    }
    const token = currentTurnstileToken(turnstileToken);
    if (turnstileEnabled() && !token) {
      setError("Complete the human check before running the resume check.");
      return;
    }
    setSubmitting(true);
    setResult(null);
    try {
      const checked = await quickCheck({
        resumeText: resumeText.trim(),
        jd: includeJd ? jd.trim() : "",
        cfToken: token,
      });
      setResult(checked);
      window.setTimeout(() => {
        resultRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
      }, 80);
    } catch (submitError) {
      if (submitError instanceof ApiError) {
        if (submitError.status === 429) {
          setError("Too many checks from this network. Wait a few minutes and try again.");
        } else if (submitError.status === 403) {
          setError("The human check could not be verified. Please refresh and try again.");
        } else {
          setError(submitError.message);
        }
      } else {
        setError("The check could not finish. Please try again.");
      }
      setTurnstileToken("");
      setTurnstileReset((value) => value + 1);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="grid gap-8 lg:grid-cols-[1.05fr_0.95fr] lg:items-start">
      <div className="card-surface p-5 sm:p-7">
        <div
          className="inline-flex rounded-full border border-line bg-paper p-1"
          role="tablist"
          aria-label={t("Resume input method")}
        >
          {(["paste", "upload"] as const).map((item) => (
            <button
              key={item}
              type="button"
              role="tab"
              aria-selected={mode === item}
              onClick={() => setMode(item)}
              className={cn(
                "rounded-full px-4 py-2 text-xs font-semibold transition",
                mode === item ? "bg-white text-ink shadow-card" : "text-ink-low hover:text-ink",
              )}
            >
              {item === "paste" ? t("Paste text") : t("Upload file")}
            </button>
          ))}
        </div>

        <div className="mt-6">
          {mode === "upload" ? (
            <div>
              <div
                role="button"
                tabIndex={0}
                onClick={() => inputRef.current?.click()}
                onKeyDown={(event) => {
                  if (event.key === "Enter" || event.key === " ") inputRef.current?.click();
                }}
                onDragOver={(event) => {
                  event.preventDefault();
                  setDragging(true);
                }}
                onDragLeave={() => setDragging(false)}
                onDrop={(event) => {
                  event.preventDefault();
                  setDragging(false);
                  const file = event.dataTransfer.files?.[0];
                  if (file) void handleFile(file);
                }}
                className={cn(
                  "flex cursor-pointer flex-col items-center justify-center rounded-card border-2 border-dashed px-6 py-10 text-center transition",
                  dragging
                    ? "border-accent bg-accent-soft"
                    : "border-line-strong bg-paper hover:border-accent/60 hover:bg-accent-soft/40",
                )}
              >
                {extracting ? (
                  <>
                    <Spinner size={24} className="text-accent" />
                    <p className="mt-3 text-sm font-semibold text-ink">{t("Reading your file…")}</p>
                    <p className="mt-1 text-xs text-ink-low">{t("This happens on your device.")}</p>
                  </>
                ) : (
                  <>
                    <span className="flex h-12 w-12 items-center justify-center rounded-full bg-white text-accent shadow-card">
                      <Upload size={21} />
                    </span>
                    <p className="mt-4 text-sm font-semibold text-ink">
                      {t("Drop a PDF or DOCX here, or choose a file")}
                    </p>
                    <p className="mt-1 text-xs text-ink-low">{t("Up to 5 MB · parsed in your browser")}</p>
                  </>
                )}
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

              {fileState ? (
                <div className="mt-3 flex items-start gap-3 rounded-tile border border-line bg-white p-3">
                  <span className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-tile bg-success-soft text-success">
                    <FileText size={17} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-semibold text-ink">{fileState.name}</p>
                    <p className="mt-0.5 text-xs text-ink-low">
                      {formatFileSize(fileState.size)}
                      {fileState.pages
                        ? ` · ${t(fileState.pages === 1 ? "{0} page" : "{0} pages", fileState.pages)}`
                        : ""}
                      {" · "}
                      {t("{0} characters extracted", charCount.toLocaleString())}
                    </p>
                    {fileState.warnings.map((warning) => (
                      <p key={warning} className="mt-1 text-xs text-warning">
                        {t(warning)}
                      </p>
                    ))}
                  </div>
                  <button
                    type="button"
                    onClick={() => {
                      setFileState(null);
                      setResumeText("");
                    }}
                    className="rounded-full p-1.5 text-ink-faint hover:bg-paper-sunk hover:text-ink"
                    aria-label={t("Remove file")}
                  >
                    <X size={15} />
                  </button>
                </div>
              ) : null}

              <details className="mt-4">
                <summary className="cursor-pointer text-xs font-medium text-ink-low hover:text-ink">
                  {t("Or paste the text instead")}
                </summary>
                <div className="mt-3">
                  <Textarea
                    value={resumeText}
                    onChange={(event) => setResumeText(event.target.value)}
                    placeholder={t("Paste the full resume text here…")}
                    aria-label={t("Resume text")}
                    className="min-h-[220px] text-[13px]"
                  />
                </div>
              </details>
            </div>
          ) : (
            <Field
              label={t("Resume text")}
              hint={t("Paste the full resume. We check the text, not the design file.")}
            >
              <Textarea
                value={resumeText}
                onChange={(event) => {
                  setResumeText(event.target.value);
                  setFileState(null);
                }}
                placeholder={t(
                  "Paste your resume here — experience, education, skills, and the bullets you already have.",
                )}
                aria-label={t("Resume text")}
                className="min-h-[280px] text-[13px] leading-6"
              />
              <div className="mt-1.5 flex items-center justify-between gap-3">
                <span className="text-xs text-ink-low">
                  {charCount < 80
                    ? t("At least 80 characters ({0}/80)", charCount)
                    : t("{0} characters", charCount.toLocaleString())}
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setResumeText(SAMPLE_RESUME);
                    setFileState(null);
                    setResult(null);
                  }}
                  className="text-xs font-medium text-accent hover:underline"
                >
                  {t("Use a sample resume")}
                </button>
              </div>
            </Field>
          )}
        </div>

        <div className="mt-6 rounded-card border border-line bg-paper p-4">
          <label className="flex cursor-pointer items-start gap-3">
            <input
              type="checkbox"
              checked={includeJd}
              onChange={(event) => setIncludeJd(event.target.checked)}
              className="mt-0.5 h-4 w-4 rounded border-line-strong text-accent focus:ring-accent"
            />
            <span>
              <span className="block text-sm font-semibold text-ink">
                {t("Add a job description")}
                <span className="ml-2 rounded-full bg-accent-soft px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-accent">
                  {t("Recommended")}
                </span>
              </span>
              <span className="mt-0.5 block text-xs leading-5 text-ink-low">
                {t(
                  "We extract the important terms and show your keyword coverage. Without a JD, the score uses structure and bullet quality only.",
                )}
              </span>
            </span>
          </label>
          {includeJd ? (
            <div className="mt-3">
              <Textarea
                value={jd}
                onChange={(event) => setJd(event.target.value)}
                placeholder={t("Paste the job description here…")}
                aria-label={t("Job description")}
                className="min-h-[150px] bg-white text-[13px]"
              />
              <p className="mt-1 text-xs text-ink-low">
                {t("{0} characters", Array.from(jd).length.toLocaleString())}
              </p>
            </div>
          ) : null}
        </div>

        {error ? (
          <div className="mt-4 flex items-start gap-2.5 rounded-tile border border-danger/20 bg-danger-soft px-3.5 py-3 text-sm text-danger" role="alert">
            <AlertTriangle size={17} className="mt-0.5 shrink-0" />
            <p>{t(error)}</p>
          </div>
        ) : null}

        <div className="mt-5">
          <Turnstile
            onToken={(token) => {
              setTurnstileToken(token);
              if (token) setError("");
            }}
            resetKey={turnstileReset}
          />
          <Button
            onClick={() => void submit()}
            loading={submitting}
            size="lg"
            fullWidth
            iconLeft={!submitting ? <Sparkles size={17} /> : undefined}
            iconRight={!submitting ? <ArrowRight size={17} /> : undefined}
          >
            {submitting ? t("Checking your resume…") : t("Run the free check")}
          </Button>
          <p className="mt-3 flex items-start justify-center gap-1.5 text-center text-[11px] leading-5 text-ink-low">
            <Lock size={12} className="mt-0.5 shrink-0" />
            {t("Anonymous text is not stored. PDF/DOCX text is extracted on this device.")}
          </p>
        </div>
      </div>

      <div ref={resultRef} className="scroll-mt-24 lg:sticky lg:top-24" aria-live="polite">
        {result ? (
          <QuickCheckResultCard result={result} issues={issueList} hasJd={hasJd} onReset={resetCheck} />
        ) : (
          <EmptyResult />
        )}
      </div>
    </div>
  );
}

function EmptyResult() {
  const { t } = useI18n();

  return (
    <div className="card-surface p-6 sm:p-7">
      <div className="flex items-center gap-2 text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">
        <Target size={14} className="text-accent" />
        {t("What you get")}
      </div>
      <h2 className="display mt-4 text-2xl font-semibold leading-tight text-ink">
        {t("A plain-language screen in seconds.")}
      </h2>
      <p className="mt-2 text-sm leading-6 text-ink-mid">
        {t(
          "No account, no model call, and no upload of your file. Just the checks that most often decide whether a resume survives the first scan.",
        )}
      </p>
      <ul className="mt-5 space-y-3">
        {[
          ["Parseability", "Will an ATS read the sections in the right order?"],
          ["Structure", "Standard headings, dates, bullet length, and contact details."],
          ["Keyword coverage", "When you add a JD, the terms you are missing."],
          ["Top 3 fixes", "The highest-leverage edits to make first."],
        ].map(([title, body]) => (
          <li key={title} className="flex gap-3">
            <span className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-success-soft text-success">
              <Check size={12} />
            </span>
            <div>
              <p className="text-sm font-semibold text-ink">{t(title)}</p>
              <p className="text-xs leading-5 text-ink-low">{t(body)}</p>
            </div>
          </li>
        ))}
      </ul>
      <div className="mt-6 rounded-card border border-line bg-paper p-4">
        <p className="flex items-center gap-2 text-xs font-semibold text-ink">
          <Info size={14} className="text-accent" />
          {t("Rule-based, not a hiring decision")}
        </p>
        <p className="mt-1.5 text-xs leading-5 text-ink-low">
          {t(
            "This check measures parseability, structure, and keyword coverage. The full review adds the five-seat panel, evidence findings, and the editable rewrite plan.",
          )}
        </p>
      </div>
    </div>
  );
}

function QuickCheckResultCard({
  result,
  issues,
  hasJd,
  onReset,
}: {
  result: QuickCheckResult;
  issues: Array<{ severity: "warning" | "error"; text: string }>;
  hasJd: boolean;
  onReset: () => void;
}) {
  const { t } = useI18n();
  const tone = scoreTone(result.score);
  const coverage = Math.round((result.keywords?.coverage || 0) * 100);
  const missing = result.keywords?.missing_top || [];
  const topIssues = issues.slice(0, 3);

  return (
    <div className="card-surface overflow-hidden">
      <div className="flex items-center justify-between border-b border-line px-5 py-3.5">
        <p className="flex items-center gap-2 text-xs font-semibold text-ink">
          <Sparkles size={14} className="text-accent" />
          {t("Your anonymous screening")}
        </p>
        <button type="button" onClick={onReset} className="text-xs font-medium text-accent hover:underline">
          {t("Run another")}
        </button>
      </div>

      <div className="p-5 sm:p-6">
        <div className="flex flex-wrap items-center gap-5">
          <ScoreRing score={result.score} size={120} showBand />
          <div className="min-w-0 flex-1">
            <p className={`text-sm font-semibold ${tone.text}`}>{t(tone.band)}</p>
            <p className="mt-1 text-sm leading-6 text-ink-mid">{t(tone.description)}</p>
            <div className="mt-3 flex flex-wrap gap-2 text-[11px] text-ink-low">
              {result.parse?.words ? (
                <span className="chip">{t("{0} words", result.parse.words.toLocaleString())}</span>
              ) : null}
              {typeof result.parse?.pages === "number" ? (
                <span className="chip">
                  {t(result.parse.pages === 1 ? "{0} page" : "{0} pages", result.parse.pages)}
                </span>
              ) : null}
              {typeof result.structure?.bullets === "number" ? (
                <span className="chip">{t("{0} bullets", result.structure.bullets)}</span>
              ) : null}
              <span className="chip">
                {t("{0} standard sections", result.structure?.sections_found ?? 0)}
              </span>
            </div>
          </div>
        </div>

        <div className="mt-6">
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold text-ink">
              {topIssues.length ? t("Fix these first") : t("No structural blockers found")}
            </h3>
            <span className="text-[11px] text-ink-low">
              {topIssues.length
                ? t(issues.length === 1 ? "{0} issue detected" : "{0} issues detected", issues.length)
                : t("Keep going")}
            </span>
          </div>
          {topIssues.length ? (
            <ul className="mt-3 space-y-2.5">
              {topIssues.map((issue, index) => (
                <li key={`${issue.text}-${index}`} className="flex gap-2.5">
                  <span
                    className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full ${
                      issue.severity === "error" ? "bg-danger-soft text-danger" : "bg-warning-soft text-warning"
                    }`}
                  >
                    <AlertTriangle size={12} />
                  </span>
                  <p className="text-[13px] leading-6 text-ink-mid">{issue.text}</p>
                </li>
              ))}
            </ul>
          ) : (
            <div className="mt-3 flex gap-2.5 rounded-tile border border-success/15 bg-success-soft px-3 py-2.5">
              <CheckCircle size={16} className="mt-0.5 shrink-0 text-success" />
              <p className="text-[13px] leading-5 text-success">
                {t(
                  "The parser and structure checks passed. Add a job description to test keyword coverage — that is where most tailored applications still lose points.",
                )}
              </p>
            </div>
          )}
        </div>

        {hasJd ? (
          <div className="mt-6 border-t border-line pt-5">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-semibold text-ink">{t("Keyword coverage")}</h3>
              <span className={`text-sm font-semibold ${coverage >= 60 ? "text-success" : coverage >= 35 ? "text-accent" : "text-danger"}`}>
                {coverage}%
              </span>
            </div>
            <div className="mt-2 h-2 overflow-hidden rounded-full bg-paper-deep">
              <div
                className={`h-full rounded-full ${coverage >= 60 ? "bg-success" : coverage >= 35 ? "bg-accent" : "bg-danger"}`}
                style={{ width: `${Math.max(2, coverage)}%` }}
              />
            </div>
            {missing.length ? (
              <>
                <p className="mt-3 text-[11px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                  {t("Missing from your resume")}
                </p>
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {missing.map((term) => (
                    <span key={term} className="chip border-warning/20 bg-warning-soft text-warning">
                      {term}
                    </span>
                  ))}
                </div>
                <p className="mt-2 text-[11px] leading-5 text-ink-low">
                  {t(
                    "Only add a term where you have real evidence. The full review shows where it is already supported.",
                  )}
                </p>
              </>
            ) : (
              <p className="mt-2 flex items-center gap-1.5 text-[13px] text-success">
                <Check size={14} /> {t("Every extracted keyword appears in the resume.")}
              </p>
            )}
          </div>
        ) : (
          <div className="mt-6 border-t border-line pt-5">
            <p className="flex items-start gap-2 text-[13px] leading-6 text-ink-mid">
              <Target size={15} className="mt-1 shrink-0 text-accent" />
              {t(
                "Add the job description next time to see keyword coverage and the terms your resume is missing.",
              )}
            </p>
          </div>
        )}

        <div className="mt-6 rounded-card border border-accent/15 bg-accent-soft/60 p-4">
          <p className="text-sm font-semibold text-accent-ink">{t("This is the screen, not the review.")}</p>
          <p className="mt-1 text-xs leading-5 text-accent-ink">
            {t(
              "A free account unlocks the five-seat review, evidence findings, keyword plan, and the three-pane editor.",
            )}
          </p>
          <ButtonLink
            href="/register"
            variant="primary"
            fullWidth
            className="mt-3"
            iconRight={<ArrowRight size={16} />}
          >
            {t("Go deeper — create a free account")}
          </ButtonLink>
          <p className="mt-2 text-center text-[11px] text-accent-ink">
            {t("Already have an account?")}{" "}
            <Link href="/login" className="font-semibold underline underline-offset-2">
              {t("Sign in")}
            </Link>
          </p>
        </div>
      </div>
    </div>
  );
}
