"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { fetchPaywallEntitlements } from "@/lib/api";
import type { PaywallEntitlements } from "@/lib/types";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Button, ButtonLink } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { AlertTriangle, CheckCircle, Lock, RefreshCw } from "@/components/icons";

type Phase = "checking" | "active" | "pending" | "failed";

const MAX_ATTEMPTS = 6;
const RETRY_MS = 5_000;

function isActive(data: PaywallEntitlements | null): boolean {
  if (!data) return false;
  const tier = String(data.v71_tier || data.tier || "").toLowerCase();
  if (tier === "standard" || tier === "pro") return true;
  return (data.entitlements || []).some((item) =>
    /standard|pro|export|std_|creem/i.test(String(item.sku || "")),
  );
}

export function PaymentSuccessView() {
  const { t } = useI18n();
  const params = useSearchParams();
  const checkoutId =
    params.get("checkout_id") || params.get("checkout_session_id") || params.get("session_id") || params.get("order_id") || "";
  const status = (params.get("status") || "").toLowerCase();
  const [phase, setPhase] = useState<Phase>(
    status === "failed" || status === "cancelled" || status === "canceled" ? "failed" : "checking",
  );
  const [entitlements, setEntitlements] = useState<PaywallEntitlements | null>(null);
  const [attempts, setAttempts] = useState(0);
  const cancelledRef = useRef(false);

  const check = useCallback(async (): Promise<boolean> => {
    try {
      const data = await fetchPaywallEntitlements();
      if (cancelledRef.current) return false;
      setEntitlements(data);
      if (isActive(data)) {
        setPhase("active");
        return true;
      }
      return false;
    } catch {
      return false;
    }
  }, []);

  useEffect(() => {
    cancelledRef.current = false;
    if (phase === "failed") return;
    let timer: number | undefined;
    let attempt = 0;

    const run = async () => {
      const active = await check();
      if (cancelledRef.current || active) return;
      attempt += 1;
      setAttempts(attempt);
      if (attempt >= MAX_ATTEMPTS) {
        setPhase("pending");
        return;
      }
      timer = window.setTimeout(() => void run(), RETRY_MS);
    };

    void run();
    return () => {
      cancelledRef.current = true;
      if (timer) window.clearTimeout(timer);
    };
    // Intentionally run once for the checkout reference; Refresh re-checks manually.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [checkoutId]);

  const retry = async () => {
    setPhase("checking");
    setAttempts(0);
    const active = await check();
    if (!active) setPhase("pending");
  };

  return (
    <div className="mx-auto max-w-2xl py-6 sm:py-10">
      <p className="eyebrow">{t("Billing")}</p>
      <h1 className="display mt-2 text-3xl font-semibold leading-tight text-ink sm:text-4xl">
        {phase === "active"
          ? t("Payment confirmed.")
          : phase === "failed"
            ? t("Payment not completed.")
            : t("Confirming your payment…")}
      </h1>
      <p className="mt-3 text-sm leading-6 text-ink-mid">
        {phase === "active"
          ? t("Standard membership is active on this account. PDF and DOCX exports are unlocked.")
          : phase === "failed"
            ? t("The checkout was cancelled or did not complete. You have not been granted Standard access by this page.")
            : t("We are checking your account entitlement with the server. This can take a few seconds while the payment webhook arrives.")}
      </p>

      <div className="card-surface mt-6 p-5 sm:p-6">
        <div className="flex items-start gap-3">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-paper-sunk">
            {phase === "active" ? (
              <CheckCircle size={22} className="text-success" />
            ) : phase === "failed" ? (
              <AlertTriangle size={21} className="text-danger" />
            ) : phase === "pending" ? (
              <Lock size={20} className="text-warning" />
            ) : (
              <Spinner size={19} className="text-accent" />
            )}
          </span>
          <div className="min-w-0">
            <p className="text-sm font-semibold text-ink">
              {phase === "active"
                ? t("Standard is active")
                : phase === "failed"
                  ? t("No charge was confirmed here")
                  : phase === "pending"
                    ? t("Payment is still processing")
                    : t("Checking with the server…")}
            </p>
            <p className="mt-1 text-xs leading-5 text-ink-mid">
              {phase === "active"
                ? t("You can close this page and open the workspace. If you export from a different browser, sign in with the same account.")
                : phase === "pending"
                  ? t("The payment provider may still be confirming the subscription. Refresh in a moment, or check your account after signing in.")
                  : t("If you believe you were charged, contact support with the order reference below. We do not mark an account as paid from this page.")}
            </p>
            {checkoutId ? (
              <p className="mt-2 break-all text-[11px] text-ink-low">
                {t("Order reference: {0}", checkoutId)}
              </p>
            ) : null}
            {phase === "checking" && attempts > 0 ? (
              <p className="mt-1 text-[11px] text-ink-low">
                {t("Checked {0} of {1} times.", attempts, MAX_ATTEMPTS)}
              </p>
            ) : null}
          </div>
        </div>

        <div className="mt-5 flex flex-wrap gap-2">
          {phase === "active" ? (
            <>
              <ButtonLink href="/app" variant="primary">
                {t("Open the workspace")}
              </ButtonLink>
              <ButtonLink href="/account" variant="secondary">
                {t("View account")}
              </ButtonLink>
            </>
          ) : phase === "pending" ? (
            <>
              <Button onClick={() => void retry()} iconLeft={<RefreshCw size={14} />}>
                {t("Refresh status")}
              </Button>
              <ButtonLink href="/account" variant="secondary">
                {t("View account")}
              </ButtonLink>
            </>
          ) : phase === "failed" ? (
            <>
              <ButtonLink href="/pricing" variant="primary">
                {t("Back to pricing")}
              </ButtonLink>
              <ButtonLink href="/account" variant="secondary">
                {t("View account")}
              </ButtonLink>
            </>
          ) : (
            <Button onClick={() => void retry()} variant="secondary" iconLeft={<RefreshCw size={14} />}>
              {t("Check again")}
            </Button>
          )}
          <a
            href="mailto:support@notetooffer.com?subject=Payment%20question"
            className="inline-flex min-h-10 items-center rounded-full px-4 text-sm font-medium text-ink-mid hover:bg-paper-sunk hover:text-ink"
          >
            {t("Contact support")}
          </a>
        </div>
      </div>

      <p className="mt-4 text-center text-[11px] leading-5 text-ink-low">
        {t("This page does not collect card details and does not grant membership by itself. Entitlements are confirmed by the server.")}{" "}
        <Link href="/pricing" className="underline underline-offset-2 hover:text-accent">
          {t("View Standard")}
        </Link>
      </p>
    </div>
  );
}
