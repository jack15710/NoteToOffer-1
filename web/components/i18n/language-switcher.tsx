"use client";

import { useI18n } from "@/components/i18n/i18n-provider";
import { LOCALES, LOCALE_LABELS, type Locale } from "@/lib/i18n/config";
import { cn } from "@/lib/cn";

export function LanguageSwitcher({ className }: { className?: string }) {
  const { locale, setLocale, t, loading } = useI18n();
  return (
    <label className={cn("inline-flex items-center", className)}>
      <span className="sr-only">{t("Language")}</span>
      <select
        value={locale}
        disabled={loading}
        onChange={(event) => void setLocale(event.target.value as Locale)}
        className="h-8 rounded-full border border-line bg-white px-2.5 text-xs font-medium text-ink-mid outline-none transition hover:border-line-strong focus:border-accent disabled:opacity-60"
        aria-label={t("Language")}
      >
        {LOCALES.map((item) => (
          <option key={item} value={item}>
            {LOCALE_LABELS[item]}
          </option>
        ))}
      </select>
    </label>
  );
}
