"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input, Select } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import { ApiError, fetchPromoMe, submitPromoClaim } from "@/lib/api";
import type { PromoMe } from "@/lib/types";
import { compressImageFile, MAX_PROMO_IMAGES, MAX_PROMO_TOTAL_BYTES } from "@/lib/image";
import { formatFileSize } from "@/lib/extract";
import { formatDate } from "@/lib/format";
import {
  AlertTriangle,
  CheckCircle,
  Copy,
  FileText,
  Image as ImageIcon,
  Info,
  Lock,
  Sparkles,
  Target,
  X,
} from "@/components/icons";

const PLATFORMS = [
  { value: "reddit", label: "Reddit" },
  { value: "tiktok", label: "TikTok" },
  { value: "x", label: "X / Twitter" },
  { value: "xiaohongshu", label: "Xiaohongshu" },
  { value: "other", label: "Other" },
];

interface StagedImage {
  original: File;
  file: File;
  url: string;
}

export function PromoView() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [promo, setPromo] = useState<PromoMe | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [platform, setPlatform] = useState("reddit");
  const [note, setNote] = useState("");
  const [images, setImages] = useState<StagedImage[]>([]);
  const [compressing, setCompressing] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [claim, setClaim] = useState<{ id?: string; status?: string } | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  async function load() {
    setLoading(true);
    try {
      setPromo(await fetchPromoMe());
      setError("");
    } catch (loadError) {
      setError(
        loadError instanceof ApiError
          ? loadError.status === 404
            ? t("The promo API is not available on this deployment yet.")
            : loadError.message
          : t("Promo credits could not be loaded."),
      );
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    return () => {
      setImages((current) => {
        current.forEach((image) => URL.revokeObjectURL(image.url));
        return [];
      });
    };
  }, []);

  async function handleFiles(fileList: FileList | null) {
    if (!fileList?.length) return;
    const remaining = MAX_PROMO_IMAGES - images.length;
    if (remaining <= 0) {
      toast(t("Attach up to {0} screenshots.", MAX_PROMO_IMAGES), "error");
      return;
    }
    setCompressing(true);
    try {
      const originals = [
        ...images.map((image) => image.original),
        ...Array.from(fileList).slice(0, remaining),
      ];
      const perImageBudget = Math.max(1800, Math.floor(MAX_PROMO_TOTAL_BYTES / originals.length));
      const staged: StagedImage[] = [];
      for (const original of originals) {
        try {
          const compressed = await compressImageFile(original, { maxBytes: perImageBudget });
          staged.push({ original, file: compressed, url: URL.createObjectURL(compressed) });
        } catch (compressError) {
          toast(
            compressError instanceof Error ? compressError.message : t("One image could not be processed."),
            "error",
          );
        }
      }
      if (staged.length === originals.length) {
        images.forEach((image) => URL.revokeObjectURL(image.url));
        setImages(staged.slice(0, MAX_PROMO_IMAGES));
      } else {
        staged.forEach((image) => URL.revokeObjectURL(image.url));
      }
    } finally {
      setCompressing(false);
    }
  }

  function removeImage(index: number) {
    setImages((current) => {
      const next = [...current];
      const [removed] = next.splice(index, 1);
      if (removed) URL.revokeObjectURL(removed.url);
      return next;
    });
  }

  async function submit() {
    if (!images.length) {
      setError(t("Attach at least one screenshot of the public post."));
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      const result = await submitPromoClaim({
        images: images.map((image) => image.file),
        platform,
        note: note.trim(),
      });
      setClaim({ id: result.claim_id, status: result.status });
      setImages((current) => {
        current.forEach((image) => URL.revokeObjectURL(image.url));
        return [];
      });
      setNote("");
      await load();
      toast(t("Claim submitted for human review."), "success");
    } catch (submitError) {
      setError(
        submitError instanceof ApiError
          ? submitError.status === 404
            ? t("The promo claim API is not available on this deployment yet.")
            : submitError.message
          : t("The claim could not be submitted."),
      );
    } finally {
      setSubmitting(false);
    }
  }

  async function copyInvite() {
    if (!promo?.invite_code) return;
    try {
      await navigator.clipboard.writeText(promo.invite_code);
      toast(t("Invite code copied."), "success");
    } catch {
      toast(t("Your invite code is {0}", promo.invite_code), "info");
    }
  }

  return (
    <div className="mx-auto max-w-5xl space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Promo center")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
            {t("Share the tool. Earn credits.")}
          </h1>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            {t(
              "Invite a friend or post a real, public walkthrough. Screenshot claims are reviewed by a human; credits are granted after approval, not instantly.",
            )}
          </p>
        </div>
        <ButtonLink href="/account" variant="secondary">
          {t("Account & redemption")}
        </ButtonLink>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      <div className="grid gap-4 lg:grid-cols-[1.1fr_0.9fr]">
        <div className="card-surface p-5 sm:p-6">
          <div className="flex items-start justify-between gap-3">
            <div>
              <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Sparkles size={15} className="text-accent" /> {t("Your invite code")}
              </h2>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t("A friend redeems your code once. Both sides receive the configured invite credits.")}
              </p>
            </div>
            <span className="chip whitespace-nowrap">{t("{0} used", promo?.codes_used ?? 0)}</span>
          </div>
          <div className="mt-4 flex items-center gap-2">
            <code className="flex-1 rounded-tile border border-line bg-paper px-3 py-2.5 font-mono text-base font-semibold tracking-wider text-ink">
              {loading ? "…" : promo?.invite_code || "—"}
            </code>
            <Button variant="secondary" onClick={() => void copyInvite()} disabled={!promo?.invite_code}>
              <Copy size={14} /> {t("Copy")}
            </Button>
          </div>
          <div className="mt-4 grid grid-cols-3 gap-2">
            {[
              ["Align", promo?.credits?.align ?? 0],
              ["Direction", promo?.credits?.direction ?? 0],
              ["Coach", promo?.credits?.coach ?? 0],
            ].map(([label, value]) => (
              <div key={label as string} className="rounded-tile border border-line bg-paper p-3 text-center">
                <p className="font-serif text-2xl font-semibold text-ink">{value as number}</p>
                <p className="mt-0.5 text-[10px] font-medium uppercase tracking-wide text-ink-low">{t(label as string)}</p>
              </div>
            ))}
          </div>
          <p className="mt-3 text-[11px] text-ink-low">
            {t("Pending claims: {0}", promo?.pending_claims ?? 0)}
          </p>
        </div>

        <div className="card-surface p-5 sm:p-6">
          <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
            <FileText size={15} className="text-accent" /> {t("How to claim")}
          </h2>
          <ol className="mt-3 space-y-2 text-xs leading-5 text-ink-mid">
            {[
              "Post a public, honest walkthrough of the free ATS check or a review.",
              "Screenshot the post and attach 1–6 images here.",
              "Add the platform and a note so a human can verify it.",
              "We review and grant the configured credits after approval.",
            ].map((step, index) => (
              <li key={step} className="flex gap-2">
                <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-paper-sunk text-[10px] font-semibold text-ink-low">
                  {index + 1}
                </span>
                {t(step)}
              </li>
            ))}
          </ol>
          <p className="mt-3 flex items-start gap-1.5 text-[11px] leading-5 text-ink-low">
            <Info size={12} className="mt-0.5 shrink-0 text-accent" />
            {t("No fake engagement, no stolen screenshots. Rejected claims grant nothing.")}
          </p>
        </div>
      </div>

      <div className="card-surface p-5 sm:p-6">
        <h2 className="text-sm font-semibold text-ink">{t("Submit a public post")}</h2>
        <p className="mt-1 text-xs leading-5 text-ink-low">
          {t(
            "Images are compressed on this device so the whole upload stays under 60 KB (JPEG, max 1600px). One screenshot gets the full budget; adding more re-compresses all. Up to {0} screenshots.",
            MAX_PROMO_IMAGES,
          )}
        </p>

        {claim ? (
          <div className="mt-3 flex items-start gap-2 rounded-tile border border-success/20 bg-success-soft px-3 py-2.5 text-xs text-success">
            <CheckCircle size={14} className="mt-0.5 shrink-0" />
            <p>
              {t(
                "Claim {0} submitted ({1}). It stays pending while a human reviews it.",
                claim.id || "",
                claim.status || t("queued"),
              )}
            </p>
          </div>
        ) : null}

        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <Field label={t("Platform")} htmlFor="promo-platform">
            <Select id="promo-platform" value={platform} onChange={(event) => setPlatform(event.target.value)}>
              {PLATFORMS.map((item) => (
                <option key={item.value} value={item.value}>
                  {t(item.label)}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={t("Post note")}
            htmlFor="promo-note"
            optional
            hint={t("Where it was posted, and anything a reviewer should know.")}
          >
            <Input
              id="promo-note"
              value={note}
              onChange={(event) => setNote(event.target.value)}
              placeholder={t("e.g. Reddit r/resumes, 2026-11-29")}
            />
          </Field>
        </div>

        <div className="mt-4">
          <p className="label">{t("Screenshots")}</p>
          <div
            role="button"
            tabIndex={0}
            onClick={() => inputRef.current?.click()}
            onKeyDown={(event) => {
              if (event.key === "Enter" || event.key === " ") inputRef.current?.click();
            }}
            className="flex cursor-pointer flex-col items-center justify-center rounded-card border-2 border-dashed border-line-strong bg-paper px-4 py-8 text-center transition hover:border-accent/50 hover:bg-accent-soft/30"
          >
            {compressing ? (
              <>
                <Spinner size={22} className="text-accent" />
                <p className="mt-2 text-sm font-semibold text-ink">{t("Compressing screenshots…")}</p>
              </>
            ) : (
              <>
                <ImageIcon size={24} className="text-accent" />
                <p className="mt-2 text-sm font-semibold text-ink">{t("Choose 1–6 screenshots")}</p>
                <p className="mt-1 text-xs text-ink-low">{t("PNG/JPEG/WebP · converted to JPEG before upload")}</p>
              </>
            )}
          </div>
          <input
            ref={inputRef}
            type="file"
            accept="image/*"
            multiple
            className="sr-only"
            onChange={(event) => {
              void handleFiles(event.target.files);
              event.target.value = "";
            }}
          />

          {images.length ? (
            <p className="mt-2 text-[11px] text-ink-low">
              {t("Total: {0} KB / 60 KB", (images.reduce((sum, image) => sum + image.file.size, 0) / 1024).toFixed(0))}
            </p>
          ) : null}
          {images.length ? (
            <div className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-3">
              {images.map((image, index) => (
                <div key={`${image.file.name}-${index}`} className="overflow-hidden rounded-tile border border-line bg-white">
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img src={image.url} alt={t("Screenshot {0}", index + 1)} className="h-28 w-full object-cover" />
                  <div className="flex items-center justify-between gap-2 px-2 py-1.5">
                    <p className="text-[10px] text-ink-low">{formatFileSize(image.file.size)}</p>
                    <button
                      type="button"
                      onClick={() => removeImage(index)}
                      className="rounded p-1 text-ink-faint hover:bg-danger-soft hover:text-danger"
                      aria-label={t("Remove screenshot {0}", index + 1)}
                    >
                      <X size={12} />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          ) : null}
        </div>

        <div className="mt-4 flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <p className="flex items-center gap-1.5 text-[11px] text-ink-low">
            <Lock size={12} /> {t("Files are sent only for review; they are not used for training.")}
          </p>
          <Button onClick={() => void submit()} loading={submitting} disabled={!images.length}>
            {t("Submit for review")}
          </Button>
        </div>
      </div>

      <div className="card-surface p-5 sm:p-6">
        <div className="flex items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-ink">{t("Recent grants")}</h2>
          <button type="button" onClick={() => void load()} className="text-xs font-medium text-accent hover:underline">
            {t("Refresh")}
          </button>
        </div>
        {loading ? (
          <div className="mt-4 flex items-center gap-2 text-sm text-ink-mid">
            <Spinner size={16} /> {t("Loading grants…")}
          </div>
        ) : promo?.grants?.length ? (
          <ul className="mt-3 divide-y divide-line">
            {promo.grants.map((grant, index) => (
              <li key={`${grant.type}-${grant.created_at}-${index}`} className="flex items-center justify-between gap-3 py-2 text-xs">
                <span className="text-ink-mid">
                  +{grant.amount} {grant.type} · {grant.source}
                </span>
                <span className="text-ink-low">{formatDate(grant.created_at)}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="mt-3 text-sm text-ink-mid">
            {t("No grants yet.")}{" "}
            <Link href="/account" className="font-semibold text-accent hover:underline">
              {t("Redeem an invite code")}
            </Link>{" "}
            {t("or submit a post above.")}
          </p>
        )}
      </div>

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Target size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          {t(
            "Credits are server-side. This page only displays the balance and submits claims; it does not calculate or promise a grant amount. The reviewer decides based on the actual post.",
          )}
        </p>
      </div>
    </div>
  );
}
