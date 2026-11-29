"use client";

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import {
  DEFAULT_LOCALE,
  HTML_LANGS,
  INTL_LOCALES,
  isLocale,
  type Locale,
} from "@/lib/i18n/config";
import { translate, type Messages } from "@/lib/i18n";
import { setFormatLocale } from "@/lib/format";

const STORAGE_KEY = "nto.language";
const COOKIE_KEY = "nto_language";

interface I18nContextValue {
  locale: Locale;
  loading: boolean;
  setLocale: (locale: Locale) => Promise<void>;
  t: (key: string, ...args: Array<string | number>) => string;
  intlLocale: string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

function readCookie(): string | null {
  if (typeof document === "undefined") return null;
  const match = document.cookie.match(new RegExp(`(?:^|; )${COOKIE_KEY}=([^;]*)`));
  return match ? decodeURIComponent(match[1]) : null;
}

function readStoredLocale(): Locale {
  if (typeof window === "undefined") return DEFAULT_LOCALE;
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY);
    if (isLocale(stored)) return stored;
  } catch {
    // ignore storage failures (private mode)
  }
  const cookie = readCookie();
  return isLocale(cookie) ? cookie : DEFAULT_LOCALE;
}

function persist(locale: Locale) {
  try {
    window.localStorage.setItem(STORAGE_KEY, locale);
  } catch {
    // ignore
  }
  document.cookie = `${COOKIE_KEY}=${encodeURIComponent(locale)}; Path=/; Max-Age=31536000; SameSite=Lax`;
}

async function loadMessages(locale: Locale): Promise<Messages> {
  if (locale === "en") return {};
  const mod = await import("@/lib/i18n/messages/zh-Hans.json");
  return mod.default as Messages;
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(DEFAULT_LOCALE);
  const [messages, setMessages] = useState<Messages>({});
  const [loading, setLoading] = useState(false);

  const activate = useCallback(async (next: Locale, save: boolean) => {
    setLoading(true);
    try {
      const table = await loadMessages(next);
      setMessages(table);
      setLocaleState(next);
      setFormatLocale(next);
      document.documentElement.lang = HTML_LANGS[next];
      if (save) persist(next);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const queryLocale = params.get("lang");
    const stored = readStoredLocale();
    const target = isLocale(queryLocale) ? queryLocale : stored;
    if (isLocale(queryLocale)) {
      const url = new URL(window.location.href);
      url.searchParams.delete("lang");
      window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
    }
    if (target === DEFAULT_LOCALE) {
      setFormatLocale(DEFAULT_LOCALE);
      setLocaleState(DEFAULT_LOCALE);
      document.documentElement.lang = HTML_LANGS[DEFAULT_LOCALE];
      if (isLocale(queryLocale)) persist(DEFAULT_LOCALE);
      return;
    }
    void activate(target, isLocale(queryLocale));
  }, [activate]);

  const setLocale = useCallback(
    async (next: Locale) => {
      if (next === locale && !loading) return;
      await activate(next, true);
    },
    [activate, locale, loading],
  );

  const t = useCallback(
    (key: string, ...args: Array<string | number>) => translate(locale, messages, key, args),
    [locale, messages],
  );

  const value = useMemo<I18nContextValue>(
    () => ({
      locale,
      loading,
      setLocale,
      t,
      intlLocale: INTL_LOCALES[locale],
    }),
    [locale, loading, setLocale, t],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nContextValue {
  const context = useContext(I18nContext);
  if (!context) throw new Error("useI18n must be used inside I18nProvider");
  return context;
}
