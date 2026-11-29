"use client";

import { CheckCircle, AlertTriangle, Sparkles, Target } from "@/components/icons";
import { useI18n } from "@/components/i18n/i18n-provider";

/**
 * Marketing mock of the free anonymous report. Clearly labelled as a sample so
 * it is never mistaken for a real evaluation.
 */
export function ReportMock() {
  const { t } = useI18n();

  return (
    <div className="relative">
      <div className="absolute -inset-4 -z-10 rounded-[34px] bg-gradient-to-br from-accent-wash/70 via-paper to-paper-sunk blur-2xl" aria-hidden="true" />
      <div className="card-surface overflow-hidden rounded-hero">
        <div className="flex items-center justify-between border-b border-line px-5 py-3.5">
          <div className="flex items-center gap-2 text-xs font-semibold text-ink">
            <span className="flex h-6 w-6 items-center justify-center rounded-full bg-accent-soft text-accent">
              <Sparkles size={13} />
            </span>
            {t("Anonymous screening")}
          </div>
          <span className="rounded-full border border-line bg-paper px-2 py-0.5 text-[10px] font-medium uppercase tracking-[0.12em] text-ink-low">
            {t("Sample")}
          </span>
        </div>

        <div className="grid gap-5 p-5 sm:grid-cols-[auto_1fr] sm:items-center">
          <div className="flex items-center gap-4">
            <div className="relative flex h-24 w-24 items-center justify-center">
              <svg viewBox="0 0 100 100" className="h-24 w-24 -rotate-90" aria-hidden="true">
                <circle cx="50" cy="50" r="42" fill="none" stroke="#EDE5DA" strokeWidth="7" />
                <circle
                  cx="50"
                  cy="50"
                  r="42"
                  fill="none"
                  stroke="#C2410C"
                  strokeWidth="7"
                  strokeLinecap="round"
                  strokeDasharray="263.9"
                  strokeDashoffset="100.3"
                />
              </svg>
              <div className="absolute flex flex-col items-center">
                <span className="font-serif text-3xl font-semibold leading-none text-accent">62</span>
                <span className="mt-1 text-[9px] font-semibold uppercase tracking-[0.14em] text-ink-low">
                  / 100
                </span>
              </div>
            </div>
            <div className="sm:hidden">
              <p className="text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Overall")}</p>
              <p className="mt-1 font-serif text-lg font-semibold text-ink">{t("Needs work")}</p>
              <p className="mt-1 text-xs leading-5 text-ink-mid">{t("3 fixable gaps found.")}</p>
            </div>
          </div>

          <div className="hidden sm:block">
            <p className="text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Overall")}</p>
            <p className="mt-1 font-serif text-2xl font-semibold text-ink">{t("Needs work")}</p>
            <p className="mt-1 text-sm leading-6 text-ink-mid">
              {t("Your experience is relevant. The screen is losing you on structure and evidence.")}
            </p>
          </div>
        </div>

        <div className="border-t border-line px-5 py-4">
          <p className="text-[11px] font-semibold uppercase tracking-[0.12em] text-ink-low">
            {t("What to fix first")}
          </p>
          <ul className="mt-3 space-y-2.5">
            <li className="flex gap-2.5 text-[13px] leading-5 text-ink-mid">
              <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warning" />
              <span>
                <strong className="font-semibold text-ink">{t("Missing standard section:")}</strong>{" "}
                {t("Skills")}
              </span>
            </li>
            <li className="flex gap-2.5 text-[13px] leading-5 text-ink-mid">
              <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warning" />
              <span>
                <strong className="font-semibold text-ink">{t("2 bullets are too long")}</strong>{" "}
                {t("— split them so a 6-second scan can find the outcome.")}
              </span>
            </li>
            <li className="flex gap-2.5 text-[13px] leading-5 text-ink-mid">
              <Target size={15} className="mt-0.5 shrink-0 text-accent" />
              <span>
                <strong className="font-semibold text-ink">{t("JD coverage 38%")}</strong>{" "}
                {t("— missing A/B testing, SQL, roadmap.")}
              </span>
            </li>
          </ul>
        </div>

        <div className="flex items-center justify-between gap-3 border-t border-line bg-paper px-5 py-3.5">
          <span className="flex items-center gap-1.5 text-[11px] text-ink-low">
            <CheckCircle size={13} className="text-success" />
            {t("Parsed on your device")}
          </span>
          <span className="text-xs font-semibold text-accent">{t("See the full review →")}</span>
        </div>
      </div>
    </div>
  );
}
