import { useEffect, useState } from "react";
import { api, ApiError } from "./api";
import type { Resolution, Series } from "./types";

interface Result {
  key: string;
  series?: Series;
  error?: string;
}

/**
 * Fetches a series. The result is keyed by the request, so a change of
 * device, range or resolution shows loading until its own response lands and
 * a late response for an old request is ignored.
 */
export function useSeries(
  deviceId: string,
  metric: string,
  resolution: Resolution,
  from: number,
  to: number,
) {
  const key = `${deviceId}|${metric}|${resolution}|${from}|${to}`;
  const [result, setResult] = useState<Result>({ key: "" });
  const [last, setLast] = useState<Series | undefined>();

  useEffect(() => {
    let cancelled = false;
    api.series(deviceId, metric, resolution, new Date(from), new Date(to)).then(
      (series) => {
        if (cancelled) return;
        setResult({ key, series });
        setLast(series);
      },
      (err: unknown) => {
        if (cancelled) return;
        setResult({
          key,
          error: err instanceof ApiError ? err.message : "The history could not be loaded.",
        });
      },
    );
    return () => {
      cancelled = true;
    };
  }, [key, deviceId, metric, resolution, from, to]);

  const current = result.key === key;
  // While a refresh of the same view is in flight keep showing the last
  // series rather than flashing an empty chart.
  const sameView =
    last?.device_id === deviceId && last.metric === metric && last.resolution === resolution;
  return {
    series: current ? result.series : sameView ? last : undefined,
    error: current ? (result.error ?? null) : null,
    loading: !current,
  };
}
