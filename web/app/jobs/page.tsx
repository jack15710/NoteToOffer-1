import type { Metadata } from "next";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { JobsView } from "@/components/jobs/jobs-view";

export const metadata: Metadata = {
  title: "Jobs",
  robots: { index: false, follow: false },
};

export default function JobsPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <JobsView />
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
