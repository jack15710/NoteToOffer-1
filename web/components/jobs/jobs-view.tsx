"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useToast } from "@/components/ui/toast";
import { Button, ButtonLink } from "@/components/ui/button";
import { Field, Input, Select } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/components/i18n/i18n-provider";
import {
  ApiError,
  fetchHistory,
  fetchJobDetail,
  fetchJobDirections,
  fetchJobs,
  saveJob,
} from "@/lib/api";
import type { HistoryVersion, JobDetail, JobDirectionCard, JobItem, JobPage } from "@/lib/types";
import { formatDate } from "@/lib/format";
import { cn } from "@/lib/cn";
import {
  AlertTriangle,
  ArrowRight,
  Briefcase,
  CheckCircle,
  ExternalLink,
  Info,
  MapPin,
  Search,
  Target,
} from "@/components/icons";

function resumeHistoryId(version: HistoryVersion): string {
  return String(version.id || "");
}

function visaLabel(t: (key: string) => string, signal?: string): string {
  if (signal === "history") return t("H-1B history");
  if (signal === "unknown") return t("H-1B unknown");
  return "";
}

export function JobsView() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [directions, setDirections] = useState<JobDirectionCard[]>([]);
  const [page, setPage] = useState<JobPage | null>(null);
  const [resumeId, setResumeId] = useState("");
  const [resumeLabel, setResumeLabel] = useState("");
  const [query, setQuery] = useState("");
  const [location, setLocation] = useState("");
  const [direction, setDirection] = useState("");
  const [remote, setRemote] = useState(false);
  const [visa, setVisa] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState("");
  const [detail, setDetail] = useState<JobDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [savingId, setSavingId] = useState("");
  const requestRef = useRef(0);

  const loadJobs = useCallback(
    async (cursor?: string) => {
      const token = ++requestRef.current;
      try {
        const result = await fetchJobs({
          q: query.trim(),
          direction,
          location: location.trim(),
          remote,
          visa,
          limit: 30,
          cursor,
          resumeId: resumeId || undefined,
        });
        if (token !== requestRef.current) return;
        if (cursor) {
          setPage((current) => ({
            ...result,
            items: [...(current?.items || []), ...(result.items || [])],
          }));
        } else {
          setPage(result);
        }
      } catch (loadError) {
        if (token !== requestRef.current) return;
        setError(
          loadError instanceof ApiError
            ? loadError.status === 404
              ? t("Jobs are not available on this deployment yet.")
              : loadError.message
            : t("Jobs could not be loaded."),
        );
      }
    },
    [direction, location, query, remote, resumeId, visa],
  );

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const [cardsResult, historyResult] = await Promise.allSettled([
          fetchJobDirections(),
          fetchHistory(),
        ]);
        if (!alive) return;
        if (cardsResult.status === "fulfilled") setDirections(cardsResult.value.cards || []);
        if (historyResult.status === "fulfilled") {
          const versions = historyResult.value || [];
          const current = versions.find((version) => version.is_current === true) || versions[0];
          if (current) {
            setResumeId(resumeHistoryId(current));
            const position = typeof current.position === "string" ? current.position : "";
            setResumeLabel(position);
          }
        }
      } finally {
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void loadJobs();
    }, 250);
    return () => window.clearTimeout(timer);
  }, [loadJobs]);

  async function loadMore() {
    if (!page?.next_cursor || loadingMore) return;
    setLoadingMore(true);
    try {
      await loadJobs(page.next_cursor);
    } finally {
      setLoadingMore(false);
    }
  }

  async function openDetail(job: JobItem) {
    setDetailLoading(true);
    setError("");
    try {
      const full = await fetchJobDetail(job.id);
      setDetail(full);
    } catch (detailError) {
      setError(detailError instanceof ApiError ? detailError.message : t("The job detail could not be loaded."));
    } finally {
      setDetailLoading(false);
    }
  }

  async function save(job: JobItem) {
    if (job.saved || job.save_status) return;
    setSavingId(job.id);
    try {
      const result = await saveJob(job.id, "saved");
      const status = result.status || "saved";
      setPage((current) =>
        current
          ? {
              ...current,
              items: (current.items || []).map((item) =>
                item.id === job.id ? { ...item, saved: true, save_status: status } : item,
              ),
            }
          : current,
      );
      setDetail((current) =>
        current && current.id === job.id ? { ...current, saved: true, save_status: status } : current,
      );
      toast(t("Saved to your job list. Apply on the company site."), "success");
    } catch (saveError) {
      toast(saveError instanceof ApiError ? saveError.message : t("The job could not be saved."), "error");
    } finally {
      setSavingId("");
    }
  }

  const items = page?.items || [];

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <p className="eyebrow">{t("Jobs")}</p>
          <h1 className="display mt-1 text-3xl font-semibold leading-tight text-ink">
            {t("Roles ranked around your resume.")}
          </h1>
          <p className="mt-2 max-w-2xl text-sm leading-6 text-ink-mid">
            {t(
              "A focused list, not a job-board firehose. Ranking uses your saved resume, the role direction, and the posting's own terms; it is deterministic and does not call a model.",
            )}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <span className="chip">
            <Target size={13} className="text-accent" />
            {resumeId ? t("Personalized by {0}", resumeLabel || t("latest resume")) : t("Add a resume to personalize")}
          </span>
        </div>
      </div>

      <div className="rounded-card border border-line bg-white p-4 sm:p-5">
        <div className="grid gap-3 sm:grid-cols-[1.4fr_1fr_1fr_auto]">
          <Field label={t("Search")} htmlFor="jobs-q">
            <div className="relative">
              <Search size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-ink-faint" />
              <Input
                id="jobs-q"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={t("Title, skill, or company")}
                className="pl-9"
              />
            </div>
          </Field>
          <Field label={t("Location")} htmlFor="jobs-location">
            <div className="relative">
              <MapPin size={15} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-ink-faint" />
              <Input
                id="jobs-location"
                value={location}
                onChange={(event) => setLocation(event.target.value)}
                placeholder={t("City or state")}
                className="pl-9"
              />
            </div>
          </Field>
          <Field label={t("Visa signal")} htmlFor="jobs-visa">
            <Select id="jobs-visa" value={visa} onChange={(event) => setVisa(event.target.value)}>
              <option value="">{t("Any signal")}</option>
              <option value="history">{t("H-1B history")}</option>
              <option value="unknown">{t("Unknown")}</option>
            </Select>
          </Field>
          <div className="flex items-end">
            <label className="flex h-10 cursor-pointer items-center gap-2 rounded-tile border border-line bg-paper px-3 text-xs font-medium text-ink-mid">
              <input
                type="checkbox"
                checked={remote}
                onChange={(event) => setRemote(event.target.checked)}
                className="h-4 w-4 rounded border-line-strong text-accent focus:ring-accent"
              />
              {t("Remote only")}
            </label>
          </div>
        </div>

        <div className="mt-3 flex flex-wrap gap-1.5">
          <button
            type="button"
            onClick={() => setDirection("")}
            className={cn(
              "rounded-full px-3 py-1.5 text-xs font-semibold transition",
              direction ? "bg-paper text-ink-low hover:text-ink" : "bg-ink text-paper",
            )}
          >
            {t("All directions")}
          </button>
          {directions.map((card) => (
            <button
              key={card.direction}
              type="button"
              onClick={() => setDirection(card.direction)}
              className={cn(
                "rounded-full px-3 py-1.5 text-xs font-semibold transition",
                direction === card.direction
                  ? "bg-accent text-white"
                  : "bg-paper text-ink-low hover:bg-accent-soft hover:text-accent",
              )}
            >
              {card.label || card.direction}
              {typeof card.count === "number" ? <span className="ml-1.5 opacity-60">{card.count}</span> : null}
            </button>
          ))}
        </div>
      </div>

      {error ? (
        <div className="flex items-start gap-2.5 rounded-card border border-danger/20 bg-danger-soft px-4 py-3 text-sm text-danger" role="alert">
          <AlertTriangle size={17} className="mt-0.5 shrink-0" />
          <p>{error}</p>
        </div>
      ) : null}

      {loading ? (
        <div className="flex min-h-[30vh] items-center justify-center gap-2 text-sm text-ink-mid">
          <Spinner /> {t("Loading roles…")}
        </div>
      ) : items.length ? (
        <div className="space-y-2">
          <div className="flex items-center justify-between px-1">
            <p className="text-[11px] text-ink-low">
              {t("{0} roles", page?.total ?? items.length)}
              {page?.note ? ` · ${page.note}` : ""}
            </p>
            <p className="text-[11px] text-ink-low">{t("No push alerts — this page only")}</p>
          </div>
          {items.map((job) => (
            <article key={job.id} className="card-surface p-4 transition hover:border-accent/30 sm:p-5">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className="flex flex-wrap items-center gap-2 text-[13px] font-semibold text-ink">
                    {job.title || t("Role")}
                    {job.remote ? <span className="chip border-success/20 bg-success-soft text-success">{t("Remote")}</span> : null}
                    {job.visa_signal ? (
                      <span className="chip border-warning/20 bg-warning-soft text-warning">
                        {visaLabel(t, job.visa_signal)}
                      </span>
                    ) : null}
                  </p>
                  <p className="mt-1 text-sm text-ink-mid">
                    {job.company || t("Company")} · {job.location || t("Location not listed")}
                    {job.posted_at ? ` · ${formatDate(job.posted_at)}` : ""}
                  </p>
                  {job.summary ? (
                    <p className="mt-2 line-clamp-2 max-w-3xl text-[13px] leading-6 text-ink-mid">
                      {job.summary}
                    </p>
                  ) : null}
                  <div className="mt-2 flex flex-wrap items-center gap-1.5">
                    {typeof job.match_score === "number" ? (
                      <span className="chip">
                        <Target size={11} className="text-accent" /> {t("Match {0}", Math.round(job.match_score))}
                      </span>
                    ) : null}
                    {(job.matched_keywords || []).slice(0, 5).map((keyword) => (
                      <span key={keyword} className="chip">
                        {keyword}
                      </span>
                    ))}
                    {job.saved || job.save_status ? (
                      <span className="inline-flex items-center gap-1 text-[10px] font-semibold text-success">
                        <CheckCircle size={10} /> {job.save_status || t("saved")}
                      </span>
                    ) : null}
                  </div>
                </div>
                <div className="flex shrink-0 flex-wrap gap-1.5">
                  <Button size="sm" variant="secondary" onClick={() => void openDetail(job)}>
                    {t("Details")}
                  </Button>
                  <Button
                    size="sm"
                    variant={job.saved || job.save_status ? "ghost" : "primary"}
                    onClick={() => void save(job)}
                    loading={savingId === job.id}
                    disabled={Boolean(job.saved || job.save_status)}
                  >
                    {job.saved || job.save_status ? t("Saved") : t("Save")}
                  </Button>
                  {job.url ? (
                    <a
                      href={job.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex h-9 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-ink-low hover:bg-paper-sunk hover:text-ink"
                    >
                      <ExternalLink size={13} /> {t("Apply")}
                    </a>
                  ) : null}
                </div>
              </div>
            </article>
          ))}
          {page?.next_cursor ? (
            <div className="pt-2 text-center">
              <Button variant="secondary" size="sm" onClick={() => void loadMore()} loading={loadingMore}>
                {t("Load more")}
              </Button>
            </div>
          ) : null}
        </div>
      ) : (
        <div className="card-surface p-10 text-center">
          <Briefcase size={26} className="mx-auto text-ink-faint" />
          <p className="mt-3 text-sm font-semibold text-ink">{t("No roles match these filters yet.")}</p>
          <p className="mt-1 text-xs leading-5 text-ink-low">
            {t("Try a broader search, a different direction, or clear the visa filter.")}
          </p>
          <Button
            variant="secondary"
            size="sm"
            className="mt-4"
            onClick={() => {
              setQuery("");
              setLocation("");
              setDirection("");
              setRemote(false);
              setVisa("");
            }}
          >
            {t("Clear filters")}
          </Button>
        </div>
      )}

      <div className="flex items-start gap-2.5 rounded-card border border-line bg-paper px-4 py-3 text-xs leading-5 text-ink-low">
        <Info size={15} className="mt-0.5 shrink-0 text-accent" />
        <p>
          <strong className="font-semibold text-ink">{t("Visa signal:")}</strong>{" "}
          {t(
            "“H-1B history” means public approval history matched this employer. “Unknown” is not a no — it means we have no reliable signal. Always confirm sponsorship with the employer. Ranking is deterministic: no LLM is called for the list.",
          )}
        </p>
      </div>

      <Modal
        open={Boolean(detail) || detailLoading}
        onClose={() => {
          setDetail(null);
          setDetailLoading(false);
        }}
        title={detail?.title || t("Loading role…")}
        description={detail ? `${detail.company || t("Company")} · ${detail.location || t("Location")}` : undefined}
        size="lg"
        footer={
          detail ? (
            <>
              <Button variant="secondary" onClick={() => setDetail(null)}>
                {t("Close")}
              </Button>
              <Button
                onClick={() => void save(detail)}
                loading={savingId === detail.id}
                disabled={Boolean(detail.saved || detail.save_status)}
              >
                {detail.saved || detail.save_status ? t("Saved") : t("Save role")}
              </Button>
            </>
          ) : null
        }
      >
        {detailLoading && !detail ? (
          <div className="flex items-center gap-2 py-8 text-sm text-ink-mid">
            <Spinner /> {t("Loading role detail…")}
          </div>
        ) : detail ? (
          <div className="space-y-4">
            <div className="flex flex-wrap gap-1.5">
              {detail.match_score ? (
                <span className="chip">
                  <Target size={11} className="text-accent" /> {t("Match {0}", Math.round(detail.match_score))}
                </span>
              ) : null}
              {detail.visa_signal ? (
                <span className="chip border-warning/20 bg-warning-soft text-warning">
                  {visaLabel(t, detail.visa_signal)}
                </span>
              ) : null}
              {detail.remote ? <span className="chip">{t("Remote")}</span> : null}
            </div>
            {detail.match_reason ? (
              <p className="rounded-tile border border-accent/15 bg-accent-soft/50 px-3 py-2 text-xs leading-5 text-accent-ink">
                {detail.match_reason}
              </p>
            ) : null}
            <div>
              <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Role")}</p>
              <p className="mt-1 whitespace-pre-wrap text-[13px] leading-6 text-ink-mid">
                {detail.description || detail.summary || t("No description returned.")}
              </p>
            </div>
            {detail.skills?.length ? (
              <div>
                <p className="text-[10px] font-semibold uppercase tracking-[0.12em] text-ink-low">{t("Skills")}</p>
                <div className="mt-1.5 flex flex-wrap gap-1.5">
                  {detail.skills.map((skill) => (
                    <span key={skill} className="chip">{skill}</span>
                  ))}
                </div>
              </div>
            ) : null}
            {detail.apply_note ? (
              <p className="text-xs leading-5 text-ink-low">{detail.apply_note}</p>
            ) : null}
            {detail.url ? (
              <a
                href={detail.url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 text-sm font-semibold text-accent hover:underline"
              >
                {t("Open the original posting")} <ExternalLink size={14} />
              </a>
            ) : null}
          </div>
        ) : null}
      </Modal>
    </div>
  );
}
