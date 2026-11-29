"use client";

import { useCallback, useEffect, useState } from "react";
import { ApiError, getReview, getReviewUnits } from "./api";
import { demoReviewFor, demoUnitsFor, isDemoId } from "./demo";
import type { ReviewData, Unit } from "./types";

const POLL_MS = 5000;
const MAX_POLL_MS = 30 * 60 * 1000;

export interface UseReviewOptions {
  withUnits?: boolean;
  poll?: boolean;
}

export interface UseReviewResult {
  review: ReviewData | null;
  units: Unit[];
  loading: boolean;
  error: string;
  unitsError: string;
  unitsLoaded: boolean;
  polling: boolean;
  timedOut: boolean;
  demo: boolean;
  refresh: () => void;
}

export function useReview(id: string | null, options: UseReviewOptions = {}): UseReviewResult {
  const { withUnits = false, poll = true } = options;
  const demo = isDemoId(id);
  const [review, setReview] = useState<ReviewData | null>(demo && id ? demoReviewFor(id) : null);
  const [units, setUnits] = useState<Unit[]>(demo ? demoUnitsFor() : []);
  const [loading, setLoading] = useState(Boolean(id) && !demo);
  const [error, setError] = useState("");
  const [unitsError, setUnitsError] = useState("");
  const [unitsLoaded, setUnitsLoaded] = useState(demo);
  const [polling, setPolling] = useState(false);
  const [timedOut, setTimedOut] = useState(false);
  const [version, setVersion] = useState(0);

  const refresh = useCallback(() => setVersion((value) => value + 1), []);

  useEffect(() => {
    if (!id) {
      setReview(null);
      setUnits([]);
      setLoading(false);
      setError("");
      return;
    }
    if (isDemoId(id)) {
      setReview(demoReviewFor(id));
      setUnits(demoUnitsFor());
      setLoading(false);
      setUnitsLoaded(true);
      setError("");
      return;
    }

    let cancelled = false;
    let timer: number | null = null;
    let unitsFetched = false;
    const startedAt = Date.now();

    setLoading(true);
    setError("");
    setUnitsError("");
    setTimedOut(false);
    setPolling(false);

    const tick = async () => {
      try {
        // Review + units are independent once the review id is known; start both.
        const shouldLoadUnits = withUnits && !unitsFetched;
        if (shouldLoadUnits) unitsFetched = true;
        const unitsPromise = shouldLoadUnits ? getReviewUnits(id) : null;

        const [reviewResult, unitsResult] = await Promise.allSettled([
          getReview(id),
          unitsPromise ?? Promise.resolve(null),
        ]);
        if (reviewResult.status === "rejected") throw reviewResult.reason;
        const nextReview = reviewResult.value;
        if (cancelled) return;
        setReview(nextReview);
        setError("");

        if (shouldLoadUnits) {
          if (unitsResult.status === "fulfilled" && unitsResult.value) {
            if (!cancelled) {
              setUnits(unitsResult.value);
              setUnitsError("");
            }
          } else if (unitsResult.status === "rejected" && !cancelled) {
            const unitError = unitsResult.reason;
            setUnitsError(
              unitError instanceof ApiError
                ? unitError.message
                : "Resume blocks could not be loaded.",
            );
          }
          if (!cancelled) setUnitsLoaded(true);
        }

        const active = nextReview.status === "queued" || nextReview.status === "running";
        if (!active) {
          setPolling(false);
          return;
        }
        if (!poll) {
          setPolling(false);
          return;
        }
        if (Date.now() - startedAt > MAX_POLL_MS) {
          setTimedOut(true);
          setPolling(false);
          return;
        }
        setPolling(true);
        timer = window.setTimeout(() => void tick(), POLL_MS);
      } catch (loadError) {
        if (cancelled) return;
        const message =
          loadError instanceof ApiError
            ? loadError.status === 404
              ? "This review was not found, or it belongs to another account."
              : loadError.message
            : "The review could not be loaded. Please try again.";
        setError(message);
        setPolling(false);
      } finally {
        if (!cancelled) setLoading(false);
      }
    };

    void tick();

    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [id, withUnits, poll, version]);

  return {
    review,
    units,
    loading,
    error,
    unitsError,
    unitsLoaded,
    polling,
    timedOut,
    demo,
    refresh,
  };
}
