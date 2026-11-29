"use client";

import Link from "next/link";
import { useI18n } from "@/components/i18n/i18n-provider";
import { cn } from "@/lib/cn";

export function LogoMark({ className, inverted = false }: { className?: string; inverted?: boolean }) {
  return (
    <svg
      width="32"
      height="32"
      viewBox="0 0 32 32"
      fill="none"
      aria-hidden="true"
      className={cn("shrink-0", className)}
    >
      <rect width="32" height="32" rx="9" fill={inverted ? "#FAF8F5" : "#1C1917"} />
      <path
        d="M9 22V10h2.6l6.2 8.1V10H21v12h-2.6l-6.2-8.1V22H9Z"
        fill={inverted ? "#1C1917" : "#FAF8F5"}
      />
      <circle cx="24.2" cy="9.8" r="2.6" fill="#E85D2A" />
    </svg>
  );
}

export function Logo({
  href = "/",
  className,
  compact = false,
  inverted = false,
}: {
  href?: string;
  className?: string;
  compact?: boolean;
  inverted?: boolean;
}) {
  const { t } = useI18n();
  return (
    <Link
      href={href}
      className={cn("inline-flex items-center gap-2.5 rounded-lg font-semibold tracking-tight", className)}
      aria-label={t("NoteToOffer home")}
    >
      <LogoMark inverted={inverted} />
      {!compact ? (
        <span className={cn("text-[17px] leading-none", inverted ? "text-paper" : "text-ink")}>
          Note<span className={inverted ? "text-accent-fill" : "text-accent"}>ToOffer</span>
        </span>
      ) : null}
    </Link>
  );
}
