export interface AuthTokens {
  access_token: string;
  refresh_token: string;
  expires_at?: string;
}

export interface Account {
  id: string;
  email: string;
  username: string;
  display_name: string;
  has_password: boolean;
  email_verified: boolean;
  email_verified_at: string;
  needs_verification: boolean;
  is_device: boolean;
  created_at: string;
}

export interface AuthResult {
  account: Account;
  tokens: AuthTokens;
}

export interface Direction {
  raw: string;
  normalized_title: string;
  level: "entry" | "mid" | "senior" | string;
  confidence: "high" | "medium" | "low" | string;
}

export interface DirectionResult {
  kind: "single" | "multiple" | "unclear" | "invalid";
  directions: Direction[];
  needs_choice: boolean;
  normalized_title: string;
  note: string;
}

export type ReviewKind = "full" | "align" | "diag";
export type ReviewStatus = "queued" | "running" | "done" | "failed";

export interface Snapshot {
  snapshot_id: string;
  source_history_id: string;
  cleaned_text: string;
  preprocessing_notes?: string;
  created_at?: string;
  units?: Unit[];
}

export interface Unit {
  id: string;
  kind: string;
  section?: string;
  text: string;
}

export interface QuickCheckParse {
  ok: boolean;
  pages?: number;
  words?: number;
  warnings?: string[];
}

export interface QuickCheckStructure {
  ok: boolean;
  issues?: string[];
  sections_found?: number;
  bullets?: number;
}

export interface QuickCheckKeywords {
  coverage: number;
  missing_top: string[];
}

export interface QuickCheckResult {
  score: number;
  parse: QuickCheckParse;
  structure: QuickCheckStructure;
  keywords: QuickCheckKeywords;
  upsell?: string;
}

export interface PlaceholderToken {
  token: string;
  question_id?: string;
}

export interface RevisionOperation {
  revision_id: string;
  finding_ids?: string[];
  category?: string;
  operation: "replace" | "insert_before" | "insert_after" | "delete" | "move" | string;
  target_source_id: string;
  target_text_head?: string;
  replacement_text?: string | null;
  destination_source_id?: string;
  reason?: string;
  missing_facts?: string[];
  placeholder_tokens?: Array<PlaceholderToken | string>;
  question_ids?: string[];
  application_status?: "ready_to_apply" | "requires_confirmation" | "blocked_pending_information" | string;
  application_order?: number;
  depends_on_revision_ids?: string[];
  original_text?: string;
  target_mismatch?: boolean;
  hidden?: boolean;
  priority?: string;
  expert_ids?: string[];
  jd_requirement_ids?: string[];
  requires_candidate_confirmation?: boolean;
}

export interface ScoreDimension {
  dimension_id: string;
  original_score?: number | null;
  projected_score?: number | null;
  conditional_projected_score?: number | null;
}

export interface Scorecard {
  dimensions?: ScoreDimension[];
  original_overall?: number;
  projected_overall?: number;
  conditional_overall?: number;
  overall_delta?: number;
  assessed_weight_percent?: number;
  primary_projection_revision_ids?: string[];
}

export interface Finding {
  finding_id?: string;
  type?: string;
  title?: string;
  summary?: string;
  statement?: string;
  observation?: string;
  description?: string;
  explanation?: string;
  practical_impact?: string;
  recommendation?: string;
  priority?: string;
  status?: string;
  evidence_status?: string;
  expert_ids?: string[];
  dimensions?: string[];
  jd_requirement_ids?: string[];
  evidence_refs?: string[];
  resume_source_ids?: string[];
}

export interface CandidateQuestion {
  question_id?: string;
  question?: string;
  text?: string;
  why_it_matters?: string;
  context?: string;
  priority?: string;
  suggested_answer?: string;
  suggestion_note?: string;
  related_finding_ids?: string[];
  related_revision_ids?: string[];
}

export interface KeywordPlan {
  terms_to_add_or_strengthen?: unknown[];
  terms_not_to_claim_without_evidence?: unknown[];
  [key: string]: unknown;
}

export interface ReviewOutput {
  scorecard?: Scorecard;
  revision_operations?: RevisionOperation[];
  findings?: Finding[];
  questions?: CandidateQuestion[];
  candidate_questions?: CandidateQuestion[];
  keyword_plan?: KeywordPlan;
  no_evidence_terms?: unknown[];
  structure_recommendations?: Record<string, unknown>;
  synthesis?: Record<string, unknown>;
  input_status?: Record<string, unknown>;
  job_description_basis?: Record<string, unknown>;
  limitations?: unknown[];
  [key: string]: unknown;
}

export interface ReviewData extends ReviewOutput {
  review_id: string;
  status: ReviewStatus;
  kind: ReviewKind | string;
  target_role?: string;
  company_name?: string;
  created_at?: string;
  completed_at?: string;
  estimated_seconds?: number;
  progress_chars?: number;
  error?: string;
  error_code?: string;
  error_detail?: string;
  retryable?: boolean;
  report_language?: string;
  resume_language?: string;
  output_language?: string;
  /** Present only in the contract's nested shape; the live API is flat. */
  review?: Record<string, unknown>;
  output?: ReviewOutput;
}

export interface UnitsResponse {
  units: Unit[];
}

export interface PromoMe {
  invite_code: string;
  credits: {
    align: number;
    direction: number;
    coach: number;
    [key: string]: number;
  };
  grants: Array<{
    type: string;
    amount: number;
    source: string;
    created_at: string;
  }>;
  codes_used: number;
  pending_claims: number;
}

export interface HomeStatus {
  tier?: string;
  review_remaining?: number;
  review_quota?: Record<string, unknown>;
  generate_remaining?: number;
  recent_review?: {
    review_id: string;
    status: string;
    kind: string;
    created_at: string;
  };
  recent_review_id?: string;
  payments_enabled?: boolean;
  [key: string]: unknown;
}

export interface CreateReviewInput {
  snapshot_id: string;
  target_role: string;
  jd_text: string;
  company_name: string;
  kind: ReviewKind;
  report_language: "en" | "zh";
  resume_language: "en" | "zh";
  output_language: "en" | "zh";
  confirm_similar: boolean;
  idempotency_key: string;
}

export interface CreateReviewResponse {
  review_id?: string;
  status?: ReviewStatus;
  estimated_seconds?: number;
  requires_confirmation?: boolean;
  similar_to?: Record<string, unknown>;
  message?: string;
}

export interface HistoryVersion {
  id: string;
  title?: string;
  source?: string;
  created_at?: string;
  [key: string]: unknown;
}

/* ------------------------------ P1 ------------------------------ */

export interface TimelineEvent {
  kind: string;
  id: string;
  at: string;
  title: string;
  sub?: string | null;
  ref_id?: string | null;
  has_coach?: boolean | null;
}

export interface TimelinePage {
  events: TimelineEvent[];
  next_cursor?: string | null;
}

export interface Capture {
  id: string;
  occurred_at: string;
  captured_at?: string;
  transcript_text: string;
  organized_json?: string;
  tags?: string[];
  sensitive_level?: string;
  origin?: string;
  origin_ref?: string;
  created_at?: string;
  coach_text?: string;
  display_text?: string;
}

export interface CaptureSaveResult {
  capture: Capture;
  reused?: boolean;
}

export interface CoachVersion {
  version_id?: string;
  version?: number;
  source?: string;
  status?: string;
  metrics_to_track?: string[];
  how_to_complete?: string[];
  career_contribution?: string;
  next_actions?: string[];
  editable_note?: string;
  edited_text?: string;
  input?: Record<string, unknown>;
  prompt_version?: string;
  model?: string;
  created_at?: string;
}

export interface CoachState {
  note_id: string;
  current_version?: number;
  latest?: CoachVersion | null;
  versions?: CoachVersion[];
  generated?: boolean;
  quota?: Record<string, unknown>;
}

export interface InterviewQuota {
  paid?: boolean;
  tier?: string;
  source?: string;
  sku?: string;
  quick_left?: number;
  full_left?: number;
  quick_limit?: number;
  full_limit?: number;
  quick_used?: number;
  full_used?: number;
  pack_left?: number;
  pack_size?: number;
  [key: string]: unknown;
}

export interface InterviewSession {
  id: string;
  mode?: string;
  type?: string;
  scene?: { key?: string; name?: string } | string;
  persona?: string;
  interviewer?: string;
  state?: string;
  q_total?: number;
  q_index?: number;
  remaining_sec?: number;
  round?: string;
  followup_tier?: string;
  planned_questions?: number;
  has_report?: boolean;
  report_pending?: boolean;
  [key: string]: unknown;
}

export interface InterviewQuestion {
  qid?: string;
  question?: string;
  kind?: string;
  intent?: string;
  test_points?: string[];
  source?: string;
  [key: string]: unknown;
}

export interface InterviewProgress {
  answered?: number;
  total?: number;
  followups_used?: number;
  followups_max?: number;
  [key: string]: unknown;
}

export interface InterviewCreateResult {
  session?: InterviewSession;
  first?: InterviewQuestion;
  entitlement?: Record<string, unknown>;
  quota?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface InterviewAnswerResult {
  session_id?: string;
  answered_qid?: string;
  next?: string;
  question?: InterviewQuestion | null;
  progress?: InterviewProgress;
  eval?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface InterviewDimension {
  dim?: string;
  name?: string;
  level?: string;
  score?: number;
  [key: string]: unknown;
}

export interface InterviewAnswer {
  qid?: string;
  kind?: string;
  question?: string;
  answer?: string;
  score?: number;
  comment?: string;
  reference_answer?: string;
  growth_advice?: string;
  dimension?: string;
  difficulty?: string;
  [key: string]: unknown;
}

export interface InterviewReport {
  rubric?: string;
  verdict?: string;
  score?: number;
  score_display?: number;
  summary?: string;
  dimensions?: InterviewDimension[];
  pressure_index?: Record<string, unknown>;
  answers?: InterviewAnswer[];
  scene?: string;
  persona?: string;
  mode?: string;
  seat_name?: string;
  main_interviewer?: string;
  generated_at?: string;
  suggestions?: unknown[];
  best_answers?: unknown[];
  coverage?: Record<string, unknown>;
  warnings?: string[];
  [key: string]: unknown;
}

export interface JobItem {
  id: string;
  source?: string;
  company?: string;
  title?: string;
  location?: string;
  remote?: boolean;
  url?: string;
  posted_at?: string;
  summary?: string;
  skills?: string[];
  visa_signal?: string;
  h1b_approvals?: number;
  h1b_fy?: number;
  h1b_note?: string;
  match_score?: number;
  matched_keywords?: string[];
  match_tags?: string[];
  saved?: boolean;
  save_status?: string;
}

export interface JobPage {
  items?: JobItem[];
  next_cursor?: string;
  total?: number;
  resume_skills?: string[];
  note?: string;
}

export interface JobDirectionCard {
  direction: string;
  label?: string;
  count?: number;
  items?: JobItem[];
  suggested?: boolean;
  company_filter?: string;
  position_filter?: string;
  push_enabled?: boolean;
  new_count?: number;
}

export interface JobDetail extends JobItem {
  description?: string;
  fetched_at?: string;
  match_reason?: string;
  apply_note?: string;
}

export interface JobSaveResult {
  saved?: boolean;
  status?: string;
  job_id?: string;
  created?: boolean;
  note?: string;
}

export interface PromoClaimResult {
  ok?: boolean;
  status?: string;
  claim_id?: string;
  granted?: Record<string, number>;
  post_key?: string;
}

export interface GenerateQuota {
  tier?: string;
  generate_remaining?: number;
  consumes_per_new_version?: number;
  free_retry_same_submission?: boolean;
  generate_quota?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface ReviewSubmission {
  submission_id: string;
  approved_count?: number;
  needs_info_count?: number;
}

export interface RewriteData {
  rewrite_id: string;
  status?: string;
  new_history_id?: string;
  template_id?: string;
  error?: string;
  error_code?: string;
  error_detail?: string;
  retryable?: boolean;
  applied_count?: number;
  skipped_count?: number;
  quota_counted?: boolean;
  resume_language?: string;
  full_text?: string;
  [key: string]: unknown;
}

export interface RewriteExport {
  blob: Blob;
  filename: string;
}

export interface PaywallEntitlements {
  tier?: string;
  v71_tier?: string;
  entitlements?: Array<{
    sku?: string;
    source?: string;
    expires_at?: string;
  }>;
  subscription?: {
    sku?: string;
    period_end?: string;
    auto_renew?: boolean;
    locked_price?: number | null;
  } | null;
  [key: string]: unknown;
}
