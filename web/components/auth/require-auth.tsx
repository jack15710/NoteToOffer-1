"use client";

import { useEffect, type ReactNode } from "react";
import { usePathname, useRouter } from "next/navigation";
import { useAuth } from "./auth-provider";
import { useI18n } from "@/components/i18n/i18n-provider";
import { Spinner } from "@/components/ui/spinner";

export function RequireAuth({ children }: { children: ReactNode }) {
  const { account, loading } = useAuth();
  const { t } = useI18n();
  const router = useRouter();
  const pathname = usePathname();

  useEffect(() => {
    if (loading || account) return;
    const next = `${pathname}${typeof window !== "undefined" ? window.location.search : ""}`;
    router.replace(`/login?next=${encodeURIComponent(next)}`);
  }, [account, loading, pathname, router]);

  if (loading || !account) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center" role="status" aria-live="polite">
        <div className="flex items-center gap-3 text-sm text-ink-mid">
          <Spinner />
          {t("Loading your workspace…")}
        </div>
      </div>
    );
  }

  return <>{children}</>;
}
