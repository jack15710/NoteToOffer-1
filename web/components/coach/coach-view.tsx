"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import { ListSkeleton, PageSkeleton } from "@/components/ui/skeleton";
import {
  ApiError,
  askCoach,
  fetchPromoMe,
  fetchTimeline,
  getCapture,
  getCoachState,
  saveCoach,
} from "@/lib/api";
import type { Capture, CoachState, CoachVersion, PromoMe, TimelineEvent } from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle,
  FileText,
  Info,
  Quote,
  Sparkles,
  Undo,
} from "@/components/icons";

function list(items?: string[]): string[] {
  return Array.isArray(items) ? items.filter(Boolean) : [];
}

function latestText(version: CoachVersion | null | undefined): string {
  if (!version) return "";
  return version.edited_text || version.editable_note || "";
}

export function CoachView() {
  const { t } = useI18n();
  const searchParams = useSearchParams();
  const noteId = searchParams.get("note");
  const { toast } = useToast();
  const [captures, setCaptures] = useState<TimelineEvent[]>([]);
  const [note, setNote] = useState<Capture | null>(null);
  const [state, setState] = useState<CoachState | null>(null);
  const [promo, setPromo] = useState<PromoMe | null>(null);
  const [loading, setLoading] = useState(true);
  const [asking, setAsking] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [userUpdate, setUserUpdate] = useState("");
  const [editedText, setEditedText] = useState("");
  const [editing, setEditing] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      // Start all independent first-paint requests together instead of serial awaits.
      const [timelineResult, promoResult, threadResult] = await Promise.allSettled([
        fetchTimeline({ limit: 50, kinds: "capture" }),
        fetchPromoMe(),
        noteId
          ? Promise.all([
              getCapture(noteId),
              getCoachState(noteId).catch((coachError) => {
                if (
                  coachError instanceof ApiError &&
                  (coachError.status === 404 || coachError.code === "NOT_FOUND")
                ) {
                  return null;
                }
                throw coachError;
              }),
            ])
          : Promise.resolve(null),
      ]);

      if (timelineResult.status === "fulfilled") {
        setCaptures((timelineResult.value.events || []).filter((event) => event.kind === "capture"));
      } else {
        throw timelineResult.reason;
      }
      if (promoResult.status === "fulfilled") setPromo(promoResult.value);

      if (threadResult.status === "rejected") throw threadResult.reason;
      const thread = threadResult.value;
      if (thread) {
        const [capture, coachState] = thread;
        setNote(capture);
        setState(coachState);
        setEditedText(latestText(coachState?.latest));
      } else {
        setNote(null);
        setState(null);
      }
    } catch (loadError) {
      setError(
        loadError instanceof ApiError
          ? loadError.status === 404
            ? t("AVA coach is not enabled on this deployment yet.")
            : loadError.message
          : t("AVA could not load this thread."),
      );
    } finally {
      setLoading(false);
    }
  }, [noteId]);

  useEffect(() => {
    void load();
  }, [load]);

  async function ask() {
    if (!noteId) return;
    if (!userUpdate.trim()) {
      setError(t("Add the new fact or the sharper angle you want AVA to work from."));
      return;
    }
    setAsking(true);
    setError("");
    try {
      const next = await askCoach(noteId, { userUpdate: userUpdate.trim() });
      setState(next);
      setEditedText(latestText(next.latest));
      setUserUpdate("");
      toast(t("AVA updated the evidence card."), "success");
    } catch (askError) {
      if (askError instanceof ApiError) {
        if (askError.code === "QUOTA_EXCEEDED" || askError.status === 402) {
          setError(t("AVA needs a coach credit for a new turn. Redeem an invite code or check the Promo center."));
        } else {
          setError(askError.message);
        }
      } else {
        setError(t("AVA could not answer. Try again."));
      }
    } finally {
      setAsking(false);
    }
  }

  async function save() {
    if (!noteId) return;
    setSaving(true);
    try {
      const next = await saveCoach(noteId, editedText);
      setState(next);
      setEditing(false);
      toast(t("Coach text saved."), "success");
    } catch (saveError) {
      toast(saveError instanceof ApiError ? saveError.message : t("The text could not be saved."), "error");
    } finally {
      setSaving(false);
    }
  }

  const latest = state?.latest || null;
  const coachCredits = promo?.credits?.coach ?? 0;
  const versions = state?.versions || [];

  return (
    <div className="mx-auto max-w-5xl space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("AVA coach")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
            {t("Turn a note into evidence.")}
          </h1>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            {t(
              "AVA works on one journal entry at a time. It sharpens the claim, names the missing evidence, and suggests what to measure next. Text only — no audio.",
            )}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <span className="chip">
            <Sparkles size={13} className="text-accent" />
            {coachCredits === 1 ? t("{0} coach credit", coachCredits) : t("{0} coach credits", coachCredits)}
          </span>
          <ButtonLink href="/journal" variant="secondary">
            <FileText size={15} /> {t("Journal")}
          </ButtonLink>
        </div>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      {!noteId ? (
        <div className="card-surface p-6">
          <h2 className="text-sm font-semibold text-ink">{t("Choose an entry")}</h2>
          <p className="mt-1 text-xs leading-5 text-ink-low">
            {t("AVA needs a source note. Pick one from your journal, or create a new entry first.")}
          </p>
          {loading ? (
            <div className="mt-5">
              <ListSkeleton rows={3} />
            </div>
          ) : captures.length ? (
            <ul className="mt-4 space-y-2">
              {captures.slice(0, 12).map((event) => (
                <li key={event.id}>
                  <Link
                    href={`/coach?note=${encodeURIComponent(event.ref_id || event.id)}`}
                    className="flex items-center justify-between gap-3 rounded-tile border border-line bg-paper px-3.5 py-3 transition hover:border-accent/30 hover:bg-accent-soft/40"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-sm font-semibold text-ink">{event.title || event.sub}</p>
                      <p className="mt-0.5 text-[11px] text-ink-low">{formatDateTime(event.at)}</p>
                    </div>
                    <ArrowRight size={16} className="shrink-0 text-accent" />
                  </Link>
                </li>
              ))}
            </ul>
          ) : (
            <div className="mt-5 rounded-card border border-line bg-paper p-6 text-center">
              <FileText size={24} className="mx-auto text-ink-faint" />
              <p className="mt-2 text-sm font-semibold text-ink">{t("No journal entries yet.")}</p>
              <ButtonLink href="/journal" variant="primary" className="mt-3">
                {t("Write your first entry")}
              </ButtonLink>
            </div>
          )}
        </div>
      ) : loading ? (
        <PageSkeleton rows={2} />
      ) : !note ? (
        <div className="card-surface p-6 text-center">
          <AlertTriangle size={24} className="mx-auto text-warning" />
          <p className="mt-2 text-sm font-semibold text-ink">{t("That entry could not be found.")}</p>
          <ButtonLink href="/journal" variant="secondary" className="mt-3">
            {t("Back to journal")}
          </ButtonLink>
        </div>
      ) : (
        <div className="grid gap-5 lg:grid-cols-[1.1fr_0.9fr]">
          <div className="space-y-4">
            <div className="card-surface p-5">
              <div className="flex items-center justify-between gap-2">
                <p className="text-xs font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Source entry")}</p>
                <Link href="/journal" className="text-[11px] font-medium text-accent hover:underline">
                  {t("Edit in journal")}
                </Link>
              </div>
              <p className="mt-2 text-[14px] leading-6 text-ink">{note.transcript_text}</p>
              <p className="mt-2 text-[11px] text-ink-low">{formatDateTime(note.occurred_at)}</p>
            </div>

            <div className="card-surface p-5">
              <h2 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Quote size={15} className="text-accent" />
                {t("Ask AVA for a sharper version")}
              </h2>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t(
                  "Add a fact, a number, or the angle you want. AVA uses this note and your new input; it should not invent facts.",
                )}
              </p>
              <Field label={t("What should AVA know?")} htmlFor="coach-update" className="mt-3">
                <Textarea
                  id="coach-update"
                  value={userUpdate}
                  onChange={(event) => setUserUpdate(event.target.value)}
                  placeholder={t(
                    "Example: The new check reduced manual review from 6 hours to 45 minutes per week. I owned the design and rollout.",
                  )}
                  className="min-h-[120px]"
                />
              </Field>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button onClick={() => void ask()} loading={asking} disabled={!userUpdate.trim() || coachCredits <= 0}>
                  {t("Ask AVA")}
                </Button>
                {coachCredits <= 0 ? (
                  <span className="text-[11px] text-warning">
                    {t("No coach credits. Redeem an invite code on the Account page.")}
                  </span>
                ) : (
                  <span className="text-[11px] text-ink-low">{t("Uses 1 coach credit per new turn.")}</span>
                )}
              </div>
            </div>

            {latest ? (
              <div className="card-surface p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h2 className="text-sm font-semibold text-ink">{t("Latest evidence card")}</h2>
                  <span className="text-[11px] text-ink-low">{t("Version {0}", latest.version ?? "—")}</span>
                </div>
                {latest.career_contribution ? (
                  <div className="mt-3 rounded-tile border border-accent/15 bg-accent-soft/50 p-3">
                    <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-accent">
                      {t("What this says about you")}
                    </p>
                    <p className="mt-1 text-[13px] leading-6 text-ink">{latest.career_contribution}</p>
                  </div>
                ) : null}

                <div className="mt-3">
                  <div className="flex items-center justify-between gap-2">
                    <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                      {t("Resume-ready note")}
                    </p>
                    {!editing ? (
                      <button
                        type="button"
                        onClick={() => setEditing(true)}
                        className="text-[11px] font-semibold text-accent hover:underline"
                      >
                        {t("Edit")}
                      </button>
                    ) : null}
                  </div>
                  {editing ? (
                    <>
                      <Textarea
                        value={editedText}
                        onChange={(event) => setEditedText(event.target.value)}
                        className="mt-2 min-h-[110px]"
                        aria-label={t("Edited coach note")}
                      />
                      <div className="mt-2 flex gap-2">
                        <Button size="sm" onClick={() => void save()} loading={saving}>
                          {t("Save")}
                        </Button>
                        <Button
                          size="sm"
                          variant="secondary"
                          onClick={() => {
                            setEditing(false);
                            setEditedText(latestText(latest));
                          }}
                        >
                          {t("Cancel")}
                        </Button>
                      </div>
                    </>
                  ) : (
                    <p className="mt-1.5 rounded-tile border border-line bg-paper px-3 py-2.5 text-[13px] leading-6 text-ink-mid">
                      {latestText(latest) || t("AVA did not return a note yet.")}
                    </p>
                  )}
                </div>

                {list(latest.metrics_to_track).length ? (
                  <div className="mt-4">
                    <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                      {t("Metrics to track")}
                    </p>
                    <div className="mt-1.5 flex flex-wrap gap-1.5">
                      {list(latest.metrics_to_track).map((item) => (
                        <span key={item} className="chip border-success/20 bg-success-soft text-success">
                          {item}
                        </span>
                      ))}
                    </div>
                  </div>
                ) : null}

                {list(latest.next_actions).length ? (
                  <div className="mt-4">
                    <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                      {t("Next actions")}
                    </p>
                    <ul className="mt-1.5 space-y-1.5">
                      {list(latest.next_actions).map((item) => (
                        <li key={item} className="flex gap-2 text-[12px] leading-5 text-ink-mid">
                          <CheckCircle size={12} className="mt-0.5 shrink-0 text-success" />
                          {item}
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}

                {list(latest.how_to_complete).length ? (
                  <div className="mt-4">
                    <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">
                      {t("Where it can go")}
                    </p>
                    <ul className="mt-1.5 space-y-1.5">
                      {list(latest.how_to_complete).map((item) => (
                        <li key={item} className="flex gap-2 text-[12px] leading-5 text-ink-mid">
                          <ArrowRight size={12} className="mt-0.5 shrink-0 text-accent" />
                          {item}
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}
              </div>
            ) : (
              <div className="rounded-card border border-dashed border-line bg-white p-6 text-center">
                <Sparkles size={24} className="mx-auto text-ink-faint" />
                <p className="mt-2 text-sm font-semibold text-ink">{t("No AVA card yet.")}</p>
                <p className="mt-1 text-xs leading-5 text-ink-low">
                  {t("Ask a question above. AVA will build the first version from this note.")}
                </p>
              </div>
            )}
          </div>

          <div className="space-y-4">
            <div className="card-surface p-5">
              <h2 className="text-sm font-semibold text-ink">{t("Version history")}</h2>
              <p className="mt-1 text-xs leading-5 text-ink-low">
                {t(
                  "Every ask keeps a version. Restoring an older version is not automatic; edit the latest note instead.",
                )}
              </p>
              {versions.length ? (
                <ol className="mt-3 space-y-2">
                  {versions.map((version) => (
                    <li key={version.version_id || `${version.version}`} className="rounded-tile border border-line bg-paper px-3 py-2.5">
                      <div className="flex items-center justify-between gap-2">
                        <p className="text-xs font-semibold text-ink">{t("Version {0}", version.version ?? "—")}</p>
                        <span className="text-[10px] text-ink-low">{formatDateTime(version.created_at)}</span>
                      </div>
                      <p className="mt-1 line-clamp-2 text-[11px] leading-5 text-ink-mid">
                        {version.edited_text || version.editable_note || "—"}
                      </p>
                    </li>
                  ))}
                </ol>
              ) : (
                <p className="mt-3 text-xs text-ink-low">{t("No versions yet.")}</p>
              )}
            </div>

            <div className="card-surface p-5">
              <p className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Info size={15} className="text-accent" />
                {t("How AVA works")}
              </p>
              <p className="mt-1.5 text-xs leading-5 text-ink-mid">
                {t(
                  "AVA reads the note and your update, then returns a self-contained evidence card. It should not invent metrics. If a number is missing, add it yourself in the update or the journal.",
                )}
              </p>
              <p className="mt-2 text-[11px] leading-5 text-ink-low">
                {t(
                  "Coach turns use the coach credit balance shown above. If the balance is zero, redeem an invite code or check the Promo center.",
                )}
              </p>
              <ButtonLink href="/promo" variant="secondary" fullWidth className="mt-3">
                {t("Open Promo center")}
              </ButtonLink>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
