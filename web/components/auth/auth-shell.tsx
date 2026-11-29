import Link from "next/link";
import type { ReactNode } from "react";
import { Logo } from "@/components/logo";
import { CheckCircle, Shield } from "@/components/icons";

export function AuthShell({
  title,
  subtitle,
  children,
  footer,
}: {
  title: string;
  subtitle: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="min-h-screen bg-paper lg:grid lg:grid-cols-[0.9fr_1.1fr]">
      <aside className="relative overflow-hidden bg-ink px-6 py-8 text-paper sm:px-10 lg:flex lg:flex-col lg:justify-between lg:px-12 lg:py-10">
        <div className="flex items-center justify-between">
          <Logo href="/" inverted />
          <Link href="/" className="text-xs font-medium text-paper/60 hover:text-paper lg:hidden">
            Back to site
          </Link>
        </div>

        <div className="mt-12 max-w-md lg:mt-0">
          <p className="eyebrow text-accent-fill">The first six seconds</p>
          <h2 className="display mt-4 text-3xl font-semibold leading-[1.1] sm:text-4xl">
            A resume is read before it is read.
          </h2>
          <p className="mt-4 text-sm leading-7 text-paper/70">
            Screening tools and recruiters both make fast judgments. NoteToOffer shows you the
            blockers, the missing evidence, and the edits that make the strongest honest case.
          </p>
          <ul className="mt-7 space-y-3 text-sm text-paper/80">
            {[
              "Free anonymous screen — no account needed",
              "Five-seat review with evidence findings",
              "Three-pane editor with undo and keyword tracking",
              "Export gate that stops unconfirmed placeholders",
            ].map((item) => (
              <li key={item} className="flex items-start gap-2.5">
                <CheckCircle size={16} className="mt-0.5 shrink-0 text-accent-fill" />
                {item}
              </li>
            ))}
          </ul>
        </div>

        <div className="hidden items-center gap-2 text-xs text-paper/60 lg:flex">
          <Shield size={14} />
          Your resume text is only stored when you explicitly save a review.
        </div>
      </aside>

      <main id="main" className="flex min-h-screen flex-col justify-center px-5 py-10 sm:px-8 lg:px-14">
        <div className="mx-auto w-full max-w-md">
          <Link href="/" className="mb-8 hidden text-xs font-medium text-ink-low hover:text-ink lg:inline-flex">
            ← Back to notetooffer.com
          </Link>
          <h1 className="display text-3xl font-semibold leading-tight text-ink">{title}</h1>
          <p className="mt-2 text-sm leading-6 text-ink-mid">{subtitle}</p>
          <div className="mt-7">{children}</div>
          {footer ? <div className="mt-6 text-center text-sm text-ink-mid">{footer}</div> : null}
          <p className="mt-8 text-center text-[11px] leading-5 text-ink-low">
            By continuing you agree to our{" "}
            <Link href="https://www.notetooffer.com/terms.html" className="underline underline-offset-2 hover:text-accent">
              Terms
            </Link>{" "}
            and{" "}
            <Link href="https://www.notetooffer.com/privacy.html" className="underline underline-offset-2 hover:text-accent">
              Privacy Policy
            </Link>
            .
          </p>
        </div>
      </main>
    </div>
  );
}
