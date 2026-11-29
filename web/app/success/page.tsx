import type { Metadata } from "next";
import { Suspense } from "react";
import { AppProviders } from "@/components/app-providers";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppShell } from "@/components/app-shell";
import { PageSkeleton } from "@/components/ui/skeleton";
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
              <PageSkeleton />
            }
          >
            <PaymentSuccessView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
