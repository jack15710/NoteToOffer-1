"use client";

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { getApiActivitySnapshot, subscribeApiActivity } from "@/lib/api-activity";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

type Phase = "idle" | "waking" | "slow";

/**
 * Global cold-start feedback.
 * - 3s: "waking up" notice
 * - 25s: slower notice + retry
 * The retry reloads the page; tokens/cookies are preserved, so it never signs
 * the user out just because the API was slow.
 */
export function ApiActivityNotice() {
  const { t } = useI18n();
  const active = useSyncExternalStore(subscribeApiActivity, getApiActivitySnapshot, () => 0);
  const [phase, setPhase] = useState<Phase>("idle");
  const startedAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (active > 0) {
      if (startedAtRef.current === null) startedAtRef.current = Date.now();
      const elapsed = Date.now() - startedAtRef.current;
      const wakeTimer = window.setTimeout(() => {
        setPhase((current) => (current === "idle" ? "waking" : current));
      }, Math.max(0, 3_000 - elapsed));
      const slowTimer = window.setTimeout(() => setPhase("slow"), Math.max(0, 25_000 - elapsed));
      return () => {
        window.clearTimeout(wakeTimer);
        window.clearTimeout(slowTimer);
      };
    }

    const hideTimer = window.setTimeout(() => {
      startedAtRef.current = null;
      setPhase("idle");
    }, 600);
    return () => window.clearTimeout(hideTimer);
  }, [active]);

  if (phase === "idle") return null;

  return (
    <div
      className="fixed bottom-5 left-1/2 z-[95] flex max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-3 rounded-full border border-line bg-white px-4 py-2.5 text-xs font-medium text-ink shadow-lift"
      role="status"
      aria-live="polite"
    >
      <Spinner size={14} className="shrink-0 text-accent" />
      <span>
        {phase === "slow"
          ? t("The service is responding slowly. Tap to retry.")
          : t("Waking up the service — usually a few seconds…")}
      </span>
      {phase === "slow" ? (
        <Button size="sm" variant="secondary" onClick={() => window.location.reload()}>
          {t("Retry")}
        </Button>
      ) : null}
    </div>
  );
}
