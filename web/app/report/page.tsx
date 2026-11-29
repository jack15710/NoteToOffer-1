import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { ReportView } from "@/components/review/report-view";
import { PageSkeleton } from "@/components/ui/skeleton";

export const metadata: Metadata = {
  title: "Review report",
  robots: { index: false, follow: false },
};

export default function ReportPage() {
  return (
    <AppProviders>
      <RequireAuth>
      <AppShell>
        <Suspense
          fallback={
            <PageSkeleton />
          }
        >
          <ReportView />
        </Suspense>
      </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
