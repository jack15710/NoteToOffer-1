import {
  clearAuth,
  getAccessToken,
  getRefreshToken,
  setTokens,
} from "./auth-store";
import { getDeviceId } from "./device";
import type {
  Account,
  AuthResult,
  AuthTokens,
  Capture,
  CaptureSaveResult,
  CoachState,
  CreateReviewInput,
  CreateReviewResponse,
  DirectionResult,
  GenerateQuota,
  HistoryVersion,
  HomeStatus,
  InterviewAnswerResult,
  InterviewCreateResult,
  InterviewProgress,
  InterviewQuestion,
  InterviewQuota,
  InterviewReport,
  InterviewSession,
  JobDetail,
  JobDirectionCard,
  JobPage,
  JobSaveResult,
  PromoClaimResult,
  PaywallEntitlements,
  PromoMe,
  ReviewSubmission,
  RewriteData,
  RewriteExport,
  QuickCheckResult,
  ReviewData,
  Snapshot,
  TimelinePage,
  Unit,
} from "./types";

const API_ORIGIN = (
  process.env.NEXT_PUBLIC_API_BASE || "https://api.notetooffer.com"
).replace(/\/+$/, "");

const USE_PROXY = process.env.NEXT_PUBLIC_API_PROXY !== "0";

export const API_BASE_LABEL = API_ORIGIN;

function apiPath(path: string): string {
  const normalized = path.startsWith("/") ? path : `/${path}`;
  return normalized.startsWith("/api/") ? normalized : `/api${normalized}`;
}

/** Absolute in SSR, same-origin `/api/*` in the browser (proxy default). */
export function apiUrl(path: string): string {
  const normalized = apiPath(path);
  if (typeof window !== "undefined" && USE_PROXY) return normalized;
  return `${API_ORIGIN}${normalized}`;
}

/* ------------------------- request activity ------------------------- */

let activeApiRequests = 0;
const apiActivityListeners = new Set<() => void>();

export function subscribeApiActivity(listener: () => void): () => void {
  apiActivityListeners.add(listener);
  return () => apiActivityListeners.delete(listener);
}

export function getApiActivitySnapshot(): number {
  return activeApiRequests;
}

function notifyApiActivity(): void {
  for (const listener of apiActivityListeners) listener();
}

/**
 * All API traffic goes through this one wrapper. Browser fetch already keeps
 * HTTP/2 connections alive; do not set a forbidden `Connection` header.
 */
async function apiFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  activeApiRequests += 1;
  notifyApiActivity();
  try {
    return await fetch(input, init);
  } finally {
    activeApiRequests -= 1;
    notifyApiActivity();
  }
}

export class ApiError extends Error {
  status: number;
  code: string;
  payload: unknown;

  constructor(status: number, code: string, message: string, payload?: unknown) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.payload = payload;
  }
}

const DEFAULT_TIMEOUT = 30_000;

let refreshInFlight: Promise<AuthTokens> | null = null;

function parseErrorPayload(payload: unknown): { code: string; message: string } {
  if (payload && typeof payload === "object") {
    const record = payload as Record<string, unknown>;
    const code = typeof record.error_code === "string" ? record.error_code : "HTTP_ERROR";
    const message =
      typeof record.message === "string"
        ? record.message
        : typeof record.error === "string"
          ? record.error
          : "Something went wrong. Please try again.";
    return { code, message };
  }
  if (typeof payload === "string" && payload.trim() && !payload.includes("<html")) {
    return { code: "HTTP_ERROR", message: payload.slice(0, 240) };
  }
  return { code: "HTTP_ERROR", message: "Something went wrong. Please try again." };
}

async function readResponseBody(response: Response): Promise<unknown> {
  if (response.status === 204) return null;
  const contentType = response.headers.get("content-type") || "";
  if (contentType.includes("application/json")) {
    try {
      return await response.json();
    } catch {
      return null;
    }
  }
  try {
    return await response.text();
  } catch {
    return null;
  }
}

export async function refreshTokens(): Promise<AuthTokens> {
  if (refreshInFlight) return refreshInFlight;
  const refreshToken = getRefreshToken();
  if (!refreshToken) {
    clearAuth();
    throw new ApiError(401, "UNAUTHORIZED", "Please sign in again.");
  }

  refreshInFlight = (async () => {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 20_000);
    try {
      const response = await apiFetch(apiUrl("/api/auth/refresh"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refresh_token: refreshToken, device: "web" }),
        cache: "no-store",
        credentials: "omit",
        signal: controller.signal,
      });
      const payload = await readResponseBody(response);
      if (!response.ok) {
        const parsed = parseErrorPayload(payload);
        clearAuth();
        throw new ApiError(response.status, parsed.code, parsed.message, payload);
      }
      const data = (payload as { data?: { tokens?: AuthTokens } } | null)?.data;
      if (!data?.tokens?.access_token || !data.tokens.refresh_token) {
        clearAuth();
        throw new ApiError(401, "UNAUTHORIZED", "Your session expired. Please sign in again.");
      }
      setTokens(data.tokens);
      return data.tokens;
    } catch (error) {
      if (error instanceof ApiError) throw error;
      clearAuth();
      throw new ApiError(0, "NETWORK", "We couldn't refresh your session. Please sign in again.", error);
    } finally {
      clearTimeout(timer);
      refreshInFlight = null;
    }
  })();

  return refreshInFlight;
}

interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  auth?: boolean;
  timeoutMs?: number;
  signal?: AbortSignal;
  retryOn401?: boolean;
  headers?: Record<string, string>;
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const {
    method = "GET",
    body,
    auth = true,
    timeoutMs = DEFAULT_TIMEOUT,
    retryOn401 = true,
    headers: extraHeaders,
  } = options;

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const onExternalAbort = () => controller.abort();
  options.signal?.addEventListener("abort", onExternalAbort);

  const headers: Record<string, string> = { Accept: "application/json", ...extraHeaders };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (auth) {
    const token = getAccessToken();
    if (token) headers.Authorization = `Bearer ${token}`;
  }

  try {
    const response = await apiFetch(apiUrl(path), {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      cache: "no-store",
      credentials: "omit",
      signal: controller.signal,
    });
    const payload = await readResponseBody(response);

    if (!response.ok) {
      if (response.status === 401 && auth && retryOn401 && getRefreshToken()) {
        try {
          await refreshTokens();
          return await request<T>(path, { ...options, retryOn401: false });
        } catch {
          // Fall through to the original error; refresh already cleared auth.
        }
      }
      const parsed = parseErrorPayload(payload);
      throw new ApiError(response.status, parsed.code, parsed.message, payload);
    }

    if (payload && typeof payload === "object" && "ok" in payload) {
      const envelope = payload as { ok: boolean; data?: T; message?: string; error_code?: string };
      if (!envelope.ok) {
        throw new ApiError(
          response.status,
          envelope.error_code || "HTTP_ERROR",
          envelope.message || "Request failed.",
          payload,
        );
      }
      return envelope.data as T;
    }
    return payload as T;
  } catch (error) {
    if (error instanceof ApiError) throw error;
    if (error instanceof DOMException && error.name === "AbortError") {
      throw new ApiError(0, "TIMEOUT", "The request took too long. Please try again.", error);
    }
    throw new ApiError(
      0,
      "NETWORK",
      "We couldn't reach the server. Check your connection and try again.",
      error,
    );
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", onExternalAbort);
  }
}

/* ------------------------------- auth ------------------------------- */

export async function sendEmailCode(email: string): Promise<{ debug_code?: string; delivery?: string }> {
  return request("/api/auth/email/send-code", {
    method: "POST",
    auth: false,
    body: { email, purpose: "register" },
    timeoutMs: 20_000,
  });
}

export async function register(input: {
  email: string;
  code: string;
  username: string;
  password: string;
  cfToken?: string;
}): Promise<AuthResult> {
  return request<AuthResult>("/api/auth/register", {
    method: "POST",
    auth: false,
    body: {
      email: input.email,
      code: input.code,
      username: input.username,
      password: input.password,
      device: "web",
      cf_token: input.cfToken || undefined,
    },
    timeoutMs: 25_000,
  });
}

export async function login(input: {
  email: string;
  password: string;
  cfToken?: string;
}): Promise<AuthResult> {
  return request<AuthResult>("/api/auth/login", {
    method: "POST",
    auth: false,
    body: {
      email: input.email,
      password: input.password,
      device: "web",
      cf_token: input.cfToken || undefined,
    },
    timeoutMs: 25_000,
  });
}

export async function logout(): Promise<void> {
  try {
    await request("/api/auth/logout", { method: "POST", auth: true, retryOn401: true });
  } catch {
    // Local sign-out must always succeed.
  }
}

export async function fetchMe(): Promise<Account> {
  return request<Account>("/api/auth/me");
}

/* --------------------------- quick check ---------------------------- */

export async function quickCheck(input: {
  resumeText: string;
  jd: string;
  cfToken: string;
}): Promise<QuickCheckResult> {
  return request<QuickCheckResult>("/api/public/quick-check", {
    method: "POST",
    auth: false,
    timeoutMs: 20_000,
    body: {
      resume_text: input.resumeText,
      jd: input.jd,
      cf_token: input.cfToken,
    },
  });
}

/* ----------------------------- resume ------------------------------ */

export async function createSnapshot(text: string, language: "en" | "zh" = "en"): Promise<Snapshot> {
  return request<Snapshot>("/api/resume/snapshots", {
    method: "POST",
    body: { text, language, source: "web", file_name: "pasted-resume.txt" },
    timeoutMs: 30_000,
  });
}

export async function directionCheck(text: string): Promise<DirectionResult> {
  return request<DirectionResult>("/api/resume/direction-check", {
    method: "POST",
    body: { text },
    timeoutMs: 45_000,
  });
}

export async function createReview(input: CreateReviewInput): Promise<CreateReviewResponse> {
  return request<CreateReviewResponse>("/api/resume/reviews", {
    method: "POST",
    body: input,
    timeoutMs: 30_000,
  });
}

export async function getReview(id: string): Promise<ReviewData> {
  return request<ReviewData>(`/api/resume/reviews/${encodeURIComponent(id)}`, {
    timeoutMs: 20_000,
  });
}

export async function getReviewUnits(id: string): Promise<Unit[]> {
  const data = await request<{ units?: Unit[] }>(
    `/api/resume/reviews/${encodeURIComponent(id)}/units`,
    { timeoutMs: 20_000 },
  );
  return Array.isArray(data?.units) ? data.units : [];
}

/* ------------------------------ promo ------------------------------- */

export async function fetchPromoMe(): Promise<PromoMe> {
  return request<PromoMe>("/api/promo/me", { timeoutMs: 15_000 });
}

export async function redeemCode(code: string): Promise<{ granted?: Record<string, number> }> {
  return request("/api/promo/code/redeem", {
    method: "POST",
    body: { code },
    timeoutMs: 20_000,
  });
}

/* ---------------------------- account ------------------------------- */

export async function deleteAccount(): Promise<{ deleted_at?: string; grace_days?: number }> {
  return request("/api/account", { method: "DELETE", timeoutMs: 30_000 });
}

export async function fetchHomeStatus(): Promise<HomeStatus> {
  return request<HomeStatus>("/api/home/status", { timeoutMs: 15_000 });
}

export async function fetchHistory(): Promise<HistoryVersion[]> {
  const data = await request<{ versions?: HistoryVersion[] } | HistoryVersion[]>("/api/resume/history", {
    timeoutMs: 15_000,
  });
  if (Array.isArray(data)) return data;
  return Array.isArray(data?.versions) ? data.versions : [];
}

/* ------------------------------ P1 ------------------------------ */

export async function fetchTimeline(options: { limit?: number; cursor?: string; kinds?: string } = {}): Promise<TimelinePage> {
  const params = new URLSearchParams();
  params.set("limit", String(options.limit ?? 50));
  if (options.cursor) params.set("cursor", options.cursor);
  if (options.kinds) params.set("kinds", options.kinds);
  return request<TimelinePage>(`/api/timeline?${params.toString()}`, { timeoutMs: 20_000 });
}

export async function createCapture(input: {
  transcriptText: string;
  occurredAt?: string;
  origin?: string;
}): Promise<CaptureSaveResult> {
  return request<CaptureSaveResult>("/api/captures", {
    method: "POST",
    body: {
      transcript_text: input.transcriptText,
      occurred_at: input.occurredAt || new Date().toISOString(),
      origin: input.origin || "web",
    },
    timeoutMs: 30_000,
  });
}

export async function getCapture(id: string): Promise<Capture> {
  return request<Capture>(`/api/captures/${encodeURIComponent(id)}`, { timeoutMs: 20_000 });
}

export async function updateCapture(id: string, input: {
  transcriptText: string;
  occurredAt?: string;
}): Promise<Capture> {
  return request<Capture>(`/api/captures/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: { transcript_text: input.transcriptText, occurred_at: input.occurredAt || "" },
    timeoutMs: 30_000,
  });
}

export async function deleteCapture(id: string): Promise<{ deleted?: boolean }> {
  return request(`/api/captures/${encodeURIComponent(id)}`, { method: "DELETE", timeoutMs: 20_000 });
}

export async function getCoachState(noteId: string): Promise<CoachState> {
  return request<CoachState>(`/api/brag/${encodeURIComponent(noteId)}/coach`, { timeoutMs: 30_000 });
}

export async function askCoach(noteId: string, input: {
  userUpdate?: string;
  previousNote?: string;
  idempotencyKey?: string;
}): Promise<CoachState> {
  return request<CoachState>(`/api/brag/${encodeURIComponent(noteId)}/coach`, {
    method: "POST",
    body: {
      user_update: input.userUpdate || "",
      previous_note: input.previousNote || "",
      idempotency_key: input.idempotencyKey || makeIdempotencyKey(),
    },
    timeoutMs: 120_000,
  });
}

export async function saveCoach(noteId: string, editedText: string): Promise<CoachState> {
  return request<CoachState>(`/api/brag/${encodeURIComponent(noteId)}/coach`, {
    method: "PUT",
    body: { edited_text: editedText },
    timeoutMs: 30_000,
  });
}

export async function fetchInterviewQuota(): Promise<InterviewQuota> {
  return request<InterviewQuota>("/api/interview/quota", { timeoutMs: 15_000 });
}

export async function listInterviewSessions(history = false): Promise<{ sessions: InterviewSession[] }> {
  return request<{ sessions: InterviewSession[] }>(
    `/api/interview/sessions${history ? "?history=1" : ""}`,
    { timeoutMs: 20_000 },
  );
}

export async function createInterviewSession(input: Record<string, unknown>): Promise<InterviewCreateResult> {
  return request<InterviewCreateResult>("/api/interview/sessions", {
    method: "POST",
    body: { ...input, text_only: true },
    timeoutMs: 180_000,
  });
}

export async function getInterviewSession(id: string): Promise<{
  session?: InterviewSession;
  question?: InterviewQuestion;
  progress?: InterviewProgress;
  [key: string]: unknown;
}> {
  return request(`/api/interview/sessions/${encodeURIComponent(id)}`, { timeoutMs: 30_000 });
}

export async function answerInterview(id: string, text: string): Promise<InterviewAnswerResult> {
  return request<InterviewAnswerResult>(`/api/interview/sessions/${encodeURIComponent(id)}/answer`, {
    method: "POST",
    body: { text },
    timeoutMs: 120_000,
  });
}

export async function finishInterview(id: string, reason = "completed"): Promise<InterviewReport> {
  return request<InterviewReport>(`/api/interview/sessions/${encodeURIComponent(id)}/finish`, {
    method: "POST",
    body: { reason },
    timeoutMs: 180_000,
  });
}

export async function fetchInterviewReport(id: string): Promise<InterviewReport> {
  return request<InterviewReport>(`/api/interview/sessions/${encodeURIComponent(id)}/report`, {
    timeoutMs: 60_000,
  });
}

export async function fetchJobs(params: {
  q?: string;
  direction?: string;
  location?: string;
  remote?: boolean;
  visa?: string;
  limit?: number;
  cursor?: string;
  resumeId?: string;
}): Promise<JobPage> {
  const query = new URLSearchParams();
  if (params.q) query.set("q", params.q);
  if (params.direction) query.set("direction", params.direction);
  if (params.location) query.set("location", params.location);
  if (params.remote) query.set("remote", "1");
  if (params.visa) query.set("visa", params.visa);
  if (params.limit) query.set("limit", String(params.limit));
  if (params.cursor) query.set("cursor", params.cursor);
  if (params.resumeId) query.set("resume_id", params.resumeId);
  return request<JobPage>(`/api/jobs?${query.toString()}`, { timeoutMs: 30_000 });
}

export async function fetchJobDirections(): Promise<{ cards: JobDirectionCard[]; pending_review?: number }> {
  return request<{ cards: JobDirectionCard[]; pending_review?: number }>("/api/jobs/by-direction", {
    timeoutMs: 20_000,
  });
}

export async function fetchJobDetail(id: string): Promise<JobDetail> {
  return request<JobDetail>(`/api/jobs/${encodeURIComponent(id)}`, { timeoutMs: 25_000 });
}

export async function saveJob(id: string, status: "saved" | "applied" = "saved"): Promise<JobSaveResult> {
  return request<JobSaveResult>(`/api/jobs/${encodeURIComponent(id)}/save`, {
    method: "POST",
    body: { status },
    timeoutMs: 20_000,
  });
}

function makeIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `web-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

async function postMultipart<T>(path: string, formData: FormData, timeoutMs = 90_000): Promise<T> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const send = async (retry: boolean): Promise<T> => {
    const headers: Record<string, string> = { Accept: "application/json" };
    const token = getAccessToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    const response = await apiFetch(apiUrl(path), {
      method: "POST",
      headers,
      body: formData,
      cache: "no-store",
      credentials: "omit",
      signal: controller.signal,
    });
    const payload = await response.json().catch(() => null);
    if (response.status === 401 && retry && getRefreshToken()) {
      await refreshTokens();
      return send(false);
    }
    if (!response.ok) {
      const parsed = parseErrorPayload(payload);
      throw new ApiError(response.status, parsed.code, parsed.message, payload);
    }
    if (payload && typeof payload === "object" && "ok" in payload) {
      return (payload as { data?: T }).data as T;
    }
    return payload as T;
  };
  try {
    return await send(true);
  } catch (error) {
    if (error instanceof ApiError) throw error;
    if (error instanceof DOMException && error.name === "AbortError") {
      throw new ApiError(0, "TIMEOUT", "The upload took too long. Please try again.", error);
    }
    throw new ApiError(0, "NETWORK", "The upload could not reach the server.", error);
  } finally {
    clearTimeout(timer);
  }
}

export async function submitPromoClaim(input: {
  images: File[];
  platform: string;
  note?: string;
}): Promise<PromoClaimResult> {
  const form = new FormData();
  for (const image of input.images) form.append("images", image, image.name);
  form.append("platform", input.platform);
  form.append("note", input.note || "");
  return postMultipart<PromoClaimResult>("/api/promo/claim/post", form);
}

/* --------------------------- final export --------------------------- */

export async function fetchGenerateQuota(): Promise<GenerateQuota> {
  return request<GenerateQuota>("/api/resume/generate/quota", { timeoutMs: 15_000 });
}

export async function submitReview(
  reviewId: string,
  approvedRevisionIds: string[],
  confirmations: Array<{ question_id: string; answer: string }>,
  userText: Record<string, string> = {},
): Promise<ReviewSubmission> {
  return request<ReviewSubmission>(`/api/resume/reviews/${encodeURIComponent(reviewId)}/submit`, {
    method: "POST",
    body: {
      approved_revision_ids: approvedRevisionIds,
      confirmations,
      user_text: userText,
    },
    timeoutMs: 60_000,
  });
}

export async function generateRewrite(
  reviewId: string,
  submissionId: string,
  templateId: string,
  resumeLanguage: string,
): Promise<RewriteData> {
  const data = await request<{ rewrite_id: string; status?: string; quota_counted?: boolean }>(
    `/api/resume/reviews/${encodeURIComponent(reviewId)}/generate`,
    {
      method: "POST",
      body: {
        submission_id: submissionId,
        template_id: templateId,
        resume_language: resumeLanguage,
        output_language: resumeLanguage,
      },
      timeoutMs: 60_000,
    },
  );
  return { ...data, rewrite_id: data.rewrite_id };
}

export async function getRewrite(rewriteId: string): Promise<RewriteData> {
  return request<RewriteData>(`/api/resume/rewrites/${encodeURIComponent(rewriteId)}`, {
    timeoutMs: 30_000,
  });
}

export async function exportRewrite(rewriteId: string, format: "pdf" | "docx"): Promise<RewriteExport> {
  const response = await requestBlob(
    `/api/resume/rewrites/${encodeURIComponent(rewriteId)}/export?format=${format}`,
    { timeoutMs: 120_000 },
  );
  const disposition = response.headers.get("content-disposition") || "";
  const match = disposition.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i);
  const filename = match?.[1] ? decodeURIComponent(match[1]) : `notetooffer-resume.${format}`;
  return { blob: response.blob, filename };
}

async function requestBlob(
  path: string,
  options: { timeoutMs?: number } = {},
): Promise<{ blob: Blob; headers: Headers }> {
  const timeoutMs = options.timeoutMs ?? 120_000;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const run = async (retry: boolean): Promise<{ blob: Blob; headers: Headers }> => {
    const headers: Record<string, string> = {};
    const token = getAccessToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    const response = await apiFetch(apiUrl(path), {
      method: "GET",
      headers,
      cache: "no-store",
      credentials: "omit",
      signal: controller.signal,
    });
    if (response.status === 401 && retry && getRefreshToken()) {
      await refreshTokens();
      return run(false);
    }
    if (!response.ok) {
      const payload = await response.json().catch(() => null);
      const parsed = parseErrorPayload(payload);
      throw new ApiError(response.status, parsed.code, parsed.message, payload);
    }
    return { blob: await response.blob(), headers: response.headers };
  };
  try {
    return await run(true);
  } catch (error) {
    if (error instanceof ApiError) throw error;
    if (error instanceof DOMException && error.name === "AbortError") {
      throw new ApiError(0, "TIMEOUT", "The export took too long. You can retry without a second charge.", error);
    }
    throw new ApiError(0, "NETWORK", "The export could not reach the server.", error);
  } finally {
    clearTimeout(timer);
  }
}


/* ----------------------------- billing ------------------------------ */

export async function fetchPaywallEntitlements(): Promise<PaywallEntitlements> {
  return request<PaywallEntitlements>("/api/paywall/entitlements", { timeoutMs: 10_000 });
}
