"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { Logo } from "@/components/logo";
import { LanguageSwitcher } from "@/components/i18n/language-switcher";
import { useI18n } from "@/components/i18n/i18n-provider";
import { ButtonLink } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { Menu, X, Sparkles } from "@/components/icons";

const nav = [
  { href: "/ats-resume-checker", label: "Free check" },
  { href: "/#how", label: "How it works" },
  { href: "/pricing", label: "Pricing" },
  { href: "/#faq", label: "FAQ" },
];

export function SiteHeader() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const pathname = usePathname();

  useEffect(() => setOpen(false), [pathname]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open]);

  return (
    <header className="sticky top-0 z-50 border-b border-line/80 bg-paper/85 backdrop-blur-md">
      <div className="container-page flex h-16 items-center justify-between gap-4">
        <Logo />

        <nav className="hidden items-center gap-1 md:flex" aria-label={t("Primary")}>
          {nav.map((item) => (
            <Link
              key={item.href}
              href={item.href}
              className="rounded-full px-3.5 py-2 text-sm font-medium text-ink-mid transition hover:bg-paper-sunk hover:text-ink"
            >
              {t(item.label)}
            </Link>
          ))}
        </nav>

        <div className="hidden items-center gap-2 md:flex">
          <LanguageSwitcher />
          <ButtonLink href="/login" variant="ghost" size="sm">
            {t("Sign in")}
          </ButtonLink>
          <ButtonLink
            href="/ats-resume-checker"
            variant="primary"
            size="sm"
            iconLeft={<Sparkles size={15} />}
          >
            {t("Check my resume")}
          </ButtonLink>
        </div>

        <button
          type="button"
          className="rounded-full p-2.5 text-ink md:hidden"
          aria-label={open ? t("Close menu") : t("Open menu")}
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
        >
          {open ? <X size={22} /> : <Menu size={22} />}
        </button>
      </div>

      <div
        className={cn(
          "border-t border-line bg-paper px-5 pb-5 pt-3 md:hidden",
          open ? "block" : "hidden",
        )}
      >
        <nav className="flex flex-col" aria-label={t("Mobile")}>
          {nav.map((item) => (
            <Link
              key={item.href}
              href={item.href}
              className="rounded-lg px-3 py-3 text-[15px] font-medium text-ink-mid hover:bg-paper-sunk hover:text-ink"
            >
              {t(item.label)}
            </Link>
          ))}
        </nav>
        <div className="mt-3 grid gap-2">
          <LanguageSwitcher className="justify-self-start" />
          <ButtonLink href="/ats-resume-checker" variant="primary" fullWidth iconLeft={<Sparkles size={16} />}>
            {t("Check my resume")}
          </ButtonLink>
          <ButtonLink href="/login" variant="secondary" fullWidth>
            {t("Sign in")}
          </ButtonLink>
        </div>
      </div>
    </header>
  );
}
