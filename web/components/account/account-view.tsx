"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useAuth } from "@/components/auth/auth-provider";
import { LanguageSwitcher } from "@/components/i18n/language-switcher";
import { clearAuth } from "@/lib/auth-store";
import { ApiError, deleteAccount, fetchHomeStatus, fetchPromoMe, redeemCode } from "@/lib/api";
import { formatDate, formatDateTime } from "@/lib/format";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Skeleton } from "@/components/ui/skeleton";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/cn";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle,
  Copy,
  Info,
  Lock,
  Mail,
  Sparkles,
  Target,
  Trash,
  User,
} from "@/components/icons";
import type { HomeStatus, PromoMe } from "@/lib/types";

export function AccountView() {
  const { account, signOut, refreshAccount } = useAuth();
  const router = useRouter();
  const { toast } = useToast();
  const { t } = useI18n();
  const [promo, setPromo] = useState<PromoMe | null>(null);
  const [home, setHome] = useState<HomeStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [redeem, setRedeem] = useState("");
  const [redeeming, setRedeeming] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteConfirm, setDeleteConfirm] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  const [refreshing, setRefreshing] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const [promoResult, homeResult] = await Promise.allSettled([
        fetchPromoMe(),
        fetchHomeStatus(),
      ]);
      if (promoResult.status === "fulfilled") setPromo(promoResult.value);
      else setError(t("Credits and invite code are unavailable on this deployment."));
      if (homeResult.status === "fulfilled") setHome(homeResult.value);
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
    void refreshAccount();
  }, [load, refreshAccount]);

  async function copyInvite() {
    if (!promo?.invite_code) return;
    try {
      await navigator.clipboard.writeText(promo.invite_code);
      toast(t("Invite code copied."), "success");
    } catch {
      toast(t("Your invite code is {0}", promo.invite_code), "info");
    }
  }

  async function submitRedeem(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const code = redeem.trim().toUpperCase();
    if (!code) return;
    setRedeeming(true);
    setError("");
    try {
      const result = await redeemCode(code);
      const granted = result?.granted || {};
      const summary = Object.entries(granted)
        .filter(([, amount]) => amount > 0)
        .map(([kind, amount]) => `${amount} ${kind}`)
        .join(", ");
      toast(summary ? t("Code redeemed: {0}.", summary) : t("Code redeemed."), "success");
      setRedeem("");
      await load();
    } catch (redeemError) {
      if (redeemError instanceof ApiError) {
        if (redeemError.code === "CODE_ALREADY_USED" || redeemError.status === 409) {
          setError(t("This account has already used an invite code. Each account can use one."));
        } else {
          setError(redeemError.message);
        }
      } else {
        setError(t("The code could not be redeemed."));
      }
    } finally {
      setRedeeming(false);
    }
  }

  async function refreshStatus() {
    setRefreshing(true);
    try {
      await Promise.all([load(), refreshAccount()]);
      toast(t("Account refreshed."), "success");
    } finally {
      setRefreshing(false);
    }
  }

  async function confirmDelete() {
    const confirmation = deleteConfirm.trim();
    if (confirmation.toUpperCase() !== "DELETE" && confirmation !== "删除") {
      setDeleteError(t("Type DELETE (or 删除) to confirm."));
      return;
    }
    setDeleting(true);
    setDeleteError("");
    try {
      await deleteAccount();
      clearAuth();
      toast(t("Your account has been scheduled for deletion."), "success");
      router.push("/");
    } catch (deleteFailure) {
      setDeleteError(
        deleteFailure instanceof ApiError ? deleteFailure.message : t("The account could not be deleted."),
      );
    } finally {
      setDeleting(false);
    }
  }

  if (!account) return null;

  const align = promo?.credits?.align ?? 0;
  const direction = promo?.credits?.direction ?? 0;
  const coach = promo?.credits?.coach ?? 0;
  const reviewRemaining = typeof home?.review_remaining === "number" ? home.review_remaining : null;

  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Account")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
            {t("Your account.")}
          </h1>
          <p className="mt-2 text-sm leading-6 text-ink-mid">
            {t("Credits, invite code, review track, and account controls.")}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" onClick={() => void refreshStatus()} loading={refreshing}>
            {t("Refresh")}
          </Button>
          <ButtonLink href="/app" variant="primary" iconRight={<ArrowRight size={15} />}>
            {t("Workspace")}
          </ButtonLink>
        </div>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-warning/20 bg-warning-soft px-4 py-3 text-sm text-warning">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      <div className="grid gap-4 md:grid-cols-[1.1fr_0.9fr]">
        <div className="card-surface p-5 sm:p-6">
          <div className="flex items-center gap-3">
            <span className="flex h-12 w-12 items-center justify-center rounded-full bg-ink font-serif text-lg font-semibold text-paper">
              {(account.username || account.email || "?").slice(0, 1).toUpperCase()}
            </span>
            <div className="min-w-0">
              <p className="truncate text-lg font-semibold text-ink">
                {account.username || account.display_name || t("NoteToOffer member")}
              </p>
              <p className="truncate text-sm text-ink-mid">{account.email}</p>
            </div>
          </div>

          <dl className="mt-5 grid gap-3 border-t border-line pt-4 text-xs sm:grid-cols-2">
            <div>
              <dt className="text-ink-low">{t("Email verification")}</dt>
              <dd className="mt-0.5 flex items-center gap-1.5 font-medium text-ink">
                {account.is_device ? (
                  <>
                    <Info size={13} className="text-ink-low" /> {t("Device account")}
                  </>
                ) : account.email_verified ? (
                  <>
                    <CheckCircle size={13} className="text-success" /> {t("Verified")}
                  </>
                ) : (
                  <>
                    <AlertTriangle size={13} className="text-warning" /> {t("Not verified")}
                  </>
                )}
              </dd>
            </div>
            <div>
              <dt className="text-ink-low">{t("Member since")}</dt>
              <dd className="mt-0.5 font-medium text-ink">{formatDate(account.created_at)}</dd>
            </div>
            <div>
              <dt className="text-ink-low">{t("Account type")}</dt>
              <dd className="mt-0.5 font-medium text-ink">
                {account.is_device ? t("Device account") : t("Email account")}
              </dd>
            </div>
            <div>
              <dt className="text-ink-low">{t("Account ID")}</dt>
              <dd className="mt-0.5 truncate font-mono text-[10px] text-ink-mid">{account.id}</dd>
            </div>
          </dl>

          {!account.is_device && !account.email_verified ? (
            <div className="mt-4 rounded-tile border border-warning/20 bg-warning-soft px-3 py-2.5 text-xs leading-5 text-warning">
              {t(
                "The API does not report this account as verified. Reviews and exports may be blocked. If you completed verification, refresh once; if it persists, contact support.",
              )}
            </div>
          ) : null}

          <div className="mt-4 flex flex-wrap gap-2">
            <a href="mailto:support@notetooffer.com" className="btn-secondary min-h-9 px-3.5 py-1.5 text-xs">
              <Mail size={14} /> {t("Email support")}
            </a>
            <button
              type="button"
              onClick={async () => {
                await signOut();
                router.push("/");
              }}
              className="btn-ghost min-h-9 px-3.5 py-1.5 text-xs"
            >
              {t("Sign out")}
            </button>
          </div>
        </div>

        <div className="card-surface p-5 sm:p-6">
          <p className="flex items-center gap-2 text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">
            <Sparkles size={14} className="text-accent" />
            {t("Credits")}
          </p>
          {loading ? (
            <div className="mt-4 grid grid-cols-3 gap-2">
              <Skeleton className="h-16" />
              <Skeleton className="h-16" />
              <Skeleton className="h-16" />
            </div>
          ) : (
            <>
              <div className="mt-3 grid grid-cols-3 gap-2">
                {[
                  ["Align", align],
                  ["Direction", direction],
                  ["Coach", coach],
                ].map(([label, value]) => (
                  <div key={label as string} className="rounded-tile border border-line bg-paper p-3 text-center">
                    <p className="font-serif text-2xl font-semibold text-ink">{value as number}</p>
                    <p className="mt-0.5 text-[10px] font-medium uppercase tracking-wide text-ink-low">
                      {t(label as string)}
                    </p>
                  </div>
                ))}
              </div>
              <div className="mt-3 flex items-center justify-between rounded-tile bg-paper px-3 py-2 text-xs">
                <span className="text-ink-low">{t("Full reviews remaining")}</span>
                <span className="font-semibold text-ink">
                  {reviewRemaining === null ? "—" : reviewRemaining}
                </span>
              </div>
              {align === 0 ? (
                <div className="mt-3 flex items-start gap-2 rounded-tile border border-info/20 bg-info-soft px-3 py-2.5 text-[11px] leading-5 text-info">
                  <Info size={13} className="mt-0.5 shrink-0" />
                  <p>
                    {t(
                      "No quick-alignment credit yet. The signup grant is enabled by the backend; an invite code can add credits now.",
                    )}
                  </p>
                </div>
              ) : null}
            </>
          )}

          <div className="mt-4 border-t border-line pt-4">
            <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
              {t("Invite code")}
            </p>
            <div className="mt-1.5 flex items-center gap-2">
              <code className="flex-1 rounded-tile border border-line bg-paper px-3 py-2 font-mono text-sm font-semibold tracking-wider text-ink">
                {promo?.invite_code || "—"}
              </code>
              <Button variant="secondary" size="sm" onClick={() => void copyInvite()} disabled={!promo?.invite_code}>
                <Copy size={14} /> {t("Copy")}
              </Button>
            </div>
            <p className="mt-1.5 text-[10px] leading-4 text-ink-low">
              {t("A friend gets credits when they use your code. One code per account.")}
            </p>
          </div>
        </div>
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <div className="card-surface p-5 sm:p-6">
          <h2 className="text-sm font-semibold text-ink">{t("Redeem an invite code")}</h2>
          <p className="mt-1 text-xs leading-5 text-ink-low">
            {t(
              "Invite codes can add align, direction, and coach credits. Each account can redeem one code.",
            )}
          </p>
          <form onSubmit={submitRedeem} className="mt-3 flex gap-2">
            <Input
              value={redeem}
              onChange={(event) => setRedeem(event.target.value.toUpperCase())}
              placeholder="ABC123"
              aria-label={t("Invite code")}
              className="font-mono uppercase"
              maxLength={24}
            />
            <Button type="submit" loading={redeeming} disabled={!redeem.trim()}>
              {t("Redeem")}
            </Button>
          </form>
          {promo && (promo.codes_used > 0 || promo.pending_claims > 0) ? (
            <p className="mt-2 text-[11px] text-ink-low">
              {t("Codes used: {0} · Pending claims: {1}", promo.codes_used, promo.pending_claims)}
            </p>
          ) : null}
          {promo?.grants?.length ? (
            <div className="mt-3 border-t border-line pt-3">
              <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                {t("Recent grants")}
              </p>
              <ul className="mt-1.5 space-y-1">
                {promo.grants.slice(0, 5).map((grant, index) => (
                  <li key={`${grant.type}-${grant.created_at}-${index}`} className="flex justify-between gap-2 text-[11px]">
                    <span className="text-ink-mid">
                      +{grant.amount} {grant.type}
                    </span>
                    <span className="text-ink-faint">
                      {grant.source} · {formatDate(grant.created_at)}
                    </span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>

        <div className="card-surface p-5 sm:p-6">
          <h2 className="text-sm font-semibold text-ink">{t("Review track")}</h2>
          <p className="mt-1 text-xs leading-5 text-ink-low">
            {t(
              "Professional reviews are fully available on Web v1. Student and 0–2 year tracks use a separate service and are coming next.",
            )}
          </p>
          <div className="mt-3 space-y-2">
            {[
              ["Student / new grad", "Coming to Web v1.1"],
              ["0–2 years", "Coming to Web v1.1"],
              ["Professional (2+ years)", "Active"],
            ].map(([label, statusText], index) => (
              <div
                key={label}
                className={cn(
                  "flex items-center justify-between rounded-tile border px-3 py-2 text-xs",
                  index === 2 ? "border-success/20 bg-success-soft" : "border-line bg-paper opacity-70",
                )}
              >
                <span className="font-medium text-ink">{t(label)}</span>
                <span className={index === 2 ? "font-semibold text-success" : "text-ink-low"}>
                  {t(statusText)}
                </span>
              </div>
            ))}
          </div>
          <div className="mt-3 rounded-tile border border-warning/20 bg-warning-soft px-3 py-2.5 text-[11px] leading-5 text-warning">
            {t(
              "This choice decides which review standard is used. Choosing wrong makes the whole review inaccurate.",
            )}
          </div>
        </div>
      </div>

      <div className="card-surface p-5 sm:p-6">
        <h2 className="text-sm font-semibold text-ink">{t("Language")}</h2>
        <p className="mt-1 max-w-2xl text-xs leading-5 text-ink-low">
          {t("Interface language only. Resume reports and final resumes follow the resume language you choose in the review flow. More languages coming.")}
        </p>
        <div className="mt-3">
          <LanguageSwitcher />
        </div>
      </div>

      <div className="card-surface p-5 sm:p-6">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
              <Lock size={15} className="text-accent" />
              {t("Standard membership")}
            </h2>
            <p className="mt-1 max-w-xl text-xs leading-5 text-ink-low">
              {t(
                "PDF and DOCX downloads, plus the full export pipeline, are part of Standard. Web checkout will use Creem (Merchant of Record) and is not live yet; invite codes can include access while payments are invite-only.",
              )}
            </p>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <ButtonLink href="/promo" variant="secondary">
              {t("Promo center")}
            </ButtonLink>
            <ButtonLink
              href="mailto:support@notetooffer.com?subject=Web%20membership%20waitlist"
              variant="secondary"
            >
              {t("Join the waitlist")}
            </ButtonLink>
          </div>
        </div>
      </div>

      <div className="card-surface border-danger/20 p-5 sm:p-6">
        <h2 className="flex items-center gap-2 text-sm font-semibold text-danger">
          <Trash size={15} />
          {t("Delete account")}
        </h2>
        <p className="mt-1 max-w-2xl text-xs leading-5 text-ink-low">
          {t(
            "This soft-deletes your account, anonymizes personal details, and clears business data after a 30-day grace period. Reviews and exports become inaccessible immediately.",
          )}
        </p>
        <Button
          variant="danger"
          size="sm"
          className="mt-3"
          onClick={() => {
            setDeleteOpen(true);
            setDeleteConfirm("");
            setDeleteError("");
          }}
        >
          {t("Delete my account")}
        </Button>
      </div>

      <p className="text-center text-[11px] leading-5 text-ink-low">
        {t("Need help?")}{" "}
        <a href="mailto:support@notetooffer.com" className="font-medium text-accent hover:underline">
          support@notetooffer.com
        </a>{" "}
        ·{" "}
        <Link href="https://www.notetooffer.com/privacy.html" className="underline underline-offset-2 hover:text-accent">
          {t("Privacy")}
        </Link>{" "}
        ·{" "}
        <Link href="https://www.notetooffer.com/terms.html" className="underline underline-offset-2 hover:text-accent">
          {t("Terms")}
        </Link>
      </p>

      <Modal
        open={deleteOpen}
        onClose={() => setDeleteOpen(false)}
        title={t("Delete this account?")}
        description={t(
          "This is irreversible after the 30-day grace period. Type DELETE to confirm.",
        )}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleteOpen(false)}>
              {t("Cancel")}
            </Button>
            <Button
              variant="danger"
              onClick={() => void confirmDelete()}
              loading={deleting}
              disabled={
                deleteConfirm.trim().toUpperCase() !== "DELETE" && deleteConfirm.trim() !== "删除"
              }
            >
              {t("Delete account")}
            </Button>
          </>
        }
      >
        <Field label={t("Type DELETE (or 删除) to confirm")} htmlFor="delete-confirm" error={deleteError}>
          <Input
            id="delete-confirm"
            value={deleteConfirm}
            onChange={(event) => setDeleteConfirm(event.target.value)}
            placeholder={t("DELETE or 删除")}
            autoComplete="off"
          />
        </Field>
        <p className="mt-3 rounded-tile border border-danger/20 bg-danger-soft px-3 py-2.5 text-xs leading-5 text-danger">
          {t(
            "Your reviews, snapshots, and exports will no longer be accessible. Contact support if you need a copy before deleting.",
          )}
        </p>
      </Modal>
    </div>
  );
}
