"use client";

import { useI18n } from "@/components/i18n/i18n-provider";
import { Spinner } from "@/components/ui/spinner";

export function AuthLoading({ label }: { label: string }) {
  const { t } = useI18n();

  return (
    <div className="flex items-center gap-2 py-8 text-sm text-ink-mid">
      <Spinner size={16} /> {t(label)}
    </div>
  );
}
