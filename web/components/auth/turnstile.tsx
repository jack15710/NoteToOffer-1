"use client";

import { useEffect, useRef, useState } from "react";
import { cn } from "@/lib/cn";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Spinner } from "@/components/ui/spinner";

declare global {
  interface Window {
    turnstile?: {
      render: (
        container: HTMLElement,
        options: {
          sitekey: string;
          theme?: "light" | "dark" | "auto";
          size?: "normal" | "compact" | "flexible";
          callback?: (token: string) => void;
          "expired-callback"?: () => void;
          "error-callback"?: () => void;
        },
      ) => string;
      reset: (widgetId?: string) => void;
      remove: (widgetId?: string) => void;
    };
  }
}

const SCRIPT_SRC = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
let scriptPromise: Promise<void> | null = null;

function loadTurnstileScript(): Promise<void> {
  if (typeof window === "undefined") return Promise.reject(new Error("no window"));
  if (window.turnstile) return Promise.resolve();
  if (scriptPromise) return scriptPromise;
  scriptPromise = new Promise<void>((resolve, reject) => {
    const existing = document.querySelector<HTMLScriptElement>(`script[src="${SCRIPT_SRC}"]`);
    if (existing) {
      existing.addEventListener("load", () => resolve(), { once: true });
      existing.addEventListener("error", () => reject(new Error("Turnstile failed to load")), {
        once: true,
      });
      return;
    }
    const script = document.createElement("script");
    script.src = SCRIPT_SRC;
    script.async = true;
    script.defer = true;
    script.onload = () => resolve();
    script.onerror = () => reject(new Error("Turnstile failed to load"));
    document.head.appendChild(script);
  });
  return scriptPromise;
}

interface TurnstileProps {
  onToken: (token: string) => void;
  resetKey?: number;
  className?: string;
}

/**
 * Cloudflare Turnstile. If no site key is configured we render nothing and the
 * caller sends an empty cf_token — the API intentionally allows that in local
 * development when TURNSTILE_SECRET is unset.
 */
export function Turnstile({ onToken, resetKey = 0, className }: TurnstileProps) {
  const { t } = useI18n();
  const siteKey = process.env.NEXT_PUBLIC_TURNSTILE_SITE_KEY || "";
  const containerRef = useRef<HTMLDivElement>(null);
  const widgetRef = useRef<string | null>(null);
  const callbackRef = useRef(onToken);
  const [status, setStatus] = useState<"loading" | "ready" | "error">(
    siteKey ? "loading" : "ready",
  );
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    callbackRef.current = onToken;
  }, [onToken]);

  // Do not fetch the 1.8 MB Turnstile challenge on first paint when the widget
  // is below the fold (notably the ATS tool page). Load it as it approaches view.
  useEffect(() => {
    if (!siteKey) return;
    const node = containerRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "240px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [siteKey]);

  useEffect(() => {
    if (!siteKey || !visible) return;
    let cancelled = false;

    const render = async () => {
      try {
        await loadTurnstileScript();
        if (cancelled || !window.turnstile || !containerRef.current) return;
        containerRef.current.innerHTML = "";
        widgetRef.current = window.turnstile.render(containerRef.current, {
          sitekey: siteKey,
          theme: "light",
          size: "flexible",
          callback: (token) => {
            callbackRef.current(token);
            if (token) setStatus("ready");
          },
          "expired-callback": () => callbackRef.current(""),
          "error-callback": () => {
            callbackRef.current("");
            if (!cancelled) setStatus("error");
          },
        });
        if (!cancelled) setStatus("ready");
      } catch {
        if (!cancelled) setStatus("error");
      }
    };

    void render();

    return () => {
      cancelled = true;
      if (widgetRef.current && window.turnstile) {
        try {
          window.turnstile.remove(widgetRef.current);
        } catch {
          // ignore
        }
      }
      widgetRef.current = null;
    };
  }, [siteKey, visible]);

  useEffect(() => {
    if (!siteKey || !widgetRef.current || !window.turnstile) return;
    try {
      window.turnstile.reset(widgetRef.current);
      callbackRef.current("");
    } catch {
      // ignore
    }
  }, [resetKey, siteKey]);

  if (!siteKey) return null;

  return (
    <div className={cn("min-h-[65px]", className)}>
      {status === "loading" ? (
        <div className="flex h-[65px] items-center gap-2 text-xs text-ink-low">
          <Spinner size={14} />
          {t("Preparing the human check…")}
        </div>
      ) : null}
      {status === "error" ? (
        <p className="rounded-tile border border-warning/20 bg-warning-soft px-3 py-2 text-xs text-warning">
          {t("The human check could not load. Refresh the page and try again.")}
        </p>
      ) : null}
      <div ref={containerRef} className={status === "error" ? "hidden" : undefined} />
    </div>
  );
}

export function turnstileEnabled(): boolean {
  return Boolean(process.env.NEXT_PUBLIC_TURNSTILE_SITE_KEY);
}
