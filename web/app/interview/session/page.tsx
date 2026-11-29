import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { InterviewSessionView } from "@/components/interview/interview-session";
import { PageSkeleton } from "@/components/ui/skeleton";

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
              <PageSkeleton />
            }
          >
            <InterviewSessionView />
          </Suspense>
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
