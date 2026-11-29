import type { Locale } from "./config";

export type Messages = Record<string, string>;

/**
 * English source strings are the keys (gettext style), matching iOS L10n.
 * Missing keys fall back to the key itself, which is readable English.
 */
export function translate(locale: Locale, messages: Messages, key: string, args: Array<string | number> = []): string {
  if (locale === "en") return interpolate(key, args);
  return interpolate(messages[key] ?? key, args);
}

export function interpolate(template: string, args: Array<string | number> = []): string {
  if (!args.length) return template;
  let value = template;
  args.forEach((arg, index) => {
    value = value.replaceAll(`{${index}}`, String(arg));
  });
  return value;
}

export function countKey(singular: string, plural: string, count: number): string {
  return count === 1 ? singular : plural;
}
