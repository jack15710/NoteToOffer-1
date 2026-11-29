"use client";

import { useMemo } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useI18n } from "@/components/i18n/i18n-provider";
import { useReview } from "@/lib/use-review";
import { ReportContent } from "./report-content";
import { ReviewProgress } from "./review-progress";
import { ButtonLink } from "@/components/ui/button";
import { AlertTriangle } from "@/components/icons";

export function ReportView() {
  const { t } = useI18n();
  const searchParams = useSearchParams();
  const id = searchParams.get("id");
  const isAlign = searchParams.get("align") === "1";
  const { review, loading, error, polling, timedOut, demo, refresh } = useReview(id, {
    withUnits: false,
    poll: true,
  });

  const kind = useMemo(() => {
    if (isAlign) return "align";
    return review?.kind || "full";
  }, [isAlign, review?.kind]);

  if (!id) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-warning" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("No review selected")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">
          {t("Open a report from the workspace, or start a new review.")}
        </p>
        <ButtonLink href="/app" variant="primary" className="mt-5">
          {t("Go to workspace")}
        </ButtonLink>
      </div>
    );
  }

  if (loading && !review) {
    return (
      <div className="mx-auto max-w-4xl">
        <div className="skeleton h-8 w-56" />
        <div className="mt-6 grid gap-4 md:grid-cols-2">
          <div className="skeleton h-48" />
          <div className="skeleton h-48" />
        </div>
        <div className="skeleton mt-4 h-64" />
      </div>
    );
  }

  if (error) {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-danger" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("We couldn't open this review")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">{error}</p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <button
            type="button"
            onClick={refresh}
            className="btn-secondary"
          >
            {t("Try again")}
          </button>
          <ButtonLink href="/app" variant="primary">
            {t("Back to workspace")}
          </ButtonLink>
        </div>
      </div>
    );
  }

  if (!review) {
    return null;
  }

  if (review.status === "failed") {
    return (
      <div className="mx-auto max-w-lg card-surface p-8 text-center">
        <AlertTriangle size={26} className="mx-auto text-danger" />
        <h1 className="mt-3 text-lg font-semibold text-ink">{t("The review did not finish")}</h1>
        <p className="mt-2 text-sm leading-6 text-ink-mid">
          {review.error || t("The model or a downstream service failed while reading the resume.")}
        </p>
        {review.error_code ? (
          <p className="mt-2 font-mono text-[11px] text-ink-faint">{review.error_code}</p>
        ) : null}
        <p className="mt-3 text-xs leading-5 text-ink-low">
          {t(
            "The server refunds the credit when a review fails. You can start a new review or contact support with the review ID.",
          )}
        </p>
        <div className="mt-5 flex flex-col justify-center gap-2 sm:flex-row">
          <ButtonLink href="/app" variant="primary">
            {t("Start another review")}
          </ButtonLink>
          <Link
            href={`mailto:support@notetooffer.com?subject=Review%20failed%20${encodeURIComponent(review.review_id)}`}
            className="btn-secondary"
          >
            {t("Contact support")}
          </Link>
        </div>
      </div>
    );
  }

  if (review.status !== "done") {
    return (
      <ReviewProgress
        review={review}
        polling={polling}
        timedOut={timedOut}
        onRefresh={refresh}
        id={id}
      />
    );
  }

  return <ReportContent review={review} kind={kind} demo={demo} />;
}
