import type { Metadata } from "next";
import { PricingPage } from "@/components/marketing/pricing-page";

export const metadata: Metadata = {
  title: "Pricing",
  description:
    "Free anonymous resume check and review credits. Standard membership adds PDF/DOCX downloads and the full export pipeline. Web checkout is rolling out.",
  alternates: { canonical: "/pricing" },
};

export default function PricingRoute() {
  return <PricingPage />;
}
