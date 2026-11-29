"use client";

import { MarketingShell } from "@/components/site-footer";
import { ButtonLink } from "@/components/ui/button";
import { useI18n } from "@/components/i18n/i18n-provider";
import { ArrowRight, Sparkles } from "@/components/icons";

export default function NotFound() {
  const { t } = useI18n();

  return (
    <MarketingShell>
      <section className="container-page flex min-h-[60vh] flex-col items-center justify-center py-20 text-center">
        <p className="font-serif text-7xl font-semibold text-line">404</p>
        <h1 className="display mt-4 text-3xl font-semibold text-ink">{t("This page is not here.")}</h1>
        <p className="mt-3 max-w-md text-sm leading-6 text-ink-mid">
          {t(
            "The link may be old, or the page may have moved. The resume check and the workspace are still where you left them.",
          )}
        </p>
        <div className="mt-6 flex flex-col gap-2 sm:flex-row">
          <ButtonLink href="/" variant="secondary">
            {t("Back home")}
          </ButtonLink>
          <ButtonLink href="/ats-resume-checker" variant="primary" iconLeft={<Sparkles size={16} />} iconRight={<ArrowRight size={16} />}>
            {t("Check my resume free")}
          </ButtonLink>
        </div>
      </section>
    </MarketingShell>
  );
}
