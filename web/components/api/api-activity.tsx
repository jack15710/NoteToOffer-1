"use client";

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { getApiActivitySnapshot, subscribeApiActivity } from "@/lib/api";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Spinner } from "@/components/ui/spinner";

/** Calm cold-start notice shown only when API work is still running after 800ms. */
export function ApiActivityNotice() {
  const { t } = useI18n();
  const active = useSyncExternalStore(subscribeApiActivity, getApiActivitySnapshot, () => 0);
  const [slow, setSlow] = useState(false);
  const hideTimerRef = useRef<number | null>(null);

  useEffect(() => {
    if (active > 0) {
      if (hideTimerRef.current) {
        window.clearTimeout(hideTimerRef.current);
        hideTimerRef.current = null;
      }
      const timer = window.setTimeout(() => setSlow(true), 800);
      return () => window.clearTimeout(timer);
    }
    // Sequentially-issued page requests briefly drop the counter to zero.
    // Keep the notice visible for a moment instead of flickering between calls.
    hideTimerRef.current = window.setTimeout(() => setSlow(false), 500);
    return () => {
      if (hideTimerRef.current) window.clearTimeout(hideTimerRef.current);
    };
  }, [active]);

  if (!slow) return null;

  return (
    <div
      className="fixed bottom-5 left-1/2 z-[95] flex -translate-x-1/2 items-center gap-2 rounded-full border border-line bg-white px-4 py-2.5 text-xs font-medium text-ink shadow-lift"
      role="status"
      aria-live="polite"
    >
      <Spinner size={14} className="text-accent" />
      {t("Waking up the service…")}
    </div>
  );
}
