import type { Metadata } from "next";
import Link from "next/link";
import { MarketingShell } from "@/components/site-footer";
import { ButtonLink } from "@/components/ui/button";
import { ReportMock } from "@/components/marketing/report-mock";
import { EditorMock } from "@/components/marketing/editor-mock";
import {
  ArrowRight,
  Check,
  CheckCircle,
  Shield,
  Sparkles,
  Target,
  Layers,
  Lock,
  Zap,
  FileText,
} from "@/components/icons";

export const metadata: Metadata = {
  title: {
    absolute: "ATS Resume Checker & Evidence-Based Resume Review — NoteToOffer",
  },
  description:
    "Free anonymous ATS resume check: see your score, the three issues blocking you, and your job-description keyword gaps. Then get a five-seat review and an editable rewrite plan.",
  alternates: {
    canonical: "/",
    languages: {
      "en-US": "/",
      "zh-Hans": "https://www.notetooffer.com/zh/",
      "x-default": "/",
    },
  },
  openGraph: {
    title: "ATS Resume Checker & Evidence-Based Resume Review — NoteToOffer",
    description:
      "See what a recruiter screen sees. Free anonymous resume check, then an evidence-backed review and editable rewrite plan.",
    url: "/",
    type: "website",
  },
};

const faqs = [
  {
    question: "Is the anonymous resume check really free?",
    answer:
      "Yes. The anonymous check runs on rules, not a language model. It parses your resume text, checks standard section structure and bullet quality, and compares keyword coverage when you add a job description. No account and no payment are required.",
  },
  {
    question: "Is my resume uploaded when I use the free check?",
    answer:
      "PDF and DOCX files are parsed in your browser. Only the extracted text is sent to our API for the rule-based check, and anonymous check text is not stored. If you paste text, the same rule applies.",
  },
  {
    question: "What does the resume score actually measure?",
    answer:
      "It measures how readable your resume is to an ATS-style parser, how well it follows standard section structure, the quality of your bullet points, and how much of the job description's vocabulary your resume covers. It is a screening signal, not a hiring decision or a guarantee.",
  },
  {
    question: "How is this different from an AI resume writer?",
    answer:
      "NoteToOffer starts with a review, not a rewrite. The full review shows what a five-seat hiring panel would flag, ties every suggestion to a block in your resume, and requires you to confirm any fact it cannot verify. It will not invent metrics for you.",
  },
  {
    question: "Do I need an account to use the full review?",
    answer:
      "Yes. A free account lets you save a resume snapshot, run a full review, and use the three-pane editor. Registration also includes one free quick-alignment credit when available.",
  },
  {
    question: "Can I download my resume as PDF or DOCX?",
    answer:
      "Free accounts can preview the edited resume with a watermark. PDF and DOCX downloads are part of the Standard membership. Web payments are rolling out; join the waitlist from the pricing page and we will email you when they open.",
  },
  {
    question: "Is this guaranteed to pass an ATS?",
    answer:
      "No product can guarantee that. We check the issues that most commonly break parsing and screening — non-standard section names, long bullets, missing contact details, and keyword gaps — so you can remove avoidable risk.",
  },
];

const faqJsonLd = {
  "@context": "https://schema.org",
  "@type": "FAQPage",
  mainEntity: faqs.map((faq) => ({
    "@type": "Question",
    name: faq.question,
    acceptedAnswer: { "@type": "Answer", text: faq.answer },
  })),
};

const appJsonLd = {
  "@context": "https://schema.org",
  "@type": "WebApplication",
  name: "NoteToOffer",
  url: "https://app.notetooffer.com/",
  applicationCategory: "BusinessApplication",
  operatingSystem: "Web",
  browserRequirements: "Requires JavaScript",
  description:
    "An ATS resume checker and evidence-based resume review for job seekers: anonymous screening, five-seat review, keyword gaps, and an editable rewrite plan.",
  offers: {
    "@type": "Offer",
    price: "0",
    priceCurrency: "USD",
    description: "Free anonymous resume check.",
  },
  featureList: [
    "Anonymous ATS resume check",
    "Job-description keyword coverage",
    "Five-seat resume review",
    "Three-pane resume editor",
    "Evidence-backed rewrite suggestions",
  ],
};

export default function LandingPage() {
  return (
    <MarketingShell>
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: JSON.stringify(appJsonLd) }}
      />
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: JSON.stringify(faqJsonLd) }}
      />

      {/* Hero */}
      <section className="relative overflow-hidden">
        <div
          className="pointer-events-none absolute inset-0 -z-10 bg-[radial-gradient(900px_520px_at_80%_-10%,rgba(232,93,42,0.13),transparent_60%),radial-gradient(680px_480px_at_0%_25%,rgba(194,65,12,0.05),transparent_65%)]"
          aria-hidden="true"
        />
        <div className="container-page grid gap-14 pb-16 pt-12 sm:pb-20 sm:pt-16 lg:grid-cols-[1.04fr_0.96fr] lg:items-center lg:gap-16 lg:pb-24 lg:pt-20">
          <div>
            <p className="eyebrow">
              <span className="flex h-5 w-5 items-center justify-center rounded-full bg-accent-soft">
                <Sparkles size={12} />
              </span>
              Free anonymous ATS check · no account
            </p>

            <h1 className="display mt-5 max-w-[16ch] text-[2.6rem] font-semibold leading-[1.03] text-ink sm:text-6xl lg:text-[4.15rem]">
              Know what to fix <span className="text-accent">before</span> a recruiter sees it.
            </h1>

            <p className="mt-6 max-w-[54ch] text-[17px] leading-8 text-ink-mid sm:text-lg">
              Paste your resume and a target role. Get a free, private screening in seconds — the
              issues that break a scan, the keywords you are missing, and the evidence a hiring
              panel would ask for.
            </p>

            <div className="mt-8 flex flex-col gap-3 sm:flex-row sm:items-center">
              <ButtonLink
                href="/ats-resume-checker"
                size="lg"
                iconLeft={<Sparkles size={18} />}
                iconRight={<ArrowRight size={18} />}
              >
                Check my resume free
              </ButtonLink>
              <ButtonLink href="/register" size="lg" variant="secondary">
                Create a free account
              </ButtonLink>
            </div>

            <p className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-ink-low">
              <span className="inline-flex items-center gap-1.5">
                <Check size={13} className="text-success" /> No upload stored
              </span>
              <span className="inline-flex items-center gap-1.5">
                <Check size={13} className="text-success" /> PDF parsed on your device
              </span>
              <span className="inline-flex items-center gap-1.5">
                <Check size={13} className="text-success" /> No model call
              </span>
            </p>

            <p className="mt-6 max-w-[58ch] border-l-2 border-line pl-4 text-xs leading-5 text-ink-low">
              The anonymous check is rule-based: parseability, structure, and keyword coverage.
              Full reviews use a five-seat panel and are saved to your account.
            </p>
          </div>

          <div>
            <ReportMock />
            <p className="mt-3 text-center text-[11px] text-ink-faint">
              Sample report. Your score depends on your resume and the job description you add.
            </p>
          </div>
        </div>

        <div className="border-y border-line bg-paper-card/60">
          <div className="container-page grid grid-cols-2 gap-px py-5 sm:grid-cols-4">
            {[
              ["Parsed in your browser", "PDF & DOCX text stays local"],
              ["Rules, not a model", "Anonymous check is deterministic"],
              ["Evidence first", "No invented metrics"],
              ["Built for the desktop", "Edit long text side by side"],
            ].map(([title, body]) => (
              <div key={title} className="px-2 py-2 sm:px-4">
                <p className="text-xs font-semibold text-ink">{title}</p>
                <p className="mt-0.5 text-[11px] leading-5 text-ink-low">{body}</p>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* How it works */}
      <section id="how" className="scroll-mt-24 py-16 sm:py-24">
        <div className="container-page">
          <div className="max-w-2xl">
            <p className="eyebrow">How it works</p>
            <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink sm:text-4xl">
              Three steps from “maybe” to a resume that earns the screen.
            </h2>
            <p className="mt-4 text-[15px] leading-7 text-ink-mid">
              Start with the free check. If you want the full review, create an account and work
              through suggestions block by block — with undo, keyword tracking, and an export gate
              that stops placeholder text from slipping into a final file.
            </p>
          </div>

          <ol className="mt-10 grid gap-5 md:grid-cols-3">
            {[
              {
                number: "01",
                title: "Paste or upload",
                body: "Drop in a PDF or DOCX, or paste the text. Your file is parsed on this device; only text is sent for the check.",
                icon: FileText,
              },
              {
                number: "02",
                title: "See the blockers",
                body: "Get a score, the three highest-leverage fixes, and — if you add a job description — the exact keywords you are missing.",
                icon: Target,
              },
              {
                number: "03",
                title: "Fix with evidence",
                body: "Open a full review, apply suggestions to the matching block, confirm the facts only you know, and preview the result.",
                icon: Layers,
              },
            ].map((step) => {
              const Icon = step.icon;
              return (
                <li key={step.number} className="card-surface relative overflow-hidden p-6">
                  <span aria-hidden="true" className="absolute right-5 top-4 font-serif text-5xl font-semibold text-ink-faint">
                    {step.number}
                  </span>
                  <span className="flex h-10 w-10 items-center justify-center rounded-tile bg-accent-soft text-accent">
                    <Icon size={19} />
                  </span>
                  <h3 className="mt-5 text-lg font-semibold text-ink">{step.title}</h3>
                  <p className="mt-2 text-sm leading-6 text-ink-mid">{step.body}</p>
                </li>
              );
            })}
          </ol>

          <div className="mt-8">
            <ButtonLink href="/ats-resume-checker" variant="primary" iconRight={<ArrowRight size={16} />}>
              Run the free check
            </ButtonLink>
          </div>
        </div>
      </section>

      {/* Why */}
      <section id="why" className="scroll-mt-24 border-y border-line bg-paper-card/50 py-16 sm:py-24">
        <div className="container-page grid gap-12 lg:grid-cols-[0.8fr_1.2fr] lg:gap-16">
          <div>
            <p className="eyebrow">Why NoteToOffer</p>
            <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink sm:text-4xl">
              A review that respects the facts.
            </h2>
            <p className="mt-4 max-w-md text-[15px] leading-7 text-ink-mid">
              Most tools generate confident prose and leave you to guess whether it is true. We
              show the gap, quote the block, and ask you to confirm anything the resume does not
              already prove.
            </p>
            <div className="mt-6 rounded-card border border-accent/15 bg-accent-soft/60 p-4">
              <p className="flex items-center gap-2 text-sm font-semibold text-accent-ink">
                <Lock size={15} />
                Placeholders block export
              </p>
              <p className="mt-1 text-xs leading-5 text-accent-ink">
                If a suggestion contains [CONFIRM: …], the download stays locked until you replace
                it with a fact you can stand behind.
              </p>
            </div>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            {[
              {
                icon: Shield,
                title: "Evidence, not filler",
                body: "Suggestions are tied to findings and to a specific resume block. If a fact is missing, you get a question — not a made-up number.",
              },
              {
                icon: Target,
                title: "Keyword coverage in context",
                body: "We compare the job description's terms to your resume, then show what is missing and where your existing evidence can honestly support it.",
              },
              {
                icon: Layers,
                title: "A five-seat panel",
                body: "Screening, HR, the hiring manager, the interviewer, and the executive each read the resume. The report consolidates what they agree on.",
              },
              {
                icon: Zap,
                title: "Apply, undo, keep moving",
                body: "The editor keeps your words editable. Apply a suggestion, undo it, or type your own — the preview and export follow your blocks.",
              },
            ].map((item) => {
              const Icon = item.icon;
              return (
                <div key={item.title} className="card-surface p-5">
                  <span className="flex h-9 w-9 items-center justify-center rounded-tile bg-paper-sunk text-accent">
                    <Icon size={17} />
                  </span>
                  <h3 className="mt-4 text-[15px] font-semibold text-ink">{item.title}</h3>
                  <p className="mt-1.5 text-[13px] leading-6 text-ink-mid">{item.body}</p>
                </div>
              );
            })}
          </div>
        </div>
      </section>

      {/* Editor */}
      <section id="editor" className="scroll-mt-24 bg-ink py-16 text-paper sm:py-24">
        <div className="container-page">
          <div className="grid gap-6 lg:grid-cols-[1fr_auto] lg:items-end">
            <div className="max-w-2xl">
              <p className="eyebrow text-accent-fill">The workspace</p>
              <h2 className="display mt-3 text-3xl font-semibold leading-tight sm:text-4xl">
                Suggestions on the left. Your resume in the middle. The gap on the right.
              </h2>
              <p className="mt-4 text-[15px] leading-7 text-paper/70">
                A desktop editor built for the actual job: long text, side-by-side evidence, and a
                score that only moves when the underlying blocks change.
              </p>
            </div>
            <ButtonLink href="/register" variant="secondary" size="lg" className="border-white/20 bg-white/10 text-white hover:bg-white/15">
              Try the editor
            </ButtonLink>
          </div>
          <div className="mt-10">
            <EditorMock />
          </div>
          <div className="mt-6 grid gap-3 text-xs text-paper/60 sm:grid-cols-3">
            <p className="flex items-center gap-2">
              <CheckCircle size={14} className="text-accent-fill" />
              Server-projected score, not a front-end guess
            </p>
            <p className="flex items-center gap-2">
              <CheckCircle size={14} className="text-accent-fill" />
              Undo any applied suggestion
            </p>
            <p className="flex items-center gap-2">
              <CheckCircle size={14} className="text-accent-fill" />
              Watermarked preview until you subscribe
            </p>
          </div>
        </div>
      </section>

      {/* For whom */}
      <section className="py-16 sm:py-24">
        <div className="container-page">
          <div className="grid gap-8 lg:grid-cols-[0.9fr_1.1fr] lg:items-center">
            <div>
              <p className="eyebrow">Who it is for</p>
              <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink sm:text-4xl">
                New grad, career switcher, or ten years in.
              </h2>
              <p className="mt-4 text-[15px] leading-7 text-ink-mid">
                The review is calibrated to your target role and level. Students and early-career
                candidates can lead with projects, coursework, and competitions; experienced
                candidates are measured against the scope of the job.
              </p>
              <p className="mt-4 text-[13px] leading-6 text-ink-low">
                Choose your track in the workspace. The choice changes the review rubric, so the app
                asks you to confirm it before a review starts.
              </p>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              {[
                ["Student / new grad", "Projects, coursework, competitions, and internships count as first-class evidence."],
                ["0–2 years", "Work experience leads; coursework and projects fill the gaps."],
                ["Experienced", "Scope, ownership, and outcomes are measured against the target level."],
                ["Career switcher", "Transferable evidence is mapped to the new role instead of keyword-stuffed."],
              ].map(([title, body], index) => (
                <div key={title} className={`card-surface p-5 ${index === 0 ? "sm:col-span-2" : ""}`}>
                  <div className="flex items-center gap-2">
                    <span className="h-1.5 w-1.5 rounded-full bg-accent" />
                    <h3 className="text-sm font-semibold text-ink">{title}</h3>
                  </div>
                  <p className="mt-1.5 text-[13px] leading-6 text-ink-mid">{body}</p>
                </div>
              ))}
            </div>
          </div>
        </div>
      </section>

      {/* FAQ */}
      <section id="faq" className="scroll-mt-24 border-t border-line bg-paper-card/50 py-16 sm:py-24">
        <div className="container-page grid gap-10 lg:grid-cols-[0.75fr_1.25fr]">
          <div>
            <p className="eyebrow">FAQ</p>
            <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink">
              Questions, answered plainly.
            </h2>
            <p className="mt-4 text-sm leading-6 text-ink-mid">
              Still unsure?{" "}
              <a href="mailto:support@notetooffer.com" className="link">
                Email support
              </a>
              . A human reads it.
            </p>
          </div>
          <div className="divide-y divide-line border-y border-line">
            {faqs.map((faq) => (
              <details key={faq.question} className="group py-4">
                <summary className="flex cursor-pointer list-none items-center justify-between gap-4 text-[15px] font-semibold text-ink [&::-webkit-details-marker]:hidden">
                  {faq.question}
                  <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-line text-ink-low transition group-open:rotate-45">
                    +
                  </span>
                </summary>
                <p className="mt-3 max-w-2xl text-sm leading-7 text-ink-mid">{faq.answer}</p>
              </details>
            ))}
          </div>
        </div>
      </section>

      {/* Final CTA */}
      <section className="relative overflow-hidden py-16 sm:py-24">
        <div
          className="pointer-events-none absolute inset-0 -z-10 bg-[radial-gradient(720px_380px_at_50%_100%,rgba(232,93,42,0.14),transparent_65%)]"
          aria-hidden="true"
        />
        <div className="container-page text-center">
          <p className="eyebrow justify-center">Start with the free check</p>
          <h2 className="display mx-auto mt-3 max-w-3xl text-balance text-3xl font-semibold leading-tight text-ink sm:text-5xl">
            The application is competitive. Make the first six seconds count.
          </h2>
          <p className="mx-auto mt-4 max-w-2xl text-[15px] leading-7 text-ink-mid">
            Find the avoidable blockers now. Keep your file on your device, and only create an
            account when you want the full review and editor.
          </p>
          <div className="mt-8 flex flex-col justify-center gap-3 sm:flex-row">
            <ButtonLink href="/ats-resume-checker" size="lg" iconLeft={<Sparkles size={18} />} iconRight={<ArrowRight size={18} />}>
              Check my resume free
            </ButtonLink>
            <ButtonLink href="/register" size="lg" variant="secondary">
              Create a free account
            </ButtonLink>
          </div>
          <p className="mt-4 text-xs text-ink-low">No credit card. No account for the anonymous check.</p>
        </div>
      </section>
    </MarketingShell>
  );
}
