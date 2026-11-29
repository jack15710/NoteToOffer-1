"use client";

import { useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { Logo } from "@/components/logo";
import { useAuth } from "@/components/auth/auth-provider";
import { useI18n } from "@/components/i18n/i18n-provider";
import { LanguageSwitcher } from "@/components/i18n/language-switcher";
import { cn } from "@/lib/cn";
import { Menu, X, ArrowRight, User, Layers, Quote, FileText, Target } from "@/components/icons";

const nav = [
  { href: "/app", label: "Workspace", icon: Layers },
  { href: "/interview", label: "Interview", icon: Quote },
  { href: "/journal", label: "Journal", icon: FileText },
  { href: "/jobs", label: "Jobs", icon: Target },
  { href: "/account", label: "Account", icon: User },
];

export function AppShell({
  children,
  wide = false,
  actions,
}: {
  children: ReactNode;
  wide?: boolean;
  actions?: ReactNode;
}) {
  const { account, signOut } = useAuth();
  const { t } = useI18n();
  const pathname = usePathname();
  const router = useRouter();
  const [open, setOpen] = useState(false);

  useEffect(() => setOpen(false), [pathname]);

  const initial = (account?.username || account?.email || "?").slice(0, 1).toUpperCase();

  return (
    <div className="min-h-screen bg-paper">
      <header className="sticky top-0 z-50 border-b border-line bg-paper/90 backdrop-blur-md">
        <div
          className={cn(
            "mx-auto flex h-16 items-center justify-between gap-4 px-5 sm:px-8",
            wide ? "max-w-[1500px]" : "max-w-page",
          )}
        >
          <div className="flex items-center gap-6">
            <Logo href="/app" />
            <nav className="hidden items-center gap-1 md:flex" aria-label={t("Workspace")}>
              {nav.map((item) => {
                const Icon = item.icon;
                const active = pathname === item.href || pathname.startsWith(`${item.href}/`);
                return (
                  <Link
                    key={item.href}
                    href={item.href}
                    className={cn(
                      "inline-flex items-center gap-1.5 rounded-full px-3 py-2 text-sm font-medium transition",
                      active
                        ? "bg-paper-sunk text-ink"
                        : "text-ink-mid hover:bg-paper-sunk hover:text-ink",
                    )}
                  >
                    <Icon size={15} />
                    {t(item.label)}
                  </Link>
                );
              })}
            </nav>
          </div>

          <div className="hidden items-center gap-3 md:flex">
            {actions}
            <LanguageSwitcher />
            <Link
              href="/account"
              className="flex h-8 w-8 items-center justify-center rounded-full bg-ink text-xs font-semibold text-paper"
              aria-label={t("Account")}
            >
              {initial}
            </Link>
            <button
              type="button"
              onClick={async () => {
                await signOut();
                router.push("/");
              }}
              className="rounded-full px-3 py-2 text-sm font-medium text-ink-low transition hover:bg-paper-sunk hover:text-ink"
            >
              {t("Sign out")}
            </button>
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

        <div className={cn("border-t border-line bg-paper px-5 pb-5 pt-2 md:hidden", open ? "block" : "hidden")}>
          <nav className="flex flex-col" aria-label={t("Mobile workspace")}>
            {nav.map((item) => (
              <Link
                key={item.href}
                href={item.href}
                className="flex items-center gap-2 rounded-lg px-3 py-3 text-[15px] font-medium text-ink-mid hover:bg-paper-sunk hover:text-ink"
              >
                <item.icon size={16} />
                {t(item.label)}
              </Link>
            ))}
            <Link
              href="/pricing"
              className="flex items-center gap-2 rounded-lg px-3 py-3 text-[15px] font-medium text-ink-mid hover:bg-paper-sunk hover:text-ink"
            >
              <ArrowRight size={16} />
              {t("Pricing")}
            </Link>
          </nav>
          <div className="mt-2 border-t border-line pt-3">
            <LanguageSwitcher className="mx-3 mb-2" />
            <p className="px-3 pb-2 text-xs text-ink-low">{account?.email}</p>
            <button
              type="button"
              onClick={async () => {
                await signOut();
                router.push("/");
              }}
              className="w-full rounded-lg px-3 py-3 text-left text-sm font-medium text-danger hover:bg-danger-soft"
            >
              {t("Sign out")}
            </button>
          </div>
        </div>
      </header>

      <div className={cn("mx-auto w-full px-5 py-6 sm:px-8 sm:py-8", wide ? "max-w-[1500px]" : "max-w-page")}>
        {children}
      </div>
    </div>
  );
}
