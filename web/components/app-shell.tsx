"use client";

import { useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { Logo, LogoMark } from "@/components/logo";
import { useAuth } from "@/components/auth/auth-provider";
import { useI18n } from "@/components/i18n/i18n-provider";
import { LanguageSwitcher } from "@/components/i18n/language-switcher";
import { cn } from "@/lib/cn";
import {
  ArrowRight,
  ChevronLeft,
  FileText,
  Layers,
  Menu,
  Quote,
  Sparkles,
  Target,
  User,
  X,
} from "@/components/icons";

type NavItem = {
  href: string;
  label: string;
  icon: (props: { size?: number; className?: string }) => ReactNode;
  also?: string[];
};

const navGroups: { label: string; items: NavItem[] }[] = [
  {
    label: "Workspace",
    items: [
      { href: "/app", label: "Workspace", icon: Layers, also: ["/review", "/report"] },
      { href: "/jobs", label: "Jobs", icon: Target },
      { href: "/interview", label: "Interview", icon: Quote },
    ],
  },
  {
    label: "Prepare",
    items: [
      { href: "/coach", label: "Coach", icon: Sparkles },
      { href: "/journal", label: "Journal", icon: FileText },
    ],
  },
  {
    label: "Account",
    items: [{ href: "/account", label: "Account", icon: User, also: ["/promo", "/success"] }],
  },
];

function isActive(pathname: string, item: NavItem): boolean {
  return [item.href, ...(item.also || [])].some(
    (path) => pathname === path || pathname.startsWith(`${path}/`),
  );
}

function currentItem(pathname: string): NavItem | undefined {
  return navGroups.flatMap((group) => group.items).find((item) => isActive(pathname, item));
}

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
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const current = currentItem(pathname);
  const initial = (account?.username || account?.email || "?").slice(0, 1).toUpperCase();
  const maxWidth = wide ? "max-w-[1500px]" : "max-w-page";

  useEffect(() => setDrawerOpen(false), [pathname]);

  useEffect(() => {
    try {
      setCollapsed(window.localStorage.getItem("nto.sidebar.collapsed") === "1");
    } catch {
      // Storage may be unavailable in private mode.
    }
  }, []);

  useEffect(() => {
    if (!drawerOpen) return;
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setDrawerOpen(false);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.body.style.overflow = previous;
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [drawerOpen]);

  function toggleSidebar() {
    setCollapsed((value) => {
      const next = !value;
      try {
        window.localStorage.setItem("nto.sidebar.collapsed", next ? "1" : "0");
      } catch {
        // ignore
      }
      return next;
    });
  }

  async function handleSignOut() {
    await signOut();
    router.push("/");
  }

  function NavLink({
    item,
    compact = false,
    onNavigate,
  }: {
    item: NavItem;
    compact?: boolean;
    onNavigate?: () => void;
  }) {
    const Icon = item.icon;
    const active = isActive(pathname, item);
    return (
      <Link
        href={item.href}
        onClick={onNavigate}
        title={compact ? t(item.label) : undefined}
        aria-current={active ? "page" : undefined}
        className={cn(
          "group flex items-center rounded-lg text-sm font-medium transition",
          compact ? "h-10 w-10 justify-center" : "gap-2.5 px-3 py-2.5",
          active
            ? "bg-paper-sunk text-ink"
            : "text-ink-mid hover:bg-paper-sunk hover:text-ink",
        )}
      >
        <Icon size={17} className={active ? "text-accent" : "text-ink-low group-hover:text-ink"} />
        {!compact ? <span>{t(item.label)}</span> : null}
      </Link>
    );
  }

  return (
    <div className="flex min-h-screen bg-paper">
      {/* Expanded / collapsed desktop sidebar */}
      <aside
        className={cn(
          "sticky top-0 hidden h-screen shrink-0 flex-col border-r border-line bg-paper/95 lg:flex",
          collapsed ? "w-[76px]" : "w-[244px]",
        )}
      >
        <div
          className={cn(
            "flex h-16 items-center",
            collapsed ? "justify-center gap-1 px-1" : "justify-between px-3",
          )}
        >
          <Logo href="/app" compact={collapsed} />
          <button
            type="button"
            onClick={toggleSidebar}
            aria-label={t(collapsed ? "Expand sidebar" : "Collapse sidebar")}
            title={t(collapsed ? "Expand sidebar" : "Collapse sidebar")}
            className={cn(
              "flex shrink-0 items-center justify-center rounded-lg text-ink-low transition hover:bg-paper-sunk hover:text-ink",
              collapsed ? "h-7 w-7" : "h-8 w-8",
            )}
          >
            {collapsed ? <ChevronLeft size={17} className="rotate-180" /> : <ChevronLeft size={17} />}
          </button>
        </div>

        <nav className="flex-1 overflow-y-auto px-2 py-2" aria-label={t("Main navigation")}>
          {navGroups.map((group, groupIndex) => (
            <div key={group.label} className={cn(groupIndex > 0 && "mt-3 border-t border-line pt-3")}>
              <p
                className={cn(
                  "px-3 pb-1.5 text-[10px] font-semibold uppercase tracking-[0.14em] text-ink-faint",
                  collapsed && "sr-only",
                )}
              >
                {t(group.label)}
              </p>
              <div className="space-y-0.5">
                {group.items.map((item) => (
                  <NavLink key={item.href} item={item} />
                ))}
              </div>
            </div>
          ))}
        </nav>

        <div className={cn("border-t border-line p-2", collapsed && "flex flex-col items-center")}>
          <Link
            href="/account"
            className={cn(
              "flex items-center rounded-lg text-sm transition hover:bg-paper-sunk",
              collapsed ? "h-10 w-10 justify-center" : "gap-2.5 px-2 py-2",
            )}
            title={collapsed ? t("Account") : undefined}
          >
            <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-ink text-xs font-semibold text-paper">
              {initial}
            </span>
            {!collapsed ? (
              <span className="min-w-0">
                <span className="block truncate text-[13px] font-medium text-ink">
                  {account?.username || t("Account")}
                </span>
                <span className="block truncate text-[11px] text-ink-low">{account?.email}</span>
              </span>
            ) : null}
          </Link>
          <button
            type="button"
            onClick={() => void handleSignOut()}
            title={collapsed ? t("Sign out") : undefined}
            className={cn(
              "mt-1 flex items-center rounded-lg text-[13px] font-medium text-ink-low transition hover:bg-paper-sunk hover:text-ink",
              collapsed ? "h-10 w-10 justify-center" : "w-full gap-2 px-2 py-2",
            )}
          >
            <ArrowRight size={15} />
            {!collapsed ? t("Sign out") : null}
          </button>
        </div>
      </aside>

      {/* Tablet icon rail */}
      <aside className="sticky top-0 hidden h-screen w-[72px] shrink-0 flex-col items-center border-r border-line bg-paper/95 py-3 md:flex lg:hidden">
        <Logo href="/app" compact />
        <nav className="mt-5 flex flex-1 flex-col items-center gap-1" aria-label={t("Main navigation")}>
          {navGroups.flatMap((group, groupIndex) => [
            groupIndex > 0 ? (
              <div key={`${group.label}-divider`} className="my-2 h-px w-8 bg-line" />
            ) : null,
            ...group.items.map((item) => (
              <NavLink key={item.href} item={item} compact />
            )),
          ])}
        </nav>
        <div className="flex flex-col items-center gap-1 border-t border-line pt-3">
          <Link
            href="/account"
            title={t("Account")}
            className="flex h-10 w-10 items-center justify-center rounded-full bg-ink text-xs font-semibold text-paper"
          >
            {initial}
          </Link>
          <button
            type="button"
            onClick={() => void handleSignOut()}
            title={t("Sign out")}
            className="flex h-10 w-10 items-center justify-center rounded-lg text-ink-low hover:bg-paper-sunk hover:text-ink"
          >
            <ArrowRight size={17} />
          </button>
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-40 border-b border-line bg-paper/90 backdrop-blur-md">
          <div className={cn("mx-auto flex h-16 w-full items-center justify-between gap-3 px-5 sm:px-8", maxWidth)}>
            <div className="flex min-w-0 items-center gap-3">
              <button
                type="button"
                onClick={() => setDrawerOpen(true)}
                className="flex h-9 w-9 items-center justify-center rounded-lg text-ink md:hidden"
                aria-label={t("Open menu")}
                aria-expanded={drawerOpen}
                aria-controls="app-mobile-drawer"
              >
                <Menu size={22} />
              </button>
              <span className="md:hidden">
                <Logo href="/app" />
              </span>
              <div className="hidden min-w-0 md:block">
                <p className="text-[10px] font-semibold uppercase tracking-[0.14em] text-ink-faint">
                  {t("Workspace")}
                </p>
                <p className="truncate text-sm font-semibold text-ink">{t(current?.label || "Workspace")}</p>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              {actions}
              <LanguageSwitcher className="hidden sm:inline-flex" />
            </div>
          </div>
        </header>

        <main className={cn("mx-auto w-full flex-1 px-5 py-6 sm:px-8 sm:py-8", maxWidth)}>{children}</main>
      </div>

      {/* Mobile drawer */}
      <div
        id="app-mobile-drawer"
        className={cn("fixed inset-0 z-[80] md:hidden", drawerOpen ? "block" : "hidden")}
        role="dialog"
        aria-modal="true"
        aria-label={t("Mobile navigation")}
      >
        <button
          type="button"
          className="absolute inset-0 bg-ink/25 backdrop-blur-[2px]"
          onClick={() => setDrawerOpen(false)}
          aria-label={t("Close menu")}
        />
        <div className="relative flex h-full w-[min(84vw,320px)] flex-col border-r border-line bg-paper shadow-lift">
          <div className="flex h-16 items-center justify-between border-b border-line px-4">
            <Logo href="/app" />
            <button
              type="button"
              onClick={() => setDrawerOpen(false)}
              className="flex h-9 w-9 items-center justify-center rounded-lg text-ink"
              aria-label={t("Close menu")}
            >
              <X size={20} />
            </button>
          </div>

          <nav className="flex-1 overflow-y-auto px-3 py-4" aria-label={t("Mobile navigation")}>
            {navGroups.map((group) => (
              <div key={group.label} className="mb-4">
                <p className="px-3 pb-1 text-[10px] font-semibold uppercase tracking-[0.14em] text-ink-faint">
                  {t(group.label)}
                </p>
                <div className="space-y-0.5">
                  {group.items.map((item) => (
                    <NavLink key={item.href} item={item} onNavigate={() => setDrawerOpen(false)} />
                  ))}
                </div>
              </div>
            ))}
          </nav>

          <div className="border-t border-line p-3">
            <LanguageSwitcher className="mb-3 px-2" />
            <Link
              href="/account"
              onClick={() => setDrawerOpen(false)}
              className="flex items-center gap-2.5 rounded-lg px-2 py-2 hover:bg-paper-sunk"
            >
              <span className="flex h-8 w-8 items-center justify-center rounded-full bg-ink text-xs font-semibold text-paper">
                {initial}
              </span>
              <span className="min-w-0">
                <span className="block truncate text-[13px] font-medium text-ink">
                  {account?.username || t("Account")}
                </span>
                <span className="block truncate text-[11px] text-ink-low">{account?.email}</span>
              </span>
            </Link>
            <button
              type="button"
              onClick={() => void handleSignOut()}
              className="mt-1 flex w-full items-center gap-2 rounded-lg px-2 py-2.5 text-[13px] font-medium text-ink-low hover:bg-paper-sunk hover:text-ink"
            >
              <ArrowRight size={15} />
              {t("Sign out")}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
