import type { Metadata } from "next";
import { MarketingShell } from "@/components/site-footer";
import { AtsPage } from "@/components/marketing/ats-page";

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

export default function AtsResumeCheckerPage() {
  return (
    <MarketingShell>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(appJsonLd) }} />
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: JSON.stringify(faqJsonLd) }} />
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: JSON.stringify(breadcrumbJsonLd) }}
      />
      <AtsPage />
    </MarketingShell>
  );
}
