"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useAuth } from "./auth-provider";
import { ApiError, sendEmailCode } from "@/lib/api";
import { safeNextPath } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Turnstile, turnstileEnabled } from "./turnstile";
import { currentTurnstileToken } from "@/lib/turnstile-token";
import { AlertTriangle, CheckCircle, Eye, EyeOff, Lock, Mail, User } from "@/components/icons";

function passwordIsStrong(value: string): boolean {
  return value.length >= 8 && /[A-Z]/.test(value) && /[a-z]/.test(value) && /\d/.test(value);
}

export function RegisterForm() {
  const { signUp, account, loading: authLoading } = useAuth();
  const { t } = useI18n();
  const router = useRouter();
  const searchParams = useSearchParams();
  const next = safeNextPath(searchParams.get("next"));

  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [agreed, setAgreed] = useState(false);
  const [error, setError] = useState("");
  const [devCode, setDevCode] = useState("");
  const [sending, setSending] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const [loading, setLoading] = useState(false);
  const [turnstileToken, setTurnstileToken] = useState("");
  const [turnstileReset, setTurnstileReset] = useState(0);

  const destination = next === "/app" ? "/app?welcome=1" : next;

  useEffect(() => {
    if (!authLoading && account) router.replace(destination);
  }, [account, authLoading, destination, router]);

  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setInterval(() => setCooldown((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearInterval(timer);
  }, [cooldown]);

  async function sendCode() {
    setError("");
    setDevCode("");
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim())) {
      setError(t("Enter a valid email first."));
      return;
    }
    setSending(true);
    try {
      const result = await sendEmailCode(email.trim());
      setCooldown(60);
      if (result?.debug_code) setDevCode(result.debug_code);
    } catch (sendError) {
      if (sendError instanceof ApiError && sendError.status === 429) {
        setError(t("A code was sent recently. Wait a minute before requesting another."));
      } else {
        setError(sendError instanceof ApiError ? sendError.message : t("We couldn't send the code."));
      }
    } finally {
      setSending(false);
    }
  }

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError("");
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim())) {
      setError(t("Enter a valid email address."));
      return;
    }
    if (!/^\d{4,8}$/.test(code.trim())) {
      setError(t("Enter the code from your email."));
      return;
    }
    if (!/^[A-Za-z0-9_]{3,24}$/.test(username.trim())) {
      setError(t("Username must be 3–24 characters: letters, numbers, or underscores."));
      return;
    }
    if (!passwordIsStrong(password)) {
      setError(t("Password must be at least 8 characters and include an uppercase letter, a lowercase letter, and a number."));
      return;
    }
    if (password !== confirm) {
      setError(t("Passwords do not match."));
      return;
    }
    if (!agreed) {
      setError(t("Please agree to the Terms and Privacy Policy."));
      return;
    }
    const token = currentTurnstileToken(turnstileToken);
    if (turnstileEnabled() && !token) {
      setError(t("Complete the human check before creating the account."));
      return;
    }

    setLoading(true);
    try {
      await signUp({
        email: email.trim(),
        code: code.trim(),
        username: username.trim(),
        password,
        cfToken: token,
      });
      // The account effect above waits for the auth state commit.
    } catch (registerError) {
      if (registerError instanceof ApiError) {
        const errorKeys: Record<string, string> = {
          EMAIL_TAKEN: "This email is already registered. Try signing in instead.",
          USERNAME_TAKEN: "That username is taken. Pick another one.",
          USERNAME_INVALID: "Username must be 3–24 characters: letters, numbers, or underscores.",
          PASSWORD_WEAK: "Use at least 8 characters with an uppercase letter, a lowercase letter, and a number.",
          CODE_INVALID: "That verification code is not valid. Check the email and try again.",
          CODE_EXPIRED: "The verification code expired. Request a new one.",
          RATE_LIMITED: "Too many attempts. Wait a minute and try again.",
        };
        const key = errorKeys[registerError.code];
        setError(key ? t(key) : registerError.message);
      } else {
        setError(t("We couldn't create the account. Please try again."));
      }
      setTurnstileToken("");
      setTurnstileReset((value) => value + 1);
    } finally {
      setLoading(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      <Field label={t("Email")} htmlFor="register-email">
        <div className="relative">
          <Mail size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-ink-faint" />
          <Input
            id="register-email"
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

      <Field label={t("Verification code")} htmlFor="register-code" hint={t("Send a code to your email, then enter it here.")}>
        <div className="flex gap-2">
          <Input
            id="register-code"
            inputMode="numeric"
            autoComplete="one-time-code"
            value={code}
            onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 8))}
            placeholder={t("6-digit code")}
            className="flex-1"
            required
          />
          <Button
            variant="secondary"
            onClick={() => void sendCode()}
            loading={sending}
            disabled={cooldown > 0}
            className="shrink-0 whitespace-nowrap"
          >
            {cooldown > 0 ? t("Resend in {0}s", cooldown) : t("Send code")}
          </Button>
        </div>
        {devCode ? (
          <p className="mt-2 flex items-center gap-1.5 rounded-tile border border-info/20 bg-info-soft px-2.5 py-1.5 text-xs text-info">
            <CheckCircle size={13} />
            {t("Local development code:")}{" "}
            <button type="button" onClick={() => setCode(devCode)} className="font-semibold underline">
              {devCode}
            </button>
          </p>
        ) : null}
      </Field>

      <Field label={t("Username")} htmlFor="register-username" hint={t("3–24 characters. Letters, numbers, and underscores.")}>
        <div className="relative">
          <User size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-ink-faint" />
          <Input
            id="register-username"
            autoComplete="username"
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            placeholder={t("alex_chen")}
            className="pl-10"
            required
          />
        </div>
      </Field>

      <Field
        label={t("Password")}
        htmlFor="register-password"
        hint={t("At least 8 characters, with an uppercase letter, a lowercase letter, and a number.")}
      >
        <div className="relative">
          <Lock size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-ink-faint" />
          <Input
            id="register-password"
            type={showPassword ? "text" : "password"}
            autoComplete="new-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            placeholder={t("Create a password")}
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

      <Field label={t("Confirm password")} htmlFor="register-confirm">
        <Input
          id="register-confirm"
          type={showPassword ? "text" : "password"}
          autoComplete="new-password"
          value={confirm}
          onChange={(event) => setConfirm(event.target.value)}
          placeholder={t("Repeat the password")}
          required
        />
      </Field>

      <label className="flex cursor-pointer items-start gap-2.5 text-xs leading-5 text-ink-mid">
        <input
          type="checkbox"
          checked={agreed}
          onChange={(event) => setAgreed(event.target.checked)}
          className="mt-0.5 h-4 w-4 rounded border-line-strong text-accent focus:ring-accent"
        />
        <span>
          {t("I agree to the")}{" "}
          <Link href="https://www.notetooffer.com/terms.html" className="font-medium text-accent hover:underline" target="_blank">
            {t("Terms of Service")}
          </Link>{" "}
          {t("and")}{" "}
          <Link href="https://www.notetooffer.com/privacy.html" className="font-medium text-accent hover:underline" target="_blank">
            {t("Privacy Policy")}
          </Link>
          {t(".")}
        </span>
      </label>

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
        {loading ? t("Creating your account…") : t("Create free account")}
      </Button>

      <p className="text-center text-xs leading-5 text-ink-low">
        {t("Already have an account?")}{" "}
        <Link
          href={`/login${next !== "/app" ? `?next=${encodeURIComponent(next)}` : ""}`}
          className="font-semibold text-accent hover:underline"
        >
          {t("Sign in")}
        </Link>
      </p>
    </form>
  );
}
