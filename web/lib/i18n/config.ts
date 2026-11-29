export const LOCALES = ["en", "zh-Hans"] as const;

export type Locale = (typeof LOCALES)[number];

export const DEFAULT_LOCALE: Locale = "en";

/** Native self-names, never translated (mirrors iOS `displayName`). */
export const LOCALE_LABELS: Record<Locale, string> = {
  en: "English",
  "zh-Hans": "中文（简体）",
};

/** BCP-47 tags for <html lang>, hreflang, and Intl. */
export const HTML_LANGS: Record<Locale, string> = {
  en: "en",
  "zh-Hans": "zh-Hans",
};

export const INTL_LOCALES: Record<Locale, string> = {
  en: "en-US",
  "zh-Hans": "zh-CN",
};

export function isLocale(value: unknown): value is Locale {
  return typeof value === "string" && (LOCALES as readonly string[]).includes(value);
}

/** API report/resume language is `en` or `zh` (legacy), not the UI locale. */
export function toReportLanguage(locale: Locale): "en" | "zh" {
  return locale === "zh-Hans" ? "zh" : "en";
}
