import type { Metadata, Viewport } from "next";
import "./globals.css";
import { I18nProvider } from "@/components/i18n/i18n-provider";
import { SkipLink } from "@/components/i18n/skip-link";
import { DocumentTitle } from "@/components/i18n/document-title";
import { ApiActivityNotice } from "@/components/api/api-activity";

const siteUrl = "https://app.notetooffer.com";

export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  title: {
    default: "NoteToOffer — ATS resume check & evidence-based resume review",
    template: "%s — NoteToOffer",
  },
  description:
    "Free anonymous ATS resume check, job-description keyword gaps, five-seat review, and an editable rewrite plan. Built for job seekers in North America.",
  applicationName: "NoteToOffer",
  category: "productivity",
  keywords: [
    "ATS resume checker",
    "resume review",
    "tailor resume to job description",
    "resume keyword gaps",
    "free resume check",
    "job application resume",
  ],
  authors: [{ name: "NoteToOffer", url: siteUrl }],
  creator: "NoteToOffer",
  publisher: "NoteToOffer",
  alternates: {
    canonical: "/",
    languages: {
      "en-US": "/",
      "zh-Hans": "https://www.notetooffer.com/zh/",
      "x-default": "/",
    },
  },
  openGraph: {
    type: "website",
    locale: "en_US",
    alternateLocale: ["zh_CN"],
    url: "/",
    siteName: "NoteToOffer",
    title: "NoteToOffer — ATS resume check & evidence-based resume review",
    description:
      "See what a recruiter screen sees. Free anonymous resume check, then an evidence-backed review and editable rewrite plan.",
    images: [
      {
        url: "/assets/og-image.png",
        width: 1200,
        height: 630,
        alt: "NoteToOffer — ATS resume check and evidence-based review",
      },
    ],
  },
  twitter: {
    card: "summary_large_image",
    title: "NoteToOffer — ATS resume check & evidence-based review",
    description:
      "Free anonymous resume check. Then a five-seat review, keyword gaps, and an editable rewrite plan.",
    images: ["/assets/og-image.png"],
  },
  icons: {
    icon: [
      { url: "/assets/favicon.svg", type: "image/svg+xml" },
      { url: "/assets/favicon-32.png", sizes: "32x32", type: "image/png" },
    ],
    apple: [{ url: "/assets/apple-touch-icon.png", sizes: "180x180" }],
    shortcut: "/favicon.ico",
  },
  robots: {
    index: true,
    follow: true,
    googleBot: { index: true, follow: true, "max-image-preview": "large", "max-snippet": -1 },
  },
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  themeColor: "#FAF8F5",
  colorScheme: "light",
};

const organizationJsonLd = {
  "@context": "https://schema.org",
  "@type": "Organization",
  name: "NoteToOffer",
  url: siteUrl,
  logo: `${siteUrl}/assets/favicon-512.png`,
  email: "support@notetooffer.com",
  contactPoint: {
    "@type": "ContactPoint",
    contactType: "customer support",
    email: "support@notetooffer.com",
    availableLanguage: ["English", "Chinese"],
  },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <link rel="preconnect" href="https://api.notetooffer.com" crossOrigin="anonymous" />
        <link rel="dns-prefetch" href="https://api.notetooffer.com" />
      </head>
      <body className="min-h-screen bg-paper font-sans text-ink">
        <div dangerouslySetInnerHTML={{ __html: "<!--email_off-->" }} />
        <script
          type="application/ld+json"
          dangerouslySetInnerHTML={{ __html: JSON.stringify(organizationJsonLd) }}
        />
        <I18nProvider>
          <DocumentTitle />
          <SkipLink />
          <ApiActivityNotice />
          {children}
        </I18nProvider>
      </body>
    </html>
  );
}
