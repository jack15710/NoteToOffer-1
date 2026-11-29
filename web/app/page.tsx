import type { Metadata } from "next";
import { MarketingShell } from "@/components/site-footer";
import { HomePage } from "@/components/marketing/home-page";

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
      <HomePage faqs={faqs} />
    </MarketingShell>
  );
}
