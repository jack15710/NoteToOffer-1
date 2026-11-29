import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { CoachView } from "@/components/coach/coach-view";
import { Spinner } from "@/components/ui/spinner";
import { LoadingLabel } from "@/components/i18n/loading-label";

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
              <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
                <Spinner /> <LoadingLabel label="Loading AVA…" />
              </div>
            }
          >
            <CoachView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
