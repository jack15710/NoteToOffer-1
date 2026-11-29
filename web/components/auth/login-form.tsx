"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useAuth } from "./auth-provider";
import { ApiError } from "@/lib/api";
import { safeNextPath } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Turnstile, turnstileEnabled } from "./turnstile";
import { currentTurnstileToken } from "@/lib/turnstile-token";
import { AlertTriangle, Eye, EyeOff, Lock, Mail } from "@/components/icons";

export function LoginForm() {
  const { signIn, account, loading: authLoading } = useAuth();
  const { t } = useI18n();
  const router = useRouter();
  const searchParams = useSearchParams();
  const next = safeNextPath(searchParams.get("next"));

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [turnstileToken, setTurnstileToken] = useState("");
  const [turnstileReset, setTurnstileReset] = useState(0);

  useEffect(() => {
    if (!authLoading && account) router.replace(next);
  }, [account, authLoading, next, router]);

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError("");
    if (!email.trim() || !password) {
      setError(t("Enter your email and password."));
      return;
    }
    const token = currentTurnstileToken(turnstileToken);
    if (turnstileEnabled() && !token) {
      setError(t("Complete the human check before signing in."));
      return;
    }
    setLoading(true);
    try {
      await signIn({ email: email.trim(), password, cfToken: token });
      // The account effect above navigates after React commits the new auth
      // state. Navigating here can race RequireAuth and bounce back to /login.
    } catch (loginError) {
      if (loginError instanceof ApiError) {
        if (loginError.status === 429) {
          setError(t("Too many attempts. Wait a minute and try again."));
        } else if (loginError.code === "UNAUTHORIZED" || loginError.status === 401) {
          setError(t("Email or password is incorrect."));
        } else {
          setError(loginError.message);
        }
      } else {
        setError(t("Sign-in failed. Please try again."));
      }
      setTurnstileToken("");
      setTurnstileReset((value) => value + 1);
    } finally {
      setLoading(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      <Field label={t("Email")} htmlFor="login-email">
        <div className="relative">
          <Mail size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-ink-faint" />
          <Input
            id="login-email"
            type="email"
            autoComplete="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
            placeholder={t("you@example.com")}
            className="pl-10"
            required
          />
        </div>
      </Field>

      <Field
        label={t("Password")}
        htmlFor="login-password"
        hint={
          <span className="flex items-center justify-between gap-2">
            <span>{t("Use the password you set when you registered.")}</span>
            <a href="mailto:support@notetooffer.com?subject=Password%20help" className="font-medium text-accent hover:underline">
              {t("Forgot?")}
            </a>
          </span>
        }
      >
        <div className="relative">
          <Lock size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-ink-faint" />
          <Input
            id="login-password"
            type={showPassword ? "text" : "password"}
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            placeholder={t("Your password")}
            className="px-10"
            required
          />
          <button
            type="button"
            onClick={() => setShowPassword((value) => !value)}
            className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-2 text-ink-faint hover:text-ink"
            aria-label={t(showPassword ? "Hide password" : "Show password")}
          >
            {showPassword ? <EyeOff size={16} /> : <Eye size={16} />}
          </button>
        </div>
      </Field>

      <Turnstile
        onToken={(token) => {
          setTurnstileToken(token);
          if (token) setError("");
        }}
        resetKey={turnstileReset}
      />

      {error ? (
        <div className="flex items-start gap-2.5 rounded-tile border border-danger/20 bg-danger-soft px-3.5 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      <Button type="submit" loading={loading} fullWidth size="lg">
        {loading ? t("Signing in…") : t("Sign in")}
      </Button>

      <p className="text-center text-xs leading-5 text-ink-low">
        {t("New here?")}{" "}
        <Link
          href={`/register${next !== "/app" ? `?next=${encodeURIComponent(next)}` : ""}`}
          className="font-semibold text-accent hover:underline"
        >
          {t("Create a free account")}
        </Link>
      </p>
    </form>
  );
}
