import type { Metadata } from "next";
import { Suspense } from "react";
import { AuthProvider } from "@/components/auth/auth-provider";
import { AuthShell } from "@/components/auth/auth-shell";
import { RegisterForm } from "@/components/auth/register-form";
import { Spinner } from "@/components/ui/spinner";

export const metadata: Metadata = {
  title: "Create a free account",
  description:
    "Create a free NoteToOffer account to run a five-seat resume review and edit your resume with evidence-backed suggestions.",
  alternates: { canonical: "/register" },
  robots: { index: false, follow: true },
};

export default function RegisterPage() {
  return (
    <AuthProvider>
      <AuthShell
      title="Create your free account."
      subtitle="Save a resume snapshot, run the full review, and open the three-pane editor. No credit card."
      footer={null}
    >
      <Suspense
        fallback={
          <div className="flex items-center gap-2 py-8 text-sm text-ink-mid">
            <Spinner size={16} /> Loading registration…
          </div>
        }
      >
        <RegisterForm />
      </Suspense>
      </AuthShell>
    </AuthProvider>
  );
}
