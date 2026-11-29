"use client";

import { cn } from "@/lib/cn";
import { useI18n } from "@/components/i18n/i18n-provider";

export function scoreTone(score: number | null): {
  stroke: string;
  text: string;
  band: string;
  description: string;
} {
  if (score === null) {
    return {
      stroke: "#9C938A",
      text: "text-ink-mid",
      band: "Not scored",
      description: "The report did not include a score.",
    };
  }
  if (score >= 80) {
    return {
      stroke: "#116932",
      text: "text-success",
      band: "Strong",
      description: "Competitive on the structural and keyword checks.",
    };
  }
  if (score >= 60) {
    return {
      stroke: "#C2410C",
      text: "text-accent",
      band: "Needs work",
      description: "There are fixable gaps before a recruiter screen.",
    };
  }
  return {
    stroke: "#B42318",
    text: "text-danger",
    band: "At risk",
    description: "Several basics are likely to trip a screen or an ATS parse.",
  };
}

export function ScoreRing({
  score,
  size = 112,
  strokeWidth = 8,
  showBand = false,
  className,
}: {
  score: number | null;
  size?: number;
  strokeWidth?: number;
  showBand?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const value = score === null ? 0 : Math.max(0, Math.min(100, score));
  const radius = (size - strokeWidth) / 2;
  const circumference = 2 * Math.PI * radius;
  const offset = circumference - (value / 100) * circumference;
  const tone = scoreTone(score);

  return (
    <div
      className={cn("relative inline-flex items-center justify-center", className)}
      style={{ width: size, height: size }}
      role="img"
      aria-label={score === null ? t("Score unavailable") : t("Score {0} out of 100", score)}
    >
      <svg width={size} height={size} className="-rotate-90" aria-hidden="true">
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke="#EDE5DA"
          strokeWidth={strokeWidth}
        />
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke={tone.stroke}
          strokeWidth={strokeWidth}
          strokeLinecap="round"
          strokeDasharray={circumference}
          strokeDashoffset={offset}
          className="transition-[stroke-dashoffset] duration-700 ease-out"
        />
      </svg>
      <div className="absolute inset-0 flex flex-col items-center justify-center">
        <span
          className={cn("font-serif font-semibold leading-none tracking-tight", tone.text)}
          style={{ fontSize: size * 0.3 }}
        >
          {score === null ? "—" : Math.round(score)}
        </span>
        {showBand ? (
          <span className="mt-1 text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
            {t(tone.band)}
          </span>
        ) : null}
      </div>
    </div>
  );
}
