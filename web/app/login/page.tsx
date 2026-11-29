import type { Metadata } from "next";
import { Suspense } from "react";
import { AuthProvider } from "@/components/auth/auth-provider";
import { AuthShell } from "@/components/auth/auth-shell";
import { LoginForm } from "@/components/auth/login-form";
import { Spinner } from "@/components/ui/spinner";

export const metadata: Metadata = {
  title: "Sign in",
  description: "Sign in to your NoteToOffer account to run a full resume review and open the editor.",
  alternates: { canonical: "/login" },
  robots: { index: false, follow: true },
};

export default function LoginPage() {
  return (
    <AuthProvider>
      <AuthShell
      title="Welcome back."
      subtitle="Sign in to continue a review, open the editor, or check your remaining credits."
      footer={null}
    >
      <Suspense
        fallback={
          <div className="flex items-center gap-2 py-8 text-sm text-ink-mid">
            <Spinner size={16} /> Loading sign-in…
          </div>
        }
      >
        <LoginForm />
      </Suspense>
      </AuthShell>
    </AuthProvider>
  );
}
