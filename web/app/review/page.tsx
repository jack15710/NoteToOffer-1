import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { ReviewEditor } from "@/components/editor/review-editor";
import { PageSkeleton } from "@/components/ui/skeleton";

export const metadata: Metadata = {
  title: "Resume editor",
  robots: { index: false, follow: false },
};

export default function ReviewPage() {
  return (
    <AppProviders>
      <RequireAuth>
      <AppShell wide>
        <Suspense
          fallback={
            <PageSkeleton />
          }
        >
          <ReviewEditor />
        </Suspense>
      </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
