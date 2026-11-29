import type { Metadata } from "next";
import { AppShell } from "@/components/app-shell";
import { RequireAuth } from "@/components/auth/require-auth";
import { AppProviders } from "@/components/app-providers";
import { AccountView } from "@/components/account/account-view";

export const metadata: Metadata = {
  title: "Account",
  robots: { index: false, follow: false },
};

export default function AccountPage() {
  return (
    <AppProviders>
      <RequireAuth>
      <AppShell>
        <AccountView />
      </AppShell>
      </RequireAuth>
    </AppProviders>
  );
}
