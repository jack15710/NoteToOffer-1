"use client";

import { useI18n } from "@/components/i18n/i18n-provider";

export function LoadingLabel({ label }: { label: string }) {
  const { t } = useI18n();
  return <>{t(label)}</>;
}
