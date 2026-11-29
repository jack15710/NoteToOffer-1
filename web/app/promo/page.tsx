import type { Metadata } from "next";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { PromoView } from "@/components/promo/promo-view";

export const metadata: Metadata = {
  title: "Promo center",
  robots: { index: false, follow: false },
};

export default function PromoPage() {
  return (
    <AppProviders>
      <RequireAuth>
        <AppShell>
          <PromoView />
        </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
