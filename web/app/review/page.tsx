import type { Metadata } from "next";
import { Suspense } from "react";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { ReviewEditor } from "@/components/editor/review-editor";
import { Spinner } from "@/components/ui/spinner";
import { LoadingLabel } from "@/components/i18n/loading-label";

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
            <div className="flex min-h-[50vh] items-center justify-center gap-2 text-sm text-ink-mid">
              <Spinner /> <LoadingLabel label="Loading editor…" />
            </div>
          }
        >
          <ReviewEditor />
        </Suspense>
      </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
