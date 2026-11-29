"use client";

import { MarketingShell } from "@/components/site-footer";
import { ButtonLink } from "@/components/ui/button";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Check, Lock, Sparkles, ArrowRight, Info, Download, Layers, Target } from "@/components/icons";

const free = [
  "Anonymous rule-based resume check",
  "Parseability, structure, and keyword coverage",
  "Full review quota (subject to account limits)",
  "Three-pane editor with local edits",
  "Watermarked preview",
];

const standard = [
  "Everything in Free",
  "PDF download via the export pipeline",
  "DOCX download via the export pipeline",
  "No watermark on downloads",
  "Priority access as Web features ship",
];

const features = [
  { icon: Sparkles, title: "Free check", body: "Rule-based, anonymous, and no model call." },
  { icon: Target, title: "Full review", body: "Five-seat panel, evidence findings, keyword plan." },
  { icon: Layers, title: "Editor", body: "Apply, undo, and edit blocks. Local edits survive refresh." },
  { icon: Download, title: "Export", body: "Watermarked preview free; PDF/DOCX with Standard." },
];

export function PricingPage() {
  const { t } = useI18n();

  return (
    <MarketingShell>
      <section className="border-b border-line bg-[radial-gradient(760px_380px_at_50%_0%,rgba(232,93,42,0.10),transparent_65%)]">
        <div className="container-page py-14 text-center sm:py-20">
          <p className="eyebrow justify-center">{t("Pricing")}</p>
          <h1 className="display mx-auto mt-3 max-w-3xl text-balance text-4xl font-semibold leading-tight text-ink sm:text-5xl">
            {t("Start free. Pay only when you need the final file.")}
          </h1>
          <p className="mx-auto mt-4 max-w-2xl text-[15px] leading-7 text-ink-mid">
            {t(
              "The check, the review, and the editor are usable without a card. Web checkout is rolling out; until it opens, invite codes can include Standard access.",
            )}
          </p>
        </div>
      </section>

      <section className="py-12 sm:py-16">
        <div className="container-page grid gap-5 lg:grid-cols-2">
          <div className="card-surface p-6 sm:p-8">
            <div className="flex items-center justify-between gap-3">
              <h2 className="display text-2xl font-semibold text-ink">{t("Free")}</h2>
              <span className="chip">{t("No card")}</span>
            </div>
            <p className="mt-2 text-sm leading-6 text-ink-mid">
              {t("For checking the blockers and running a review. Previews carry a watermark.")}
            </p>
            <p className="mt-5 font-serif text-3xl font-semibold text-ink">
              $0<span className="ml-1 font-sans text-xs font-normal text-ink-low">{t("to start")}</span>
            </p>
            <ul className="mt-5 space-y-2.5">
              {free.map((item) => (
                <li key={item} className="flex items-start gap-2.5 text-sm text-ink-mid">
                  <Check size={15} className="mt-0.5 shrink-0 text-success" />
                  {t(item)}
                </li>
              ))}
            </ul>
            <ButtonLink href="/ats-resume-checker" variant="primary" fullWidth className="mt-6" iconRight={<ArrowRight size={16} />}>
              {t("Run the free check")}
            </ButtonLink>
          </div>

          <div className="relative overflow-hidden rounded-card border border-accent/20 bg-ink p-6 text-paper shadow-lift sm:p-8">
            <div className="absolute right-0 top-0 h-40 w-40 rounded-full bg-accent/20 blur-3xl" aria-hidden="true" />
            <div className="flex items-center justify-between gap-3">
              <h2 className="display text-2xl font-semibold">{t("Standard")}</h2>
              <span className="rounded-full bg-accent/15 px-2.5 py-1 text-[10px] font-semibold uppercase tracking-[0.12em] text-accent-fill">
                {t("Coming to Web")}
              </span>
            </div>
            <p className="mt-2 text-sm leading-6 text-paper/70">
              {t(
                "For the final file: the same server-rendered PDF/DOCX export pipeline as the app, without the watermark. Checkout will use Creem (Merchant of Record); it is not live yet.",
              )}
            </p>
            <p className="mt-5 font-serif text-3xl font-semibold">
              {t("Web pricing")}
              <span className="ml-1 font-sans text-xs font-normal text-paper/70">{t("at launch")}</span>
            </p>
            <ul className="mt-5 space-y-2.5">
              {standard.map((item) => (
                <li key={item} className="flex items-start gap-2.5 text-sm text-paper/80">
                  <Check size={15} className="mt-0.5 shrink-0 text-accent-fill" />
                  {t(item)}
                </li>
              ))}
            </ul>
            <ButtonLink
              href="mailto:support@notetooffer.com?subject=Web%20Standard%20waitlist"
              variant="secondary"
              fullWidth
              className="mt-6 border-white/20 bg-white/10 text-white hover:bg-white/15"
              iconRight={<ArrowRight size={16} />}
            >
              {t("Join the waitlist")}
            </ButtonLink>
            <p className="mt-2 text-center text-[11px] text-paper/60">
              {t("No card details are collected on this page. Creem checkout coming soon.")}
            </p>
          </div>
        </div>
      </section>

      <section className="border-t border-line bg-paper-card/50 py-14 sm:py-20">
        <div className="container-page grid gap-8 lg:grid-cols-[0.8fr_1.2fr]">
          <div>
            <p className="eyebrow">{t("What you get")}</p>
            <h2 className="display mt-3 text-3xl font-semibold leading-tight text-ink">
              {t("Credits, not a subscription trap.")}
            </h2>
            <p className="mt-4 text-sm leading-7 text-ink-mid">
              {t(
                "A full review uses the review quota. Quick alignment uses an align credit. If a review fails, the server refunds the credit. PDF/DOCX downloads are the paid export feature.",
              )}
            </p>
            <div className="mt-5 rounded-card border border-line bg-white p-4">
              <p className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Lock size={15} className="text-accent" />
                {t("Why downloads are paid")}
              </p>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t(
                  "The export renders your final resume with the same templates the app uses. It is a separate artifact from the review, so it is not included in the free check.",
                )}
              </p>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            {features.map((feature) => {
              const IconComponent = feature.icon;
              return (
                <div key={feature.title} className="card-surface p-5">
                  <span className="flex h-9 w-9 items-center justify-center rounded-tile bg-accent-soft text-accent">
                    <IconComponent size={17} />
                  </span>
                  <h3 className="mt-3 text-sm font-semibold text-ink">{t(feature.title)}</h3>
                  <p className="mt-1 text-xs leading-5 text-ink-mid">{t(feature.body)}</p>
                </div>
              );
            })}
          </div>
        </div>
      </section>

      <section className="py-14 sm:py-20">
        <div className="container-page mx-auto max-w-3xl">
          <div className="rounded-card border border-line bg-white p-6 sm:p-8">
            <p className="flex items-center gap-2 text-sm font-semibold text-ink">
              <Info size={15} className="text-accent" />
              {t("Questions about billing")}
            </p>
            <div className="mt-4 space-y-4 text-sm leading-6 text-ink-mid">
              <div>
                <p className="font-semibold text-ink">{t("Is my card charged today?")}</p>
                <p>{t("No. Web checkout is not live. Nothing on this page collects a card.")}</p>
              </div>
              <div>
                <p className="font-semibold text-ink">{t("I have an invite code. Does it include Standard?")}</p>
                <p>
                  {t("Invite grants are configured server-side. Redeem the code on your")}{" "}
                  <ButtonLink href="/account" variant="ghost" className="inline-flex min-h-0 px-0 py-0 text-accent">
                    {t("Account page")}
                  </ButtonLink>{" "}
                  {t("and check the credits and membership shown there. Community posts can be submitted in the")}{" "}
                  <ButtonLink href="/promo" variant="ghost" className="inline-flex min-h-0 px-0 py-0 text-accent">
                    {t("Promo center")}
                  </ButtonLink>
                  {t(".")}
                </p>
              </div>
              <div>
                <p className="font-semibold text-ink">{t("Can I get a refund for a failed review?")}</p>
                <p>
                  {t(
                    "Failed reviews are refunded automatically by the server. If a credit does not reappear, email support with the review ID.",
                  )}
                </p>
              </div>
            </div>
          </div>
        </div>
      </section>
    </MarketingShell>
  );
}
