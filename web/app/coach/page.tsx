import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { CoachView } from "@/components/coach/coach-view";
import { PageSkeleton } from "@/components/ui/skeleton";

export const metadata: Metadata = {
  title: "AVA coach",
  robots: { index: false, follow: false },
};

export default function CoachPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <Suspense
            fallback={
              <PageSkeleton />
            }
          >
            <CoachView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
