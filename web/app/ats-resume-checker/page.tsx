import type { Metadata } from "next";
import Link from "next/link";
import { MarketingShell } from "@/components/site-footer";
import { QuickCheckClient } from "@/components/quick-check/quick-check-client";
import { ButtonLink } from "@/components/ui/button";
import { ArrowRight, CheckCircle, FileText, Lock, Shield, Target } from "@/components/icons";

export const metadata: Metadata = {
  title: {
    absolute: "Free ATS Resume Checker — Score & Fix Your Resume | NoteToOffer",
  },
  description:
    "Free ATS resume checker: paste or upload a resume, optionally add a job description, and get a score plus the three issues to fix first. No account, no upload stored.",
  alternates: { canonical: "/ats-resume-checker" },
  openGraph: {
    title: "Free ATS Resume Checker — NoteToOffer",
    description:
      "See your ATS parseability, structure, and job-description keyword coverage in seconds. No account and no model call.",
    url: "/ats-resume-checker",
    type: "website",
  },
  twitter: {
    card: "summary_large_image",
    title: "Free ATS Resume Checker — NoteToOffer",
    description:
      "Paste a resume and a job description. Get a score, the top three fixes, and keyword gaps.",
  },
};

const faqs = [
  {
    question: "Is this ATS resume checker really free?",
    answer:
      "Yes. The checker runs rule-based analysis, not a language model. Parsing, structure, and keyword coverage are free, and you do not need an account.",
  },
  {
    question: "Does it upload my resume?",
    answer:
      "PDF and DOCX files are parsed in your browser. Only the extracted text is sent to the checker, and the anonymous endpoint does not store it. Your file never leaves your device.",
  },
  {
    question: "What does the ATS score measure?",
    answer:
      "The score combines parseability, standard resume structure, bullet quality, and — when you add a job description — keyword coverage. It is a screening signal, not a guarantee that you will pass any specific ATS.",
  },
  {
    question: "Can I check my resume against a job description?",
    answer:
      "Yes. Add the job description and the checker shows the terms it extracts, your coverage percentage, and the top missing terms. Only add a term where you have real evidence.",
  },
  {
    question: "What happens after the free check?",
    answer:
      "You can create a free account to run the five-seat full review, see evidence findings, and open the three-pane editor. The anonymous check itself never requires an account.",
  },
  {
    question: "Does a high score mean I will get an interview?",
    answer:
      "No. The check removes avoidable parsing and structure losses. Hiring still depends on evidence, fit, timing, and the employer's process. We do not promise outcomes.",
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
  "@type": "SoftwareApplication",
  name: "NoteToOffer ATS Resume Checker",
  url: "https://app.notetooffer.com/ats-resume-checker",
  applicationCategory: "BusinessApplication",
  operatingSystem: "Web",
  browserRequirements: "Requires JavaScript for the in-browser file parser",
  description:
    "A free ATS resume checker for parseability, resume structure, and job-description keyword coverage.",
  offers: {
    "@type": "Offer",
    price: "0",
    priceCurrency: "USD",
    description: "Free anonymous ATS resume check.",
  },
  featureList: [
    "ATS parseability check",
    "Resume structure check",
    "Job-description keyword coverage",
    "Top three fixes",
  ],
};

const breadcrumbJsonLd = {
  "@context": "https://schema.org",
  "@type": "BreadcrumbList",
  itemListElement: [
    {
      "@type": "ListItem",
      position: 1,
      name: "Home",
      item: "https://app.notetooffer.com/",
    },
    {
      "@type": "ListItem",
      position: 2,
      name: "ATS Resume Checker",
      item: "https://app.notetooffer.com/ats-resume-checker",
    },
  ],
};

const checks = [
  {
    icon: FileText,
    title: "ATS parseability",
    body: "Long lines, missing contact details, and layout signals that make an ATS read your resume out of order.",
  },
  {
    icon: Shield,
    title: "Resume structure",
    body: "Standard section names, dates, bullet length, and whether your achievements are quantified.",
  },
  {
    icon: Target,
    title: "Keyword coverage",
    body: "The job description's important terms compared with your resume, plus the top missing terms.",
  },
];

export default function AtsResumeCheckerPage() {
  return (
    <MarketingShell>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(appJsonLd) }} />
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(faqJsonLd) }} />
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: JSON.stringify(breadcrumbJsonLd) }}
      />

      <section className="border-b border-line bg-[radial-gradient(800px_400px_at_70%_0%,rgba(232,93,42,0.09),transparent_65%)]">
        <div className="container-page py-10 sm:py-14">
          <p className="eyebrow">
            <Lock size={12} />
            Free tool · no account · no model call
          </p>
          <div className="mt-3 flex flex-col gap-4 lg:flex-row lg:items-end lg:justify-between">
            <div className="max-w-3xl">
              <h1 className="display text-3xl font-semibold leading-tight text-ink sm:text-5xl">
                Free ATS resume checker.
              </h1>
              <p className="mt-3 max-w-2xl text-[15px] leading-7 text-ink-mid">
                Paste your resume, optionally add the job description, and get a score plus the three
                fixes worth making first. Your PDF or DOCX is parsed on this device — only the text
                is checked.
              </p>
            </div>
            <div className="flex flex-wrap gap-3">
              <ButtonLink href="/register" variant="secondary" iconRight={<ArrowRight size={16} />}>
                Create a free account
              </ButtonLink>
            </div>
          </div>
          <p className="mt-4 max-w-2xl text-xs leading-5 text-ink-low">
            This check is rule-based and intentionally does not call a language model. It is a
            screening aid, not a hiring decision.{" "}
            <Link href="/#how" className="link">
              See how the full review works
            </Link>
            .
          </p>
        </div>
      </section>

      <section className="py-8 sm:py-12">
        <div className="container-page">
          <QuickCheckClient />
        </div>
      </section>

      <section className="border-t border-line bg-paper-card/50 py-14 sm:py-20">
        <div className="container-page">
          <div className="max-w-2xl">
            <p className="eyebrow">What the ATS check looks at</p>
            <h2 className="display mt-3 text-2xl font-semibold leading-tight text-ink sm:text-3xl">
              Three checks that catch most avoidable losses.
            </h2>
            <p className="mt-3 text-sm leading-6 text-ink-mid">
              The check is deliberately narrow: it removes parse and structure risk, then measures
              keyword coverage against the job description you provide.
            </p>
          </div>
          <div className="mt-8 grid gap-4 md:grid-cols-3">
            {checks.map((check) => {
              const Icon = check.icon;
              return (
                <div key={check.title} className="card-surface p-5">
                  <span className="flex h-9 w-9 items-center justify-center rounded-tile bg-accent-soft text-accent">
                    <Icon size={17} />
                  </span>
                  <h3 className="mt-4 text-[15px] font-semibold text-ink">{check.title}</h3>
                  <p className="mt-1.5 text-[13px] leading-6 text-ink-mid">{check.body}</p>
                </div>
              );
            })}
          </div>
          <div className="mt-6 grid gap-4 lg:grid-cols-[1.2fr_0.8fr]">
            <div className="rounded-card border border-line bg-white p-5">
              <p className="flex items-center gap-2 text-sm font-semibold text-ink">
                <CheckCircle size={15} className="text-success" />
                What happens to your file?
              </p>
              <p className="mt-1.5 text-[13px] leading-6 text-ink-mid">
                PDF and DOCX text is extracted in your browser. Only the text is sent for the check,
                and the anonymous endpoint does not write it to a database. There is no model call and
                no account required. If you later create an account, you choose when to save a resume
                snapshot for a full review.
              </p>
            </div>
            <div className="rounded-card border border-accent/15 bg-accent-soft/60 p-5">
              <p className="text-sm font-semibold text-accent-ink">Need the full review?</p>
              <p className="mt-1 text-xs leading-5 text-accent-ink">
                The free check is a screen. A free account unlocks the five-seat review, evidence
                findings, keyword plan, and the three-pane editor.
              </p>
              <ButtonLink
                href="/register"
                variant="primary"
                fullWidth
                className="mt-3"
                iconRight={<ArrowRight size={16} />}
              >
                Go deeper — create a free account
              </ButtonLink>
            </div>
          </div>
        </div>
      </section>

      <section className="border-t border-line py-14 sm:py-20">
        <div className="container-page grid gap-10 lg:grid-cols-[0.75fr_1.25fr]">
          <div>
            <p className="eyebrow">FAQ</p>
            <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink">
              ATS checker questions, answered.
            </h2>
            <p className="mt-4 text-sm leading-6 text-ink-mid">
              Still unsure?{" "}
              <a href="mailto:support@notetooffer.com" className="link">
                Email support
              </a>
              . A human reads it.
            </p>
            <p className="mt-4 text-xs leading-5 text-ink-low">
              Want the methodology?{" "}
              <Link href="/#how" className="underline underline-offset-2 hover:text-accent">
                Read how the review works
              </Link>
              .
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
    </MarketingShell>
  );
}
