import { Check, Lock, Sparkles, Target, Undo } from "@/components/icons";

const suggestions = [
  {
    status: "Ready",
    tone: "bg-success-soft text-success",
    title: "Lead with the outcome",
    body: "Replace “Responsible for payments” with the verified scale and result.",
  },
  {
    status: "Confirm",
    tone: "bg-warning-soft text-warning",
    title: "Add a missing metric",
    body: "“Reduced reconciliation time by [CONFIRM: %]” needs your input before export.",
  },
  {
    status: "Ready",
    tone: "bg-success-soft text-success",
    title: "Mirror JD terminology",
    body: "“A/B testing” already appears in your evidence — surface it in the bullet.",
  },
];

export function EditorMock() {
  return (
    <div className="card-surface overflow-hidden rounded-hero">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
        <div className="flex items-center gap-2 text-xs font-semibold text-ink">
          <Sparkles size={14} className="text-accent" />
          Review editor
          <span className="rounded-full bg-paper-sunk px-2 py-0.5 text-[10px] font-medium text-ink-low">
            Senior Software Engineer
          </span>
        </div>
        <div className="flex items-center gap-2">
          <span className="chip">
            <Target size={12} className="text-accent" />
            62 → 74
          </span>
          <span className="chip">
            <Lock size={12} />
            Export locked
          </span>
        </div>
      </div>

      <div className="grid min-h-[360px] grid-cols-1 divide-y divide-line md:grid-cols-[1.05fr_1.35fr_0.9fr] md:divide-x md:divide-y-0">
        <div className="p-3.5">
          <div className="flex items-center justify-between">
            <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
              Suggestions
            </p>
            <span className="text-[10px] font-medium text-accent">3 ready · 1 confirm</span>
          </div>
          <div className="mt-3 space-y-2">
            {suggestions.map((item) => (
              <div key={item.title} className="rounded-tile border border-line bg-paper p-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className={`rounded-full px-2 py-0.5 text-[9px] font-semibold uppercase tracking-wide ${item.tone}`}>
                    {item.status}
                  </span>
                  <span className="text-[9px] text-ink-faint">P1</span>
                </div>
                <p className="mt-1.5 text-[11px] font-semibold text-ink">{item.title}</p>
                <p className="mt-0.5 text-[10px] leading-4 text-ink-mid">{item.body}</p>
              </div>
            ))}
          </div>
        </div>

        <div className="bg-white p-4">
          <div className="flex items-center justify-between border-b border-line pb-2">
            <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
              Resume blocks
            </p>
            <span className="flex items-center gap-1 text-[9px] text-ink-faint">
              <Undo size={10} /> Undo available
            </span>
          </div>
          <div className="mt-3 space-y-2.5 text-[10px] leading-5 text-ink-mid">
            <p className="text-[11px] font-bold uppercase tracking-wide text-ink">Alex Chen</p>
            <p className="border-l-2 border-accent pl-2">
              <span className="block text-[9px] font-semibold uppercase tracking-wide text-accent">
                Summary
              </span>
              Software engineer who builds reliable payment systems and partners with product to
              ship measurable outcomes.
            </p>
            <p className="text-[10px] font-bold uppercase tracking-wide text-ink">Experience</p>
            <p>
              <span className="font-semibold text-ink">Acme Corp</span> · 2021–2024
            </p>
            <div className="space-y-1.5">
              <p className="rounded bg-success-soft/60 px-1.5 py-0.5">
                Built payment reconciliation processing 50K transactions/day; cut failures from 2%
                to 0.5%.
              </p>
              <p className="rounded bg-warning-soft/70 px-1.5 py-0.5">
                Reduced close time by <span className="rounded bg-warning/15 px-1 font-semibold text-warning">[CONFIRM: %]</span>{" "}
                by automating checks.
              </p>
              <p>Partnered with product and design on three launches.</p>
            </div>
            <p className="text-[10px] font-bold uppercase tracking-wide text-ink">Skills</p>
            <p>Python · SQL · React · AWS · A/B testing</p>
          </div>
        </div>

        <div className="p-3.5">
          <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
            Score & gaps
          </p>
          <div className="mt-3 rounded-tile border border-line bg-paper p-3">
            <div className="flex items-end justify-between">
              <div>
                <p className="text-[10px] text-ink-low">Original</p>
                <p className="font-serif text-2xl font-semibold text-ink">62</p>
              </div>
              <div className="text-right">
                <p className="text-[10px] text-ink-low">Projected</p>
                <p className="font-serif text-2xl font-semibold text-success">74</p>
              </div>
            </div>
            <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-paper-deep">
              <div className="h-full w-[62%] rounded-full bg-accent" />
            </div>
          </div>
          <div className="mt-3">
            <div className="flex items-center justify-between text-[10px]">
              <span className="font-semibold text-ink">Keyword coverage</span>
              <span className="font-semibold text-accent">38%</span>
            </div>
            <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-paper-deep">
              <div className="h-full w-[38%] rounded-full bg-accent" />
            </div>
            <ul className="mt-2.5 space-y-1.5 text-[10px]">
              {["A/B testing", "SQL", "roadmap"].map((term) => (
                <li key={term} className="flex items-center gap-1.5 text-ink-mid">
                  <span className="flex h-3.5 w-3.5 items-center justify-center rounded border border-line-strong bg-white">
                    <Check size={9} className="text-transparent" />
                  </span>
                  {term}
                </li>
              ))}
            </ul>
          </div>
          <div className="mt-3 rounded-tile border border-warning/20 bg-warning-soft p-2.5">
            <p className="text-[9px] font-semibold text-warning">1 placeholder blocks export</p>
            <p className="mt-0.5 text-[9px] leading-4 text-warning/90">
              Fill [CONFIRM: %] to unlock preview.
            </p>
          </div>
        </div>
      </div>
    </div>
  );
}
