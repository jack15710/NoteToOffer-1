import type { Metadata } from "next";
import { Suspense } from "react";
import { AppProviders } from "@/components/app-providers";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppShell } from "@/components/app-shell";
import { LoadingLabel } from "@/components/i18n/loading-label";
import { Spinner } from "@/components/ui/spinner";
import { PaymentSuccessView } from "@/components/billing/payment-success-view";

export const metadata: Metadata = {
  title: "Payment status",
  robots: { index: false, follow: false },
};

export default function SuccessPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <Suspense
            fallback={
              <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
                <Spinner /> <LoadingLabel label="Checking your payment…" />
              </div>
            }
          >
            <PaymentSuccessView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
