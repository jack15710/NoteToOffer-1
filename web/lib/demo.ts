import type { ReviewData, RevisionOperation, Unit } from "./types";

/**
 * Fixture data for local visual QA of the editor. Enabled only with
 * NEXT_PUBLIC_DEMO_MODE=1 and addressed by id `demo-full`.
 */
export function isDemoMode(): boolean {
  return process.env.NEXT_PUBLIC_DEMO_MODE === "1";
}

export function isDemoId(id: string | null | undefined): boolean {
  return Boolean(isDemoMode() && id && id.startsWith("demo"));
}

export const DEMO_REVIEW_ID = "demo-full";

export const demoUnits: Unit[] = [
  { id: "R001", kind: "paragraph", section: "header", text: "Alex Chen · San Francisco, CA" },
  { id: "R002", kind: "paragraph", section: "header", text: "alex.chen@example.com · (415) 555-0123 · linkedin.com/in/alexchen" },
  { id: "R003", kind: "heading", section: "summary", text: "# SUMMARY" },
  {
    id: "R004",
    kind: "paragraph",
    section: "summary",
    text: "Software engineer focused on payments and data platforms. Comfortable owning a problem end to end and working with product and design.",
  },
  { id: "R005", kind: "heading", section: "experience", text: "# EXPERIENCE" },
  { id: "R006", kind: "entry_heading", section: "experience", text: "Software Engineer, Acme Corp (2021 - 2024)" },
  {
    id: "R007",
    kind: "bullet",
    section: "experience",
    text: "- Built a payment reconciliation service processing 50,000 transactions daily, reducing failures from 2% to 0.5%",
  },
  {
    id: "R008",
    kind: "bullet",
    section: "experience",
    text: "- Led migration of the reporting pipeline to Python and SQL, cutting runtime by 40%",
  },
  {
    id: "R009",
    kind: "bullet",
    section: "experience",
    text: "- Partnered with product and design teams to launch three customer-facing features",
  },
  { id: "R010", kind: "heading", section: "education", text: "# EDUCATION" },
  { id: "R011", kind: "entry_heading", section: "education", text: "B.S. Computer Science, University of California (2017 - 2021)" },
  { id: "R012", kind: "heading", section: "skills", text: "# SKILLS" },
  { id: "R013", kind: "skills", section: "skills", text: "Python, SQL, JavaScript, React, AWS, Docker, data analysis" },
];

const operations: RevisionOperation[] = [
  {
    revision_id: "E001",
    operation: "replace",
    target_source_id: "R004",
    target_text_head: "Software engineer focused on payments",
    replacement_text:
      "Payments-focused software engineer with 4 years of experience building reliable reconciliation and reporting systems. Partners with product and design to ship measurable outcomes.",
    category: "summary",
    reason: "The summary is generic. Lead with the domain and the evidence already in the experience section.",
    application_status: "ready_to_apply",
    application_order: 1,
    priority: "P1",
    finding_ids: ["F001"],
    placeholder_tokens: [],
  },
  {
    revision_id: "E002",
    operation: "replace",
    target_source_id: "R007",
    target_text_head: "Built a payment reconciliation service",
    replacement_text:
      "- Built a payment reconciliation service processing 50,000 transactions daily, reducing failures from 2% to 0.5% and saving [CONFIRM: hours per week] of manual review",
    category: "quantification",
    reason: "The outcome is strong but the operational saving is missing. Add the verified time saved.",
    application_status: "requires_confirmation",
    application_order: 2,
    priority: "P1",
    finding_ids: ["F002"],
    placeholder_tokens: [{ token: "[CONFIRM: hours per week]", question_id: "Q001" }],
  },
  {
    revision_id: "E003",
    operation: "replace",
    target_source_id: "R008",
    target_text_head: "Led migration of the reporting pipeline",
    replacement_text:
      "- Led the migration of the reporting pipeline to Python and SQL, cutting runtime by 40% for a 12-person analytics team",
    category: "wording",
    reason: "Add the scale of the team that benefited. Confirm the team size before claiming it.",
    application_status: "requires_confirmation",
    application_order: 3,
    priority: "P2",
    finding_ids: ["F003"],
    placeholder_tokens: [{ token: "[CONFIRM: team size]", question_id: "Q002" }],
  },
  {
    revision_id: "E004",
    operation: "replace",
    target_source_id: "R009",
    target_text_head: "Partnered with product and design",
    replacement_text:
      "- Partnered with product and design to launch three customer-facing features, including an A/B tested checkout flow",
    category: "keyword",
    reason: "A/B testing appears in the JD and is supported by the checkout work. Name it honestly.",
    application_status: "ready_to_apply",
    application_order: 4,
    priority: "P1",
    finding_ids: ["F004"],
    placeholder_tokens: [],
  },
  {
    revision_id: "E005",
    operation: "replace",
    target_source_id: "R013",
    target_text_head: "Python, SQL, JavaScript",
    replacement_text: "Python, SQL, JavaScript, React, AWS, Docker, A/B testing, stakeholder communication",
    category: "skills",
    reason: "Surface the JD terms that the experience already demonstrates.",
    application_status: "ready_to_apply",
    application_order: 5,
    priority: "P2",
    finding_ids: ["F004"],
    placeholder_tokens: [],
  },
  {
    revision_id: "E006",
    operation: "insert_after",
    target_source_id: "R009",
    target_text_head: "Partnered with product and design",
    replacement_text:
      "- Mentored two junior engineers and introduced a SQL review checklist adopted by the team",
    category: "positioning",
    reason: "Leadership is a JD requirement. This adds a concrete, checkable leadership example.",
    application_status: "requires_confirmation",
    application_order: 6,
    priority: "P2",
    finding_ids: ["F005"],
    placeholder_tokens: [{ token: "[CONFIRM: team size]", question_id: "Q003" }],
  },
];

export const demoReview: ReviewData = {
  review_id: DEMO_REVIEW_ID,
  status: "done",
  kind: "full",
  target_role: "Senior Software Engineer",
  company_name: "Northstar Pay",
  created_at: new Date(Date.now() - 1000 * 60 * 12).toISOString(),
  completed_at: new Date(Date.now() - 1000 * 60 * 8).toISOString(),
  report_language: "en",
  resume_language: "en",
  scorecard: {
    dimensions: [
      { dimension_id: "JOB_ALIGNMENT", original_score: 58, projected_score: 74, conditional_projected_score: 70 },
      { dimension_id: "EVIDENCE_AND_CREDIBILITY", original_score: 66, projected_score: 78, conditional_projected_score: 72 },
      { dimension_id: "ACHIEVEMENT_AND_BUSINESS_IMPACT", original_score: 64, projected_score: 76, conditional_projected_score: 70 },
      { dimension_id: "SCREENING_READINESS", original_score: 70, projected_score: 82, conditional_projected_score: 78 },
      { dimension_id: "CLARITY_AND_POSITIONING", original_score: 62, projected_score: 76, conditional_projected_score: 72 },
    ],
    original_overall: 63.6,
    projected_overall: 76.6,
    overall_delta: 13,
    assessed_weight_percent: 100,
    primary_projection_revision_ids: ["E001", "E002", "E004", "E005"],
  },
  revision_operations: operations,
  findings: [
    {
      finding_id: "F001",
      type: "positioning",
      title: "The summary does not name the domain or the level",
      explanation:
        "The headline says “software engineer” without the payments domain, scale, or seniority target. A recruiter has to infer all three from the experience section.",
      practical_impact: "The first six seconds are spent reconstructing your fit instead of confirming it.",
      recommendation: "Lead with payments, scope, and the outcome you are known for.",
      priority: "P1",
      expert_ids: ["HR_EXPERT", "HIRING_MANAGER"],
      evidence_status: "partially_demonstrated",
      resume_source_ids: ["R004"],
    },
    {
      finding_id: "F002",
      type: "missing_evidence",
      title: "The reconciliation result stops at failure rate",
      explanation:
        "The 2% to 0.5% result is credible. The operational time saved is implied but never stated, so the business impact is smaller than it likely was.",
      practical_impact: "A hiring manager cannot compare the scope with the role's ownership expectations.",
      recommendation: "Add the verified hours per week saved by the automated reconciliation.",
      priority: "P1",
      expert_ids: ["HIRING_MANAGER", "COMPANY_EXECUTIVE"],
      evidence_status: "partially_demonstrated",
      resume_source_ids: ["R007"],
    },
    {
      finding_id: "F003",
      type: "scope",
      title: "Migration impact is missing the scale of the team",
      explanation:
        "A 40% runtime reduction is meaningful, but the resume does not say who benefited or how large the system was.",
      practical_impact: "The result reads as a personal optimization rather than a platform change.",
      recommendation: "Confirm the number of analysts or services affected and add it to the bullet.",
      priority: "P2",
      expert_ids: ["HIRING_MANAGER"],
      evidence_status: "missing",
      resume_source_ids: ["R008"],
    },
    {
      finding_id: "F004",
      type: "jd_mismatch",
      title: "JD keywords are supported but not surfaced",
      explanation:
        "The JD asks for A/B testing and stakeholder communication. The checkout launch is evidence for both, but the resume never uses the terms.",
      practical_impact: "Keyword screening may reject a candidate whose experience actually matches.",
      recommendation: "Use the JD terminology in the bullet and skills line where the evidence supports it.",
      priority: "P1",
      expert_ids: ["AI_SCREENING_EXPERT"],
      evidence_status: "demonstrated",
      resume_source_ids: ["R009", "R013"],
    },
    {
      finding_id: "F005",
      type: "leadership",
      title: "Leadership is claimed by seniority, not by evidence",
      explanation:
        "The resume shows ownership but not mentoring, standards, or influence beyond the immediate team. The JD expects senior-level scope.",
      practical_impact: "The panel may read the candidate as a strong mid-level engineer rather than a senior hire.",
      recommendation: "Add one concrete example of mentoring or setting a team standard.",
      priority: "P2",
      expert_ids: ["INITIAL_INTERVIEWER", "HIRING_MANAGER"],
      evidence_status: "missing",
      resume_source_ids: ["R006", "R009"],
    },
  ],
  questions: [
    {
      question_id: "Q001",
      question: "How many hours per week did the automated reconciliation save?",
      why_it_matters: "This turns a reliability result into a business outcome the panel can compare with the role.",
      priority: "P1",
      related_finding_ids: ["F002"],
      suggested_answer: "We saved the finance team about 6 hours per week.",
    },
    {
      question_id: "Q002",
      question: "How many analysts used the reporting pipeline after the migration?",
      why_it_matters: "The scale tells the panel whether this was a local fix or a platform change.",
      priority: "P2",
      related_finding_ids: ["F003"],
      suggested_answer: "About 12 analysts across two teams.",
    },
    {
      question_id: "Q003",
      question: "What did you do to mentor or set a standard for the team?",
      why_it_matters: "The target level expects evidence of scope beyond individual delivery.",
      priority: "P2",
      related_finding_ids: ["F005"],
      suggested_answer: "I mentored two junior engineers and introduced a SQL review checklist.",
    },
  ],
  keyword_plan: {
    terms_to_add_or_strengthen: [
      { term: "A/B testing", target_source_id: "R009", requires_candidate_confirmation: false },
      { term: "stakeholder communication", target_source_id: "R004", requires_candidate_confirmation: false },
      { term: "SQL", target_source_id: "R013", requires_candidate_confirmation: false },
      { term: "mentoring", target_source_id: "R009", requires_candidate_confirmation: true },
    ],
    terms_not_to_claim_without_evidence: ["Kubernetes", "team management", "budget ownership"],
  },
  no_evidence_terms: ["Kubernetes", "team management", "budget ownership"],
  synthesis: {
    overall_recommendation: "advance_with_reservations",
    recommendation_rationale:
      "The candidate has the technical depth and outcomes the role needs. The resume undersells the domain, the operational impact, and the senior-level scope.",
    confidence: "medium",
    agreement_summary: "All five seats agree the payments experience is relevant; four ask for clearer scope.",
    highest_impact_revision_ids: ["E001", "E002", "E004"],
  },
  limitations: [
    "The review cannot verify whether the stated metrics are accurate; it only checks that they are specific and consistent.",
    "The JD used in this demo is a sample, not an employer-provided description.",
  ],
};

export function demoReviewFor(id: string): ReviewData {
  return { ...demoReview, review_id: id };
}

export function demoUnitsFor(): Unit[] {
  return demoUnits.map((unit) => ({ ...unit }));
}
