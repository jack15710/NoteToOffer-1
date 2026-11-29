import type { Metadata } from "next";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { InterviewHome } from "@/components/interview/interview-home";

export const metadata: Metadata = {
  title: "Interview practice",
  robots: { index: false, follow: false },
};

export default function InterviewPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <InterviewHome />
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
