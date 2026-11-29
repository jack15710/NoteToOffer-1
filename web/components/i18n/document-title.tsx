"use client";

import { useEffect } from "react";
import { usePathname } from "next/navigation";
import { useI18n } from "@/components/i18n/i18n-provider";

const TITLES: Record<string, string> = {
  "/": "ATS resume check & evidence-based resume review",
  "/ats-resume-checker": "Free ATS resume checker",
  "/pricing": "Pricing",
  "/login": "Sign in",
  "/register": "Create a free account",
  "/app": "Workspace",
  "/review": "Resume editor",
  "/report": "Review report",
  "/account": "Account",
  "/interview": "Interview practice",
  "/interview/session": "Interview session",
  "/journal": "Career journal",
  "/coach": "AVA coach",
  "/jobs": "Jobs",
  "/success": "Payment status",
  "/promo": "Promo center",
};

export function DocumentTitle() {
  const pathname = usePathname();
  const { t, locale } = useI18n();

  const path = (pathname || "/").replace(/\/+$/, "") || "/";

  useEffect(() => {
    const key = TITLES[path] || "NoteToOffer";
    const apply = () => {
      document.title = `${t(key)} — NoteToOffer`;
    };
    apply();
    const timer = window.setTimeout(apply, 120);
    return () => window.clearTimeout(timer);
  }, [locale, path, t]);

  return null;
}
