"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { useI18n } from "@/components/i18n/i18n-provider";
import { CheckCircle, Info, AlertTriangle, X } from "@/components/icons";

type Tone = "success" | "error" | "info";

interface ToastItem {
  id: number;
  message: string;
  tone: Tone;
}

interface ToastContextValue {
  toast: (message: string, tone?: Tone) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

const toneStyles: Record<Tone, string> = {
  success: "border-success/20 bg-white text-ink",
  error: "border-danger/25 bg-white text-ink",
  info: "border-line bg-white text-ink",
};

const toneIcons: Record<Tone, ReactNode> = {
  success: <CheckCircle size={18} className="text-success" />,
  error: <AlertTriangle size={18} className="text-danger" />,
  info: <Info size={18} className="text-accent" />,
};

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [items, setItems] = useState<ToastItem[]>([]);
  const counter = useRef(0);

  const remove = useCallback((id: number) => {
    setItems((current) => current.filter((item) => item.id !== id));
  }, []);

  const toast = useCallback(
    (message: string, tone: Tone = "info") => {
      const id = ++counter.current;
      setItems((current) => [...current.slice(-2), { id, message, tone }]);
      window.setTimeout(() => remove(id), 5000);
    },
    [remove],
  );

  const value = useMemo(() => ({ toast }), [toast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div
        className="pointer-events-none fixed inset-x-4 bottom-4 z-[100] flex flex-col items-center gap-2 sm:left-auto sm:right-6 sm:bottom-6 sm:items-end"
        aria-live="polite"
        aria-atomic="false"
      >
        {items.map((item) => (
          <div
            key={item.id}
            className={cn(
              "pointer-events-auto flex w-full max-w-sm items-start gap-3 rounded-card border px-4 py-3 text-sm shadow-lift animate-fade-up",
              toneStyles[item.tone],
            )}
          >
            <span className="mt-0.5 shrink-0">{toneIcons[item.tone]}</span>
            <p className="flex-1 leading-5">{item.message}</p>
            <button
              type="button"
              onClick={() => remove(item.id)}
              className="rounded p-1 text-ink-faint transition hover:bg-paper-sunk hover:text-ink"
              aria-label={t("Dismiss notification")}
            >
              <X size={14} />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast(): ToastContextValue {
  const context = useContext(ToastContext);
  if (!context) throw new Error("useToast must be used inside ToastProvider");
  return context;
}
