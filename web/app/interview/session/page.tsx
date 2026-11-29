import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { InterviewSessionView } from "@/components/interview/interview-session";
import { Spinner } from "@/components/ui/spinner";
import { LoadingLabel } from "@/components/i18n/loading-label";

export const metadata: Metadata = {
  title: "Interview session",
  robots: { index: false, follow: false },
};

export default function InterviewSessionPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <Suspense
            fallback={
              <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
                <Spinner /> <LoadingLabel label="Loading interview…" />
              </div>
            }
          >
            <InterviewSessionView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
