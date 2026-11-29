import type { Metadata } from "next";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { JournalView } from "@/components/journal/journal-view";

export const metadata: Metadata = {
  title: "Career journal",
  robots: { index: false, follow: false },
};

export default function JournalPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <JournalView />
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
