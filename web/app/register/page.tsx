import type { Metadata } from "next";
import { Suspense } from "react";
import { AuthProvider } from "@/components/auth/auth-provider";
import { AuthShell } from "@/components/auth/auth-shell";
import { AuthLoading } from "@/components/auth/auth-loading";
import { RegisterForm } from "@/components/auth/register-form";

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
      <Suspense fallback={<AuthLoading label="Loading registration…" />}>
        <RegisterForm />
      </Suspense>
      </AuthShell>
    </AuthProvider>
  );
}
