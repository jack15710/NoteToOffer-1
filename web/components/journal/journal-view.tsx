"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input, Textarea } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import {
  createCapture,
  deleteCapture,
  fetchTimeline,
  getCapture,
  updateCapture,
  ApiError,
} from "@/lib/api";
import type { Capture, TimelineEvent } from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/cn";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle,
  FileText,
  Info,
  Quote,
  Sparkles,
  Trash,
  Undo,
} from "@/components/icons";

const MAX_CAPTURE_CHARS = 2000;

function todayValue(): string {
  const now = new Date();
  const offset = now.getTimezoneOffset();
  return new Date(now.getTime() - offset * 60_000).toISOString().slice(0, 10);
}

function dateToIso(value: string): string {
  if (!value) return new Date().toISOString();
  const local = new Date(`${value}T12:00:00`);
  return Number.isNaN(local.getTime()) ? new Date().toISOString() : local.toISOString();
}

function captureId(event: TimelineEvent): string {
  return event.ref_id || event.id;
}

export function JournalView() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [events, setEvents] = useState<TimelineEvent[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState("");
  const [draft, setDraft] = useState("");
  const [occurredAt, setOccurredAt] = useState(todayValue());
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState<Capture | null>(null);
  const [editText, setEditText] = useState("");
  const [editDate, setEditDate] = useState(todayValue());
  const [savingEdit, setSavingEdit] = useState(false);
  const [deleting, setDeleting] = useState<TimelineEvent | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const load = useCallback(async (cursor?: string) => {
    const page = await fetchTimeline({ limit: 50, cursor, kinds: "capture" });
    const captures = (page.events || []).filter((event) => event.kind === "capture");
    if (cursor) {
      setEvents((current) => {
        const seen = new Set(current.map((event) => event.id));
        return [...current, ...captures.filter((event) => !seen.has(event.id))];
      });
    } else {
      setEvents(captures);
    }
    setNextCursor(page.next_cursor || null);
  }, []);

  useEffect(() => {
    let alive = true;
    (async () => {
      setLoading(true);
      setError("");
      try {
        await load();
      } catch (loadError) {
        if (!alive) return;
        setError(
          loadError instanceof ApiError
            ? loadError.status === 404
              ? t("The journal is not enabled on this deployment yet.")
              : loadError.message
            : t("The journal could not be loaded."),
        );
      } finally {
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, [load]);

  async function loadMore() {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    try {
      await load(nextCursor);
    } catch (loadError) {
      toast(loadError instanceof ApiError ? loadError.message : t("Could not load more entries."), "error");
    } finally {
      setLoadingMore(false);
    }
  }

  async function submitEntry(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const text = draft.trim();
    if (!text) {
      setError(t("Write one concrete thing you did, shipped, or learned."));
      return;
    }
    setSaving(true);
    setError("");
    try {
      const result = await createCapture({
        transcriptText: text,
        occurredAt: dateToIso(occurredAt),
      });
      setDraft("");
      await load();
      toast(result.reused ? t("This entry already existed — loaded the timeline.") : t("Entry added."), "success");
    } catch (createError) {
      setError(createError instanceof ApiError ? createError.message : t("The entry could not be saved."));
    } finally {
      setSaving(false);
    }
  }

  async function startEdit(event: TimelineEvent) {
    const id = captureId(event);
    try {
      const capture = await getCapture(id);
      setEditing(capture);
      setEditText(capture.transcript_text);
      setEditDate((capture.occurred_at || new Date().toISOString()).slice(0, 10));
    } catch (editError) {
      toast(editError instanceof ApiError ? editError.message : t("Could not open that entry."), "error");
    }
  }

  async function saveEdit() {
    if (!editing) return;
    if (!editText.trim()) {
      toast(t("The entry cannot be empty."), "error");
      return;
    }
    setSavingEdit(true);
    try {
      await updateCapture(editing.id, {
        transcriptText: editText.trim(),
        occurredAt: dateToIso(editDate),
      });
      setEditing(null);
      await load();
      toast(t("Entry updated."), "success");
    } catch (editError) {
      toast(editError instanceof ApiError ? editError.message : t("The entry could not be updated."), "error");
    } finally {
      setSavingEdit(false);
    }
  }

  async function confirmDelete() {
    if (!deleting) return;
    setDeleteBusy(true);
    try {
      await deleteCapture(captureId(deleting));
      setDeleting(null);
      await load();
      toast(t("Entry removed."), "success");
    } catch (deleteError) {
      toast(deleteError instanceof ApiError ? deleteError.message : t("The entry could not be removed."), "error");
    } finally {
      setDeleteBusy(false);
    }
  }

  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Career journal")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">{t("Keep the receipts.")}</h1>
          <p className="mt-2 max-w-xl text-sm leading-6 text-ink-mid">
            {t(
              "Capture one concrete win, decision, or lesson while it is fresh. Later, AVA turns it into evidence you can use in a resume or interview.",
            )}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <ButtonLink href="/coach" variant="secondary">
            <Quote size={15} /> {t("Open AVA coach")}
          </ButtonLink>
          <ButtonLink href="/interview" variant="primary" iconRight={<ArrowRight size={15} />}>
            {t("Practice interview")}
          </ButtonLink>
        </div>
      </div>

      <div className="rounded-card border border-line bg-white p-5 sm:p-6">
        <form onSubmit={submitEntry}>
          <Field
            label={t("What happened?")}
            htmlFor="journal-draft"
            hint={t("One concrete thing. Numbers, scope, and the outcome help — but do not invent them.")}
          >
            <Textarea
              id="journal-draft"
              value={draft}
              onChange={(event) => setDraft(event.target.value.slice(0, MAX_CAPTURE_CHARS))}
              placeholder={t(
                "Example: Rebuilt the reconciliation check and cut manual review from 6 hours to 45 minutes per week.",
              )}
              className="min-h-[150px]"
            />
            <div className="mt-1.5 flex items-center justify-between gap-3 text-xs text-ink-low">
              <span>{draft.length}/{MAX_CAPTURE_CHARS}</span>
              <span>{t("Text only — no audio recording.")}</span>
            </div>
          </Field>
          <div className="mt-3 flex flex-col gap-3 sm:flex-row sm:items-end">
            <Field label={t("When")} htmlFor="journal-date" className="sm:max-w-[220px]">
              <Input
                id="journal-date"
                type="date"
                value={occurredAt}
                onChange={(event) => setOccurredAt(event.target.value)}
              />
            </Field>
            <Button type="submit" loading={saving} disabled={!draft.trim()} className="sm:ml-auto">
              {t("Add entry")}
            </Button>
          </div>
        </form>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      <div className="card-surface p-5 sm:p-6">
        <div className="flex items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-ink">{t("Timeline")}</h2>
          <span className="text-[11px] text-ink-low">
            {loading
              ? t("Loading…")
              : events.length === 1
                ? t("{0} capture", events.length)
                : t("{0} captures", events.length)}
          </span>
        </div>

        {loading ? (
          <div className="flex items-center gap-2 py-10 text-sm text-ink-mid">
            <Spinner size={16} /> {t("Loading your journal…")}
          </div>
        ) : events.length ? (
          <ol className="mt-4 space-y-3">
            {events.map((event) => (
              <li key={event.id} className="rounded-card border border-line bg-paper p-4">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="text-[11px] font-medium text-ink-low">{formatDateTime(event.at)}</p>
                    <p className="mt-1 text-[14px] font-semibold leading-6 text-ink">
                      {event.title || event.sub}
                    </p>
                    {event.sub && event.sub !== event.title && event.sub !== "随记" ? (
                      <p className="mt-0.5 text-[10px] uppercase tracking-wide text-ink-faint">{event.sub}</p>
                    ) : null}
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    {event.has_coach ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-success-soft px-2 py-0.5 text-[10px] font-semibold text-success">
                        <CheckCircle size={10} /> {t("AVA reviewed")}
                      </span>
                    ) : null}
                    <Link
                      href={`/coach?note=${encodeURIComponent(captureId(event))}`}
                      className="inline-flex items-center gap-1 rounded-full border border-accent/20 bg-accent-soft px-2 py-0.5 text-[10px] font-semibold text-accent hover:bg-accent-wash"
                    >
                      <Quote size={10} /> {t("Ask AVA")}
                    </Link>
                  </div>
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="secondary" onClick={() => void startEdit(event)}>
                    {t("Edit")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setDeleting(event)}
                    className="text-danger hover:bg-danger-soft"
                  >
                    <Trash size={13} /> {t("Delete")}
                  </Button>
                  <ButtonLink
                    href={`/coach?note=${encodeURIComponent(captureId(event))}`}
                    size="sm"
                    variant="ghost"
                    className="text-accent"
                  >
                    {t("Turn this into evidence")} <ArrowRight size={13} />
                  </ButtonLink>
                </div>
              </li>
            ))}
          </ol>
        ) : (
          <div className="py-10 text-center">
            <FileText size={26} className="mx-auto text-ink-faint" />
            <p className="mt-3 text-sm font-semibold text-ink">{t("No entries yet.")}</p>
            <p className="mt-1 text-xs leading-5 text-ink-low">
              {t("Start with one thing you shipped this week. The first entry is the hardest.")}
            </p>
          </div>
        )}

        {nextCursor ? (
          <div className="mt-4 text-center">
            <Button variant="secondary" size="sm" onClick={() => void loadMore()} loading={loadingMore}>
              {t("Load more")}
            </Button>
          </div>
        ) : null}
      </div>

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Info size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          {t(
            "Journal entries are text. Do not upload audio; the Web app does not record, upload, or transcribe voice. AVA works from the text you write here.",
          )}
        </p>
      </div>

      <Modal
        open={Boolean(editing)}
        onClose={() => setEditing(null)}
        title={t("Edit journal entry")}
        description={t("Update the text or the date. This changes the source entry; coach versions are kept separately.")}
        size="lg"
        footer={
          <>
            <Button variant="secondary" onClick={() => setEditing(null)}>
              {t("Cancel")}
            </Button>
            <Button onClick={() => void saveEdit()} loading={savingEdit} disabled={!editText.trim()}>
              {t("Save entry")}
            </Button>
          </>
        }
      >
        <Field label={t("Entry")} htmlFor="journal-edit-text">
          <Textarea
            id="journal-edit-text"
            value={editText}
            onChange={(event) => setEditText(event.target.value.slice(0, MAX_CAPTURE_CHARS))}
            className="min-h-[170px]"
          />
        </Field>
        <div className="mt-3 flex flex-col gap-3 sm:flex-row sm:items-end">
          <Field label={t("When")} htmlFor="journal-edit-date" className="sm:max-w-[220px]">
            <Input
              id="journal-edit-date"
              type="date"
              value={editDate}
              onChange={(event) => setEditDate(event.target.value)}
            />
          </Field>
          <span className="text-xs text-ink-low">{editText.length}/{MAX_CAPTURE_CHARS}</span>
        </div>
      </Modal>

      <Modal
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("Delete this entry?")}
        description={t("The source entry is removed from the timeline. Coach versions for it are no longer shown.")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("Cancel")}
            </Button>
            <Button variant="danger" onClick={() => void confirmDelete()} loading={deleteBusy}>
              {t("Delete entry")}
            </Button>
          </>
        }
      >
        <p className="rounded-tile border border-danger/20 bg-danger-soft px-3.5 py-3 text-sm text-danger">
          {t(
            "This cannot be undone from the Web app. If you use this entry in a resume, keep a copy elsewhere first.",
          )}
        </p>
      </Modal>
    </div>
  );
}
