import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { MarketingShell } from "@/components/site-footer";
import {
  SEO_BASE_URL,
  formatSeoDate,
  getSeoPage,
  jsonLd,
  type SeoKeyword,
  type SeoPage,
} from "@/lib/seo";

export const runtime = "edge";
export const dynamic = "force-dynamic";

type PageProps = {
  params: Promise<{ slug: string }>;
};

function pageUrl(page: SeoPage): string {
  return `${SEO_BASE_URL}/resume/keywords/${page.slug}`;
}

export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { slug } = await params;
  const page = await getSeoPage(slug);
  if (!page) {
    return {
      title: "Resume keywords page not found | NoteToOffer",
      robots: { index: false, follow: false },
    };
  }
  const url = pageUrl(page);
  return {
    title: { absolute: page.title },
    description: page.meta_description,
    alternates: { canonical: url },
    robots: { index: true, follow: true },
    openGraph: {
      title: page.title,
      description: page.meta_description,
      url,
      siteName: "NoteToOffer",
      type: "article",
    },
    twitter: {
      card: "summary_large_image",
      title: page.title,
      description: page.meta_description,
    },
  };
}

function coverage(pct: number): string {
  const value = Math.max(0, Math.min(1, pct || 0)) * 100;
  return `${value.toFixed(value >= 10 ? 0 : 1)}%`;
}

function KeywordTable({
  title,
  description,
  rows,
}: {
  title: string;
  description: string;
  rows: SeoKeyword[];
}) {
  if (!rows.length) return null;
  return (
    <section className="card-surface overflow-hidden">
      <div className="border-b border-line px-5 py-4 sm:px-6">
        <h2 className="text-lg font-semibold text-ink">{title}</h2>
        <p className="mt-1 text-xs leading-5 text-ink-low">{description}</p>
      </div>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[460px] border-collapse text-left text-sm">
          <thead>
            <tr className="border-b border-line bg-paper-sunk/60 text-[11px] uppercase tracking-[0.1em] text-ink-low">
              <th scope="col" className="px-5 py-3 font-semibold sm:px-6">Term</th>
              <th scope="col" className="px-4 py-3 font-semibold">Coverage</th>
              <th scope="col" className="px-4 py-3 font-semibold">Mentions</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.term} className="border-b border-line/70 last:border-0">
                <th scope="row" className="px-5 py-3 font-medium text-ink sm:px-6">{row.term}</th>
                <td className="px-4 py-3">
                  <span className="inline-flex min-w-[54px] items-center justify-center rounded-full bg-accent-soft px-2.5 py-1 text-xs font-semibold text-accent">
                    {coverage(row.pct)}
                  </span>
                </td>
                <td className="px-4 py-3 text-ink-mid">{typeof row.freq === "number" ? row.freq : "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export default async function ResumeKeywordPage({ params }: PageProps) {
  const { slug } = await params;
  const page = await getSeoPage(slug);
  if (!page) notFound();

  const content = page.content || {};
  const faqs = content.faq || [];
  const related = content.related || [];
  const internalLinks = content.internal_links || [];
  const ctaHref = `/ats-resume-checker?role=${encodeURIComponent(page.slug)}`;
  const updated = formatSeoDate(page.updated_at || content.updated_at);

  const faqJsonLd = {
    "@context": "https://schema.org",
    "@type": "FAQPage",
    mainEntity: faqs.map((faq) => ({
      "@type": "Question",
      name: faq.question,
      acceptedAnswer: { "@type": "Answer", text: faq.answer },
    })),
  };

  const breadcrumbJsonLd = {
    "@context": "https://schema.org",
    "@type": "BreadcrumbList",
    itemListElement: [
      { "@type": "ListItem", position: 1, name: "Home", item: `${SEO_BASE_URL}/` },
      {
        "@type": "ListItem",
        position: 2,
        name: "Resume keywords",
        item: `${SEO_BASE_URL}/resume/keywords`,
      },
      { "@type": "ListItem", position: 3, name: page.h1, item: pageUrl(page) },
    ],
  };

  return (
    <MarketingShell>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd(faqJsonLd) }} />
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd(breadcrumbJsonLd) }} />

      <div className="container-page py-8 sm:py-12">
        <nav aria-label="Breadcrumb" className="flex flex-wrap items-center gap-1.5 text-xs text-ink-low">
          <Link href="/" className="hover:text-accent">Home</Link>
          <span aria-hidden="true">/</span>
          <Link href="/resume/keywords" className="hover:text-accent">Resume keywords</Link>
          <span aria-hidden="true">/</span>
          <span className="text-ink-mid">{content.role_title || page.slug.replace(/-/g, " ")}</span>
        </nav>

        <header className="mt-6 max-w-4xl">
          <p className="eyebrow">ROLE KEYWORD GUIDE</p>
          <h1 className="display mt-2 text-3xl font-semibold leading-[1.08] tracking-tight text-ink sm:text-5xl">
            {page.h1}
          </h1>
          {content.intro ? (
            <p className="mt-4 max-w-3xl text-base leading-7 text-ink-mid">{content.intro}</p>
          ) : (
            <p className="mt-4 max-w-3xl text-base leading-7 text-ink-mid">{page.meta_description}</p>
          )}
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Link href={ctaHref} className="btn-primary">
              Check my resume for this role
            </Link>
            <Link href="/resume/keywords" className="btn-secondary">
              Browse all roles
            </Link>
          </div>
          {typeof page.sample_size === "number" ? (
            <p className="mt-3 text-xs text-ink-low">
              Based on {page.sample_size.toLocaleString("en-US")} public job descriptions
              {updated ? ` · Updated ${updated}` : ""}
            </p>
          ) : null}
        </header>

        <div className="mt-10 grid gap-4">
          <KeywordTable
            title="Must-have keywords"
            description="Terms that appear most often in this role's job descriptions. Use only the ones you can support with real examples."
            rows={content.must_have || []}
          />
          <KeywordTable
            title="Nice-to-have keywords"
            description="Useful differentiators. Tailor a specific application by adding the terms that truthfully match your experience."
            rows={content.nice_to_have || []}
          />
        </div>

        {content.how_to_use?.length ? (
          <section className="mt-8 card-surface p-5 sm:p-6">
            <h2 className="text-lg font-semibold text-ink">How to use this list</h2>
            <ol className="mt-4 grid gap-3 sm:grid-cols-3">
              {content.how_to_use.map((step, index) => (
                <li key={step} className="rounded-tile border border-line bg-paper p-4 text-sm leading-6 text-ink-mid">
                  <span className="mb-2 flex h-6 w-6 items-center justify-center rounded-full bg-ink text-[11px] font-semibold text-paper">
                    {index + 1}
                  </span>
                  {step}
                </li>
              ))}
            </ol>
          </section>
        ) : null}

        {faqs.length ? (
          <section id="faq" className="mt-10">
            <p className="eyebrow">FAQ</p>
            <h2 className="display mt-2 text-2xl font-semibold text-ink sm:text-3xl">
              Questions about {content.role_title || page.slug.replace(/-/g, " ")} keywords
            </h2>
            <div className="mt-4 card-surface divide-y divide-line">
              {faqs.map((faq) => (
                <details key={faq.question} className="group px-5 py-4 sm:px-6">
                  <summary className="cursor-pointer list-none pr-6 text-sm font-semibold text-ink marker:hidden">
                    {faq.question}
                  </summary>
                  <p className="mt-3 max-w-3xl text-sm leading-6 text-ink-mid">{faq.answer}</p>
                </details>
              ))}
            </div>
          </section>
        ) : null}

        {related.length ? (
          <section className="mt-10">
            <h2 className="text-lg font-semibold text-ink">Related role keywords</h2>
            <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {related.map((item) => (
                <Link
                  key={item.slug}
                  href={`/resume/keywords/${encodeURIComponent(item.slug)}`}
                  className="card-surface p-4 transition hover:border-accent/40"
                >
                  <p className="text-sm font-semibold text-ink">{item.title || item.slug.replace(/-/g, " ")}</p>
                  {typeof item.shared_keywords === "number" ? (
                    <p className="mt-1 text-xs text-ink-low">{item.shared_keywords} shared keywords</p>
                  ) : null}
                </Link>
              ))}
            </div>
          </section>
        ) : null}

        {internalLinks.length ? (
          <section className="mt-8 flex flex-wrap gap-3">
            {internalLinks.map((item) => (
              <Link key={`${item.href}-${item.label}`} href={item.href} className="btn-secondary">
                {item.label}
              </Link>
            ))}
          </section>
        ) : null}

        <section className="mt-10 rounded-card border border-accent/20 bg-accent-soft/60 p-6 sm:p-8">
          <h2 className="display text-2xl font-semibold text-ink">Check your resume against this role</h2>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            Add a job description and see ATS parseability, structure, and keyword coverage before a recruiter sees it.
          </p>
          <Link href={ctaHref} className="btn-primary mt-5">
            Run the free check
          </Link>
        </section>

        {content.data_note ? (
          <p className="mt-8 max-w-4xl text-[11px] leading-5 text-ink-low">{content.data_note}</p>
        ) : null}
      </div>
    </MarketingShell>
  );
}
