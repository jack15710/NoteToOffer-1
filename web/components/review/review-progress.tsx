"use client";

import Link from "next/link";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { AlertTriangle, ArrowLeft, RefreshCw } from "@/components/icons";
import { useI18n } from "@/components/i18n/i18n-provider";
import type { ReviewData } from "@/lib/types";

const steps = [
  { key: "queued", label: "Queued" },
  { key: "running", label: "Panel reading" },
  { key: "done", label: "Consolidating" },
];

export function ReviewProgress({
  review,
  polling,
  timedOut,
  onRefresh,
  id,
}: {
  review: ReviewData | null;
  polling: boolean;
  timedOut: boolean;
  onRefresh: () => void;
  id: string;
}) {
  const { t } = useI18n();
  const status = review?.status || "queued";
  const activeIndex = status === "queued" ? 0 : status === "running" ? 1 : 2;
  const progressChars = review?.progress_chars;

  return (
    <div className="mx-auto max-w-2xl">
      <div className="card-surface overflow-hidden">
        <div className="border-b border-line px-6 py-5">
          <div className="flex items-center gap-3">
            <span className="flex h-10 w-10 items-center justify-center rounded-full bg-accent-soft text-accent">
              {timedOut ? <AlertTriangle size={19} /> : <Spinner size={19} />}
            </span>
            <div>
              <h1 className="text-lg font-semibold text-ink">
                {timedOut
                  ? t("This review is taking longer than expected")
                  : status === "queued"
                    ? t("Your review is queued")
                    : t("The panel is reading your resume")}
              </h1>
              <p className="mt-0.5 text-xs text-ink-low">
                {t("Usually 3–8 minutes. You can leave this page — the review keeps running.")}
              </p>
            </div>
          </div>
        </div>

        <div className="px-6 py-5">
          <ol className="grid grid-cols-3 gap-2">
            {steps.map((step, index) => (
              <li key={step.key}>
                <div
                  className={`h-1.5 rounded-full ${
                    index <= activeIndex ? "bg-accent" : "bg-paper-deep"
                  } ${index === activeIndex && polling ? "animate-pulse-soft" : ""}`}
                />
                <p
                  className={`mt-2 text-[11px] font-medium ${
                    index <= activeIndex ? "text-ink" : "text-ink-faint"
                  }`}
                >
                  {t(step.label)}
                </p>
              </li>
            ))}
          </ol>

          {typeof progressChars === "number" && progressChars > 0 ? (
            <p className="mt-5 inline-flex items-center gap-2 rounded-full border border-line bg-paper px-3 py-1.5 text-xs text-ink-mid">
              <span className="h-1.5 w-1.5 animate-pulse-soft rounded-full bg-accent" />
              {t("The panel has discussed {0} characters so far", progressChars.toLocaleString())}
            </p>
          ) : null}

          <div className="mt-5 rounded-tile border border-line bg-paper px-4 py-3">
            <p className="text-xs leading-5 text-ink-low">
              {t("Review ID")} <span className="font-mono text-ink-mid">{id}</span>
            </p>
            <p className="mt-1 text-xs leading-5 text-ink-low">
              {t(
                "Polling every 5 seconds, up to 30 minutes. If the review fails, the server refunds the credit automatically.",
              )}
            </p>
          </div>

          {timedOut ? (
            <div className="mt-4 rounded-tile border border-warning/20 bg-warning-soft px-3.5 py-3 text-xs leading-5 text-warning">
              {t(
                "We stopped automatic polling after 30 minutes. Refresh once to check the latest state, or contact support with the review ID above.",
              )}
            </div>
          ) : null}

          <div className="mt-5 flex flex-col gap-2 sm:flex-row">
            <Button onClick={onRefresh} variant="secondary" iconLeft={<RefreshCw size={15} />}>
              {t("Refresh now")}
            </Button>
            <Link
              href="/app"
              className="inline-flex items-center justify-center gap-1.5 rounded-full px-4 py-2.5 text-sm font-medium text-ink-mid hover:bg-paper-sunk hover:text-ink"
            >
              <ArrowLeft size={15} /> {t("Back to workspace")}
            </Link>
          </div>
        </div>
      </div>
    </div>
  );
}
