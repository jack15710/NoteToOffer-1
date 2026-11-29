/** Formatting helpers. All API timestamps are UTC ISO-8601; display is local. */

import { DEFAULT_LOCALE, INTL_LOCALES, type Locale } from "./i18n/config";

let currentLocale: Locale = DEFAULT_LOCALE;

/** Called by I18nProvider whenever the interface language changes. */
export function setFormatLocale(locale: Locale): void {
  currentLocale = locale;
}

function intlLocale(): string {
  return INTL_LOCALES[currentLocale];
}

export function formatDateTime(value?: string | null): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(intlLocale(), {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(date);
}

export function formatDate(value?: string | null): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(intlLocale(), { dateStyle: "medium" }).format(date);
}

export function formatNumber(value: number): string {
  return new Intl.NumberFormat(intlLocale()).format(value);
}

export function pluralize(count: number, singular: string, plural = `${singular}s`): string {
  return `${count} ${count === 1 ? singular : plural}`;
}

/** Only allow same-origin relative redirects after login. */
export function safeNextPath(value: string | null | undefined): string {
  if (!value) return "/app";
  if (!value.startsWith("/") || value.startsWith("//")) return "/app";
  if (value.startsWith("/login") || value.startsWith("/register")) return "/app";
  return value;
}

export function timeAgo(value?: string | null): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const seconds = Math.round((Date.now() - date.getTime()) / 1000);
  const relative = new Intl.RelativeTimeFormat(intlLocale(), { numeric: "auto" });
  if (seconds < 60) return relative.format(0, "second");
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return relative.format(-minutes, "minute");
  const hours = Math.round(minutes / 60);
  if (hours < 24) return relative.format(-hours, "hour");
  const days = Math.round(hours / 24);
  if (days < 30) return relative.format(-days, "day");
  return formatDate(value);
}
