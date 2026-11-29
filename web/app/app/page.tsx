import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { ReviewWizard } from "@/components/review/review-wizard";
import { PageSkeleton } from "@/components/ui/skeleton";

export const metadata: Metadata = {
  title: "Workspace",
  robots: { index: false, follow: false },
};

export default function WorkspacePage() {
  return (
    <AppProviders>
      <RequireAuth>
      <AppShell>
        <Suspense
          fallback={
            <PageSkeleton />
          }
        >
          <ReviewWizard />
        </Suspense>
      </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
