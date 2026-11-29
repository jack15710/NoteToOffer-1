"use client";

import { useEffect, type ReactNode } from "react";
import { usePathname, useRouter } from "next/navigation";
import { useAuth } from "./auth-provider";
import { useI18n } from "@/components/i18n/i18n-provider";
import { PageSkeleton } from "@/components/ui/skeleton";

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
      <div className="mx-auto w-full max-w-page px-5 py-8 sm:px-8" role="status" aria-live="polite">
        <PageSkeleton />
      </div>
    );
  }

  return <>{children}</>;
}
