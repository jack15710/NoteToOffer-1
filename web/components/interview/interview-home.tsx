"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input, Select } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import {
  ApiError,
  createInterviewSession,
  fetchHistory,
  fetchInterviewQuota,
  listInterviewSessions,
} from "@/lib/api";
import type { HistoryVersion, InterviewQuota, InterviewSession } from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/cn";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle,
  Info,
  Lock,
  Quote,
  Sparkles,
  User,
} from "@/components/icons";

const ROUNDS = [
  { id: "hr", title: "HR screen", focus: "Motivation, stability, fit, red flags" },
  { id: "r1", title: "Round 1", focus: "Depth, metrics, technical judgement" },
  { id: "r2", title: "Round 2", focus: "Cross-team delivery, trade-offs" },
  { id: "final", title: "Final round", focus: "Strategy, growth, culture fit" },
] as const;

const TIERS = [
  { id: "basic", title: "Minimal", detail: "1 follow-up · uses 1.0 credit" },
  { id: "gentle", title: "Gentle", detail: "4 follow-ups · uses 1.5 credits" },
  { id: "strict", title: "Strict", detail: "6 follow-ups · uses 2.0 credits" },
] as const;

function historyId(version: HistoryVersion): string {
  return String(version.id || "");
}

function historyLabel(version: HistoryVersion): string {
  const position = typeof version.position === "string" ? version.position : "";
  const source = typeof version.source === "string" ? version.source : "resume";
  const date = version.created_at ? formatDateTime(String(version.created_at)) : "";
  return [position || source, date].filter(Boolean).join(" · ");
}

function quotaValue(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

export function InterviewHome() {
  const router = useRouter();
  const { t } = useI18n();
  const { toast } = useToast();
  const [quota, setQuota] = useState<InterviewQuota | null>(null);
  const [sessions, setSessions] = useState<InterviewSession[]>([]);
  const [versions, setVersions] = useState<HistoryVersion[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [mode, setMode] = useState<"quick" | "full">("quick");
  const [position, setPosition] = useState("Software Engineer");
  const [company, setCompany] = useState("");
  const [resumeId, setResumeId] = useState("");
  const [round, setRound] = useState<(typeof ROUNDS)[number]["id"]>("r1");
  const [tier, setTier] = useState<(typeof TIERS)[number]["id"]>("basic");
  const [creating, setCreating] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [quotaResult, sessionResult, historyResult] = await Promise.allSettled([
        fetchInterviewQuota(),
        listInterviewSessions(),
        fetchHistory(),
      ]);
      if (quotaResult.status === "fulfilled") setQuota(quotaResult.value);
      if (sessionResult.status === "fulfilled") setSessions(sessionResult.value.sessions || []);
      if (historyResult.status === "fulfilled") {
        const list = historyResult.value || [];
        setVersions(list);
        if (!resumeId) {
          const current = list.find((version) => version.is_current === true) || list[0];
          if (current) setResumeId(historyId(current));
        }
      }
      if (quotaResult.status === "rejected" && sessionResult.status === "rejected") {
        setError(t("Interview is not available on this deployment yet."));
      }
    } finally {
      setLoading(false);
    }
  }, [resumeId]);

  useEffect(() => {
    void load();
    // Only on mount; resumeId is chosen from the first load.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const quickLeft = quotaValue(quota?.quick_left);
  const fullLeft = quotaValue(quota?.full_left);
  const quickBlocked = quickLeft !== null && quickLeft <= 0;
  const fullBlocked = fullLeft !== null && fullLeft <= 0;
  const blocked = mode === "quick" ? quickBlocked : fullBlocked;

  const selectedResume = useMemo(
    () => versions.find((version) => historyId(version) === resumeId),
    [versions, resumeId],
  );

  async function create() {
    setError("");
    if (!position.trim()) {
      setError(t("Enter the role you are interviewing for."));
      return;
    }
    if (mode === "full" && !resumeId) {
      setError(t("A full interview needs a resume. Run a full review first, or use the quick interview."));
      return;
    }
    if (blocked) {
      setError(t("No interview quota left on this account. Check the pricing page or your credits."));
      return;
    }
    setCreating(true);
    try {
      const body: Record<string, unknown> = {
        mode: mode === "quick" ? "quick" : "drill",
        type: mode === "quick" ? "mini" : "standard",
        position: position.trim(),
        company: company.trim(),
        text_only: true,
        pace: 0.5,
        difficulty: 0.5,
        timbre: "亲和",
      };
      if (mode === "full") {
        body.resume_id = resumeId;
        body.resume_history_id = resumeId;
        body.round = round;
        body.followup_tier = tier;
      }
      const result = await createInterviewSession(body);
      const session = result.session;
      if (!session?.id) {
        throw new Error(t("The server did not return an interview session."));
      }
      router.push(`/interview/session?id=${encodeURIComponent(session.id)}`);
    } catch (createError) {
      if (createError instanceof ApiError) {
        if (createError.code === "QUOTA_EXCEEDED" || createError.code === "PAYWALL_REQUIRED" || createError.status === 402) {
          setError(t("Interview quota is used up. Check pricing or redeem an invite code."));
        } else if (createError.status === 404) {
          setError(t("The interview API is not available on this deployment yet."));
        } else {
          setError(createError.message);
        }
      } else {
        setError(createError instanceof Error ? createError.message : t("The interview could not start."));
      }
    } finally {
      setCreating(false);
    }
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Interview practice")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
            {t("Rehearse the conversation.")}
          </h1>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            {t(
              "A one-interviewer text rehearsal built on your resume and target role. Type your answers; the panel scores the evidence, not your speaking voice.",
            )}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <span className="chip">
            <Quote size={13} className="text-accent" />
            {t("Quick {0} left", quickLeft ?? "—")}
          </span>
          <span className="chip">
            <User size={13} className="text-accent" />
            {t("Full {0} left", fullLeft ?? "—")}
          </span>
        </div>
      </div>

      <div className="rounded-card border border-accent/15 bg-accent-soft/50 px-4 py-3">
        <p className="flex items-start gap-2 text-xs leading-5 text-accent-ink">
          <Lock size={15} className="mt-0.5 shrink-0" />
          <span>
            <strong className="font-semibold">{t("Text only.")}</strong>{" "}
            {t(
              "Web interviews never record, upload, or transcribe audio. There is no microphone permission and no audio endpoint. Voice interviews stay in the iOS app.",
            )}
          </span>
        </p>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      <div className="card-surface p-5 sm:p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-ink">{t("Start a session")}</h2>
          <div className="inline-flex rounded-full border border-line bg-paper p-1">
            {(["quick", "full"] as const).map((item) => (
              <button
                key={item}
                type="button"
                onClick={() => setMode(item)}
                className={cn(
                  "rounded-full px-3.5 py-1.5 text-xs font-semibold transition",
                  mode === item ? "bg-white text-ink shadow-card" : "text-ink-low hover:text-ink",
                )}
              >
                {item === "quick" ? t("Quick · 3 min") : t("Full round")}
              </button>
            ))}
          </div>
        </div>

        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <Field label={t("Target role")} htmlFor="iv-position">
            <Input
              id="iv-position"
              value={position}
              onChange={(event) => setPosition(event.target.value)}
              placeholder={t("e.g. Senior Backend Engineer")}
            />
          </Field>
          <Field label={t("Company")} htmlFor="iv-company" optional>
            <Input
              id="iv-company"
              value={company}
              onChange={(event) => setCompany(event.target.value)}
              placeholder={t("e.g. Stripe")}
            />
          </Field>
        </div>

        {mode === "full" ? (
          <>
            <Field
              label={t("Resume to practise from")}
              htmlFor="iv-resume"
              hint={t("A full interview needs a saved resume version. Quick interviews do not.")}
              className="mt-4"
            >
              <Select
                id="iv-resume"
                value={resumeId}
                onChange={(event) => setResumeId(event.target.value)}
                disabled={!versions.length}
              >
                {versions.length ? (
                  versions.map((version) => (
                    <option key={historyId(version)} value={historyId(version)}>
                      {historyLabel(version)}
                    </option>
                  ))
                ) : (
                  <option value="">{t("No resume versions yet")}</option>
                )}
              </Select>
            </Field>
            {!versions.length ? (
              <p className="mt-2 text-xs leading-5 text-warning">
                {t("Run a full review or upload a resume first.")}{" "}
                <Link href="/app" className="font-semibold underline">
                  {t("Go to workspace")}
                </Link>
                {t(".")}
              </p>
            ) : null}

            <div className="mt-4">
              <p className="label">{t("Round")}</p>
              <div className="grid gap-2 sm:grid-cols-4">
                {ROUNDS.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setRound(item.id)}
                    className={cn(
                      "rounded-tile border p-3 text-left transition",
                      round === item.id
                        ? "border-accent bg-accent-soft/60"
                        : "border-line bg-paper hover:border-accent/30",
                    )}
                  >
                    <p className="text-xs font-semibold text-ink">{t(item.title)}</p>
                    <p className="mt-1 text-[10px] leading-4 text-ink-low">{t(item.focus)}</p>
                  </button>
                ))}
              </div>
            </div>

            <div className="mt-4">
              <p className="label">{t("Follow-up intensity")}</p>
              <div className="grid gap-2 sm:grid-cols-3">
                {TIERS.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setTier(item.id)}
                    className={cn(
                      "rounded-tile border p-3 text-left transition",
                      tier === item.id
                        ? "border-accent bg-accent-soft/60"
                        : "border-line bg-paper hover:border-accent/30",
                    )}
                  >
                    <p className="text-xs font-semibold text-ink">{t(item.title)}</p>
                    <p className="mt-1 text-[10px] leading-4 text-ink-low">{t(item.detail)}</p>
                  </button>
                ))}
              </div>
            </div>
          </>
        ) : (
          <div className="mt-4 rounded-tile border border-line bg-paper px-3.5 py-3 text-xs leading-5 text-ink-mid">
            <strong className="font-semibold text-ink">{t("Quick interview:")}</strong>{" "}
            {t("four questions, about three minutes, no resume required. Best for a first rehearsal.")}
          </div>
        )}

        <div className="mt-5 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="text-[11px] leading-5 text-ink-low">
            {selectedResume && mode === "full" ? (
              <span className="inline-flex items-center gap-1.5">
                <CheckCircle size={12} className="text-success" />
                {t("Using {0}", historyLabel(selectedResume))}
              </span>
            ) : (
              <span className="inline-flex items-center gap-1.5">
                <Info size={12} /> {t("Answers are typed text. No audio is recorded.")}
              </span>
            )}
          </div>
          <Button onClick={() => void create()} loading={creating} disabled={blocked} size="lg" iconRight={<ArrowRight size={17} />}>
            {blocked ? t("No quota left") : mode === "quick" ? t("Start quick interview") : t("Start full interview")}
          </Button>
        </div>
      </div>

      <div className="card-surface p-5 sm:p-6">
        <div className="flex items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-ink">{t("Your sessions")}</h2>
          <button type="button" onClick={() => void load()} className="text-xs font-medium text-accent hover:underline">
            {t("Refresh")}
          </button>
        </div>
        {loading ? (
          <div className="mt-5 flex items-center gap-2 text-sm text-ink-mid">
            <Spinner size={16} /> {t("Loading sessions…")}
          </div>
        ) : sessions.length ? (
          <ul className="mt-4 space-y-2">
            {sessions.map((session) => {
              const hasReport = Boolean(session.has_report) || session.state === "reported";
              return (
                <li key={session.id} className="flex flex-col gap-2 rounded-tile border border-line bg-paper px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between">
                  <div className="min-w-0">
                    <p className="truncate text-sm font-semibold text-ink">
                      {(session as Record<string, unknown>).position as string || t("Interview session")}
                    </p>
                    <p className="mt-0.5 text-[11px] text-ink-low">
                      {String(session.mode || "drill")} · {String(session.state || "asking")} ·{" "}
                      {session.q_total ? `${session.q_index ?? 0}/${session.q_total}` : "—"}
                      {session.remaining_sec ? " · " + t("{0}s", Math.max(0, session.remaining_sec)) : ""}
                    </p>
                  </div>
                  <ButtonLink
                    href={`/interview/session?id=${encodeURIComponent(session.id)}${hasReport ? "&report=1" : ""}`}
                    variant="secondary"
                    size="sm"
                  >
                    {hasReport ? t("View report") : t("Continue")}
                  </ButtonLink>
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="mt-4 text-sm text-ink-mid">{t("No sessions yet. Start with a quick interview.")}</p>
        )}
      </div>

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Info size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          {t(
            "The server opens the interview when you start and closes it when you finish. The report is based on your typed answers. If a session fails, the interview credit is handled by the server.",
          )}
        </p>
      </div>
    </div>
  );
}
