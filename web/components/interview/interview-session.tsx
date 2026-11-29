"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Textarea } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import {
  ApiError,
  answerInterview,
  fetchInterviewReport,
  finishInterview,
  getInterviewSession,
} from "@/lib/api";
import type {
  InterviewAnswer,
  InterviewDimension,
  InterviewProgress,
  InterviewQuestion,
  InterviewReport,
  InterviewSession,
} from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  CheckCircle,
  Info,
  Lock,
  Quote,
  Sparkles,
  Target,
} from "@/components/icons";

interface Turn {
  question: string;
  answer: string;
}

function scoreLabel(value: unknown): string {
  return typeof value === "number" && Number.isFinite(value) ? String(Math.round(value * 10) / 10) : "—";
}

function pressureText(value: unknown): string {
  if (!value || typeof value !== "object") return "";
  const record = value as Record<string, unknown>;
  const label = record.label || record.level || record.band;
  return typeof label === "string" ? label : "";
}

export function InterviewSessionView() {
  const searchParams = useSearchParams();
  const id = searchParams.get("id");
  const reportRequested = searchParams.get("report") === "1";
  const { t } = useI18n();
  const { toast } = useToast();

  const [session, setSession] = useState<InterviewSession | null>(null);
  const [question, setQuestion] = useState<InterviewQuestion | null>(null);
  const [progress, setProgress] = useState<InterviewProgress | null>(null);
  const [report, setReport] = useState<InterviewReport | null>(null);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [answer, setAnswer] = useState("");
  const [remaining, setRemaining] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const [error, setError] = useState("");

  const loadReport = useCallback(async () => {
    if (!id) return;
    try {
      const result = await fetchInterviewReport(id);
      setReport(result);
    } catch (reportError) {
      setError(
        reportError instanceof ApiError
          ? reportError.message
          : t("The report could not be loaded."),
      );
    }
  }, [id]);

  const load = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    setError("");
    try {
      const data = await getInterviewSession(id);
      const nextSession =
        (data.session as InterviewSession | undefined) ||
        (data as unknown as InterviewSession);
      setSession(nextSession);
      setQuestion((data.question as InterviewQuestion | undefined) || null);
      setProgress((data.progress as InterviewProgress | undefined) || null);
      const includedQuestions = (data.questions as InterviewQuestion[] | undefined) || [];
      if (includedQuestions.length) setQuestion(includedQuestions[0]);
      if (typeof nextSession.remaining_sec === "number") setRemaining(nextSession.remaining_sec);
      if (reportRequested || nextSession.has_report || nextSession.state === "reported") {
        await loadReport();
      }
    } catch (loadError) {
      setError(
        loadError instanceof ApiError
          ? loadError.status === 404
            ? t("This interview session was not found.")
            : loadError.message
          : t("The interview could not be loaded."),
      );
    } finally {
      setLoading(false);
    }
  }, [id, loadReport, reportRequested]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (remaining === null || report) return;
    if (remaining <= 0) return;
    const timer = window.setInterval(() => {
      setRemaining((value) => (value === null ? null : Math.max(0, value - 1)));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [remaining, report]);

  async function submitAnswer() {
    if (!id || !question?.question) return;
    const text = answer.trim();
    if (text.length < 2) {
      setError(t("Write at least a sentence before submitting."));
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      const result = await answerInterview(id, text);
      setTurns((current) => [
        ...current,
        { question: question.question || "", answer: text },
      ]);
      setAnswer("");
      if (result.progress) setProgress(result.progress);
      if (result.question?.question) {
        setQuestion(result.question);
      } else {
        setQuestion(null);
      }
      if (result.next === "done") {
        setQuestion((current) => current);
      }
    } catch (answerError) {
      setError(
        answerError instanceof ApiError ? answerError.message : t("The answer could not be submitted."),
      );
    } finally {
      setSubmitting(false);
    }
  }

  async function finish() {
    if (!id) return;
    setFinishing(true);
    setError("");
    try {
      const result = await finishInterview(id, "completed");
      setReport(result);
      toast(t("Interview finished. Report ready."), "success");
    } catch (finishError) {
      setError(
        finishError instanceof ApiError ? finishError.message : t("The interview could not be finished."),
      );
    } finally {
      setFinishing(false);
    }
  }

  if (!id) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-warning" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("No interview selected")}</h1>
        <p className="mt-2 text-sm text-ink-mid">{t("Start a session from the interview page.")}</p>
        <ButtonLink href="/interview" variant="primary" className="mt-5">
          {t("Interview home")}
        </ButtonLink>
      </div>
    );
  }

  if (loading) {
    return (
      <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
        <Spinner /> {t("Loading interview…")}
      </div>
    );
  }

  if (error && !session) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-danger" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("We couldn't open this interview")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">{error}</p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <Button variant="secondary" onClick={() => void load()}>
            {t("Try again")}
          </Button>
          <ButtonLink href="/interview" variant="primary">
            {t("Interview home")}
          </ButtonLink>
        </div>
      </div>
    );
  }

  if (report) {
    return (
      <InterviewReportView
        report={report}
        onNew={() => {
          window.location.href = "/interview";
        }}
      />
    );
  }

  const answered = progress?.answered ?? 0;
  const total = progress?.total ?? session?.planned_questions ?? session?.q_total ?? 0;
  const progressPct = total ? Math.min(100, Math.round((answered / total) * 100)) : 0;

  return (
    <div className="mx-auto max-w-4xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <Link href="/interview" className="inline-flex items-center gap-1 text-xs font-medium text-ink-low hover:text-ink">
            <ArrowLeft size={14} /> {t("Interview home")}
          </Link>
          <h1 className="display mt-2 text-2xl font-semibold text-ink">
            {String(session?.round || t("Interview"))} · {String(session?.mode || "drill")}
          </h1>
          <p className="mt-1 text-xs text-ink-low">
            {String(session?.seat_name || session?.main_interviewer || t("Interviewer"))}
            {" · "}
            {t("text only · no audio")}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {remaining !== null ? (
            <span className={`chip ${remaining < 60 ? "border-danger/20 bg-danger-soft text-danger" : ""}`}>
              {t("{0}:{1} left", Math.floor(remaining / 60), String(remaining % 60).padStart(2, "0"))}
            </span>
          ) : null}
          <span className="chip">
            <Target size={13} /> {t("{0}/{1} answered", answered, total || "—")}
          </span>
          <Button variant="secondary" size="sm" onClick={() => void finish()} loading={finishing}>
            {t("Finish & report")}
          </Button>
        </div>
      </div>

      <div className="h-1.5 overflow-hidden rounded-full bg-paper-deep">
        <div className="h-full rounded-full bg-accent transition-all" style={{ width: `${progressPct}%` }} />
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      {turns.length ? (
        <div className="card-surface p-4">
          <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Transcript")}</p>
          <ul className="mt-2 space-y-3">
            {turns.map((turn, index) => (
              <li key={`${turn.question}-${index}`} className="rounded-tile border border-line bg-paper px-3 py-2.5">
                <p className="text-[11px] font-semibold text-ink">{t("Q: {0}", turn.question)}</p>
                <p className="mt-1 text-[12px] leading-5 text-ink-mid">{t("A: {0}", turn.answer)}</p>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {question?.question ? (
        <div className="card-surface overflow-hidden">
          <div className="border-b border-line bg-paper px-5 py-3">
            <p className="flex items-center gap-2 text-[11px] font-semibold uppercase tracking-[0.12em] text-ink-low">
              <Quote size={13} className="text-accent" />
              {t("Question {0}", answered + 1)}
              {question.intent ? <span className="text-ink-faint">· {question.intent}</span> : null}
            </p>
          </div>
          <div className="p-5 sm:p-6">
            <p className="display text-xl font-semibold leading-8 text-ink">{question.question}</p>
            {question.test_points?.length ? (
              <div className="mt-3 flex flex-wrap gap-1.5">
                {question.test_points.map((point) => (
                  <span key={point} className="chip">{point}</span>
                ))}
              </div>
            ) : null}
            <div className="mt-5">
              <Textarea
                value={answer}
                onChange={(event) => setAnswer(event.target.value)}
                placeholder={t("Answer as you would out loud. Use a concrete situation, what you did, and the result.")}
                className="min-h-[190px]"
                aria-label={t("Your answer")}
              />
              <div className="mt-1.5 flex items-center justify-between gap-3 text-[11px] text-ink-low">
                <span>{t("{0} characters · typed answer", answer.length.toLocaleString())}</span>
                <span className="inline-flex items-center gap-1">
                  <Lock size={11} /> {t("No audio is recorded")}
                </span>
              </div>
            </div>
            <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
              <p className="text-[11px] leading-5 text-ink-low">
                {t("The server advances automatically after each answer. Use Finish when you are done.")}
              </p>
              <Button onClick={() => void submitAnswer()} loading={submitting} iconRight={<ArrowRight size={16} />}>
                {t("Submit answer")}
              </Button>
            </div>
          </div>
        </div>
      ) : (
        <div className="card-surface p-8 text-center">
          <CheckCircle size={28} className="mx-auto text-success" />
          <h2 className="mt-3 text-lg font-semibold text-ink">{t("All questions answered.")}</h2>
          <p className="mx-auto mt-2 max-w-md text-sm leading-6 text-ink-mid">
            {t("Finish the session to generate the report. The report is based on the typed answers in this session.")}
          </p>
          <Button onClick={() => void finish()} loading={finishing} className="mt-5" size="lg">
            {t("Generate report")}
          </Button>
        </div>
      )}

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Info size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          {t(
            "This is a text interview. The Web app does not request microphone access, record audio, or call audio upload endpoints. If you want voice practice, use the iOS app.",
          )}
        </p>
      </div>
    </div>
  );
}

function InterviewReportView({ report, onNew }: { report: InterviewReport; onNew: () => void }) {
  const { t } = useI18n();
  const dimensions = Array.isArray(report.dimensions) ? report.dimensions : [];
  const answers = Array.isArray(report.answers) ? report.answers : [];
  const warnings = Array.isArray(report.warnings) ? report.warnings : [];
  const score = report.score_display ?? report.score;
  const pressure = pressureText(report.pressure_index);

  return (
    <div className="mx-auto max-w-4xl space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Interview report")}</p>
          <h1 className="display mt-1 text-3xl font-semibold text-ink">
            {report.verdict || t("Session complete")}
          </h1>
          <p className="mt-1 text-xs text-ink-low">
            {report.seat_name || report.main_interviewer || t("Interviewer")}
            {" · "}
            {formatDateTime(report.generated_at)}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" onClick={onNew}>
            {t("New interview")}
          </Button>
          <ButtonLink href="/journal" variant="primary" iconRight={<ArrowRight size={15} />}>
            {t("Journal this")}
          </ButtonLink>
        </div>
      </div>

      <div className="grid gap-4 sm:grid-cols-[auto_1fr]">
        <div className="card-surface flex min-w-[160px] flex-col items-center justify-center p-5">
          <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Overall")}</p>
          <p className="mt-1 font-serif text-5xl font-semibold text-accent">{scoreLabel(score)}</p>
          <p className="mt-1 text-[10px] text-ink-low">{t("evidence score")}</p>
        </div>
        <div className="card-surface p-5">
          <p className="text-sm leading-6 text-ink-mid">{report.summary || t("No summary returned.")}</p>
          <div className="mt-3 flex flex-wrap gap-2">
            {pressure ? <span className="chip"><Sparkles size={12} /> {t("Pressure: {0}", pressure)}</span> : null}
            <span className="chip">{t("{0} answers", answers.length)}</span>
            <span className="chip">{t("{0} dimensions", dimensions.length)}</span>
          </div>
        </div>
      </div>

      {dimensions.length ? (
        <div className="card-surface p-5">
          <h2 className="text-sm font-semibold text-ink">{t("Dimensions")}</h2>
          <div className="mt-3 grid gap-3 sm:grid-cols-2">
            {dimensions.map((dimension) => (
              <div key={String(dimension.dim || dimension.name)} className="rounded-tile border border-line bg-paper px-3 py-2.5">
                <div className="flex items-center justify-between gap-2">
                  <p className="text-xs font-semibold text-ink">{dimension.name || dimension.dim || t("Dimension")}</p>
                  <span className="text-[11px] font-semibold text-accent">{scoreLabel(dimension.score)}</span>
                </div>
                <p className="mt-1 text-[10px] uppercase tracking-wide text-ink-low">
                  {dimension.level || "—"}
                </p>
              </div>
            ))}
          </div>
        </div>
      ) : null}

      <div className="card-surface p-5">
        <h2 className="text-sm font-semibold text-ink">{t("Question-by-question")}</h2>
        <ul className="mt-3 space-y-3">
          {answers.map((item: InterviewAnswer, index) => (
            <li key={String(item.qid || index)} className="rounded-card border border-line bg-paper p-4">
              <div className="flex items-start justify-between gap-3">
                <p className="text-[13px] font-semibold leading-6 text-ink">
                  {index + 1}. {item.question || t("Question")}
                </p>
                <span className="shrink-0 text-xs font-semibold text-accent">{scoreLabel(item.score)}</span>
              </div>
              <p className="mt-2 text-[12px] leading-6 text-ink-mid">{item.answer || t("No answer recorded.")}</p>
              {item.comment ? (
                <p className="mt-2 rounded-tile bg-white px-3 py-2 text-[11px] leading-5 text-ink-mid">
                  <strong className="font-semibold text-ink">{t("Feedback:")}</strong> {item.comment}
                </p>
              ) : null}
              {item.reference_answer ? (
                <details className="mt-2">
                  <summary className="cursor-pointer text-[11px] font-semibold text-accent">
                    {t("Reference answer")}
                  </summary>
                  <p className="mt-1 rounded-tile bg-white px-3 py-2 text-[11px] leading-5 text-ink-mid">
                    {item.reference_answer}
                  </p>
                </details>
              ) : null}
              {item.growth_advice ? (
                <p className="mt-2 text-[11px] leading-5 text-success">
                  <strong className="font-semibold">{t("Next time:")}</strong> {item.growth_advice}
                </p>
              ) : null}
            </li>
          ))}
        </ul>
      </div>

      {warnings.length ? (
        <div className="rounded-card border border-warning/20 bg-warning-soft px-4 py-3 text-xs leading-5 text-warning">
          {warnings.map((warning) => (
            <p key={warning}>{warning}</p>
          ))}
        </div>
      ) : null}

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Info size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          {t(
            "The report scores evidence in your typed answers. It is not a prediction of the employer's decision. Use the journal to keep the facts that are worth reusing.",
          )}
        </p>
      </div>
    </div>
  );
}
