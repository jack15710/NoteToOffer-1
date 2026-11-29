import type { Metadata } from "next";
import Link from "next/link";
import { MarketingShell } from "@/components/site-footer";
import {
  SEO_BASE_URL,
  fetchSeoIndex,
  formatSeoDate,
  groupSeoPages,
  jsonLd,
  roleLabel,
} from "@/lib/seo";

export const runtime = "edge";
export const dynamic = "force-dynamic";

const title = "Resume Keywords by Role — Real Job Description Data | NoteToOffer";
const description =
  "Browse resume keyword guides by role. See must-have and nice-to-have terms with coverage percentages from public job descriptions, then check your resume.";

export const metadata: Metadata = {
  title: { absolute: title },
  description,
  alternates: { canonical: `${SEO_BASE_URL}/resume/keywords` },
  robots: { index: true, follow: true },
  openGraph: {
    title,
    description,
    url: `${SEO_BASE_URL}/resume/keywords`,
    siteName: "NoteToOffer",
    type: "website",
  },
  twitter: { card: "summary_large_image", title, description },
};

export default async function ResumeKeywordIndexPage() {
  const pages = await fetchSeoIndex();
  const groups = groupSeoPages(pages);

  const collectionJsonLd = {
    "@context": "https://schema.org",
    "@type": "CollectionPage",
    name: "Resume keywords by role",
    description,
    url: `${SEO_BASE_URL}/resume/keywords`,
    mainEntity: {
      "@type": "ItemList",
      numberOfItems: pages.length,
      itemListElement: pages.map((page, index) => ({
        "@type": "ListItem",
        position: index + 1,
        name: roleLabel(page),
        url: `${SEO_BASE_URL}/resume/keywords/${page.slug}`,
      })),
    },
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
    ],
  };

  return (
    <MarketingShell>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd(collectionJsonLd) }} />
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd(breadcrumbJsonLd) }} />

      <div className="container-page py-8 sm:py-12">
        <nav aria-label="Breadcrumb" className="flex items-center gap-1.5 text-xs text-ink-low">
          <Link href="/" className="hover:text-accent">Home</Link>
          <span aria-hidden="true">/</span>
          <span className="text-ink-mid">Resume keywords</span>
        </nav>

        <header className="mt-6 max-w-3xl">
          <p className="eyebrow">ROLE KEYWORD GUIDES</p>
          <h1 className="display mt-2 text-3xl font-semibold leading-[1.08] tracking-tight text-ink sm:text-5xl">
            Resume keywords by role.
          </h1>
          <p className="mt-4 text-base leading-7 text-ink-mid">
            Every guide is built from public job descriptions. Compare the must-have and nice-to-have
            terms, see how often each one appears, and check your resume against the role before you apply.
          </p>
          <div className="mt-6 flex flex-wrap gap-3">
            <Link href="/ats-resume-checker" className="btn-primary">Run the free check</Link>
            <a href="#role-groups" className="btn-secondary">Browse roles</a>
          </div>
        </header>

        {groups.length ? (
          <div id="role-groups" className="mt-12 space-y-10">
            {groups.map((group) => (
              <section
                key={group.family}
                id={group.family.toLowerCase().replace(/[^a-z0-9]+/g, "-")}
                className="scroll-mt-24"
              >
                <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-line pb-3">
                  <h2 className="display text-2xl font-semibold text-ink">{group.family}</h2>
                  <span className="text-xs text-ink-low">
                    {group.items.length} {group.items.length === 1 ? "role" : "roles"}
                  </span>
                </div>
                <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {group.items.map((item) => (
                    <Link
                      key={item.slug}
                      href={`/resume/keywords/${item.slug}`}
                      className="card-surface group p-5 transition hover:border-accent/40"
                    >
                      <p className="text-base font-semibold capitalize text-ink group-hover:text-accent">
                        {roleLabel(item)}
                      </p>
                      <p className="mt-2 line-clamp-2 text-xs leading-5 text-ink-low">
                        Must-have and nice-to-have resume keywords with coverage from{" "}
                        {item.sample_size?.toLocaleString("en-US") || "public"} job descriptions.
                      </p>
                      <div className="mt-4 flex items-center justify-between text-[11px] text-ink-faint">
                        <span>{item.sample_size ? `${item.sample_size.toLocaleString("en-US")} postings` : "Keyword guide"}</span>
                        <span>{formatSeoDate(item.updated_at)}</span>
                      </div>
                    </Link>
                  ))}
                </div>
              </section>
            ))}
          </div>
        ) : (
          <div className="mt-12 card-surface p-6 text-sm text-ink-mid">
            Keyword guides are being generated. Check back soon, or run a free resume check now.
          </div>
        )}

        <section className="mt-12 rounded-card border border-accent/20 bg-accent-soft/60 p-6 sm:p-8">
          <h2 className="display text-2xl font-semibold text-ink">Do not keyword-stuff. Check the fit.</h2>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            Use these guides to find the terms that belong in your resume, then run the free ATS check to see
            what your current draft actually covers.
          </p>
          <Link href="/ats-resume-checker" className="btn-primary mt-5">Check my resume</Link>
        </section>

        <p className="mt-8 max-w-4xl text-[11px] leading-5 text-ink-low">
          Data comes from public job descriptions and is descriptive, not a guarantee of ATS behavior.
          Only roles with at least 20 postings are published.
        </p>
      </div>
    </MarketingShell>
  );
}
