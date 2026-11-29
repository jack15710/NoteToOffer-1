"use client";

import Link from "next/link";
import { Logo } from "@/components/logo";
import { SiteHeader } from "@/components/site-header";
import { useI18n } from "@/components/i18n/i18n-provider";

const columns = [
  {
    title: "Product",
    links: [
      { href: "/ats-resume-checker", label: "Free resume check" },
      { href: "/resume/keywords", label: "Resume keywords" },
      { href: "/#how", label: "How it works" },
      { href: "/pricing", label: "Pricing" },
      { href: "/app", label: "Workspace" },
    ],
  },
  {
    title: "Resources",
    links: [
      { href: "/#faq", label: "FAQ" },
      { href: "https://www.notetooffer.com/privacy.html", label: "Privacy policy" },
      { href: "https://www.notetooffer.com/terms.html", label: "Terms of service" },
      { href: "mailto:support@notetooffer.com", label: "Contact support", external: true },
    ],
  },
];

export function SiteFooter() {
  const { t } = useI18n();

  return (
    <footer className="border-t border-line bg-paper">
      <div className="container-page py-12 sm:py-16">
        <div className="grid gap-10 md:grid-cols-[1.5fr_1fr_1fr]">
          <div>
            <Logo />
            <p className="mt-4 max-w-sm text-sm leading-6 text-ink-mid">
              {t(
                "A hiring-panel review for your resume: evidence gaps, keyword coverage, and edits you can apply — before a recruiter sees it.",
              )}
            </p>
            <p className="mt-4 text-xs leading-5 text-ink-low">
              {t(
                "Built for job seekers in North America. Your anonymous check is parsed on this device and is never stored.",
              )}
            </p>
          </div>

          {columns.map((column) => (
            <div key={column.title}>
              <h2 className="text-xs font-semibold uppercase tracking-[0.14em] text-ink-low">
                {t(column.title)}
              </h2>
              <ul className="mt-4 space-y-2.5">
                {column.links.map((link) => (
                  <li key={link.href}>
                    {link.external ? (
                      <a
                        href={link.href}
                        className="text-sm text-ink-mid transition hover:text-accent"
                      >
                        {t(link.label)}
                      </a>
                    ) : (
                      <Link
                        href={link.href}
                        className="text-sm text-ink-mid transition hover:text-accent"
                      >
                        {t(link.label)}
                      </Link>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>

        <div className="mt-12 flex flex-col gap-3 border-t border-line pt-6 text-xs text-ink-low sm:flex-row sm:items-center sm:justify-between">
          <p>{t("© {0} NoteToOffer. All rights reserved.", new Date().getFullYear())}</p>
          <p>
            {t("Questions?")}{" "}
            <a href="mailto:support@notetooffer.com" className="font-medium text-ink-mid hover:text-accent">
              support@notetooffer.com
            </a>
          </p>
        </div>
      </div>
    </footer>
  );
}

export function MarketingShell({ children }: { children: React.ReactNode }) {
  return (
    <>
      <SiteHeader />
      <main id="main">{children}</main>
      <SiteFooter />
    </>
  );
}
