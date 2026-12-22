// Output-speed (tok/s) formatting and defensive parsing shared by the
// dashboard, task overview, Sessions and chat views. All statistical values
// arrive precomputed from the backend (RateStats); this module only formats
// them for display and fills missing fields for older payloads.

import type { RateStats } from "./types";

// Low-sample warning threshold. This is display-only guidance: it never filters
// rows or changes the A-aligned metric (no sample-count or decode-duration gate).
export const LOW_SAMPLE_THRESHOLD = 5;

export function isLowSampleCount(samples: number | null | undefined): boolean {
  return typeof samples === "number" && samples > 0 && samples < LOW_SAMPLE_THRESHOLD;
}

export function isLowSample(rate: Pick<RateStats, "samples"> | null | undefined): boolean {
  return isLowSampleCount(rate?.samples);
}

export function emptyRateStats(): RateStats {
  return {
    samples: 0,
    attempts: 0,
    output_tokens: 0,
    decode_ms: 0,
    output_tps: null,
    p50_tps: null,
    p90_tps: null,
    ttft_samples: 0,
    ttft_p50_ms: null,
    ttft_p90_ms: null,
    e2e_samples: 0,
    e2e_tps: null,
    e2e_all_time_samples: 0,
    e2e_all_time_tps: null,
  };
}

const finiteNumber = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) ? value : 0);
const nullableNumber = (value: unknown): number | null =>
  typeof value === "number" && Number.isFinite(value) ? value : null;

// normalizeRateStats keeps the shape complete when an older backend omits the
// new rate fields; missing values mean "no samples", never a computed estimate.
export function normalizeRateStats(value: Partial<RateStats> | null | undefined): RateStats {
  const raw = value ?? {};
  return {
    samples: finiteNumber(raw.samples),
    attempts: finiteNumber(raw.attempts),
    output_tokens: finiteNumber(raw.output_tokens),
    decode_ms: finiteNumber(raw.decode_ms),
    output_tps: nullableNumber(raw.output_tps),
    p50_tps: nullableNumber(raw.p50_tps),
    p90_tps: nullableNumber(raw.p90_tps),
    ttft_samples: finiteNumber(raw.ttft_samples),
    ttft_p50_ms: nullableNumber(raw.ttft_p50_ms),
    ttft_p90_ms: nullableNumber(raw.ttft_p90_ms),
    e2e_samples: finiteNumber(raw.e2e_samples),
    e2e_tps: nullableNumber(raw.e2e_tps),
    e2e_all_time_samples: finiteNumber(raw.e2e_all_time_samples),
    e2e_all_time_tps: nullableNumber(raw.e2e_all_time_tps),
  };
}

// formatTps renders an output-speed value: >= 10 rounds to an integer, < 10
// keeps one decimal (DSH display convention). Missing / non-finite → "—".
export function formatTps(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "—";
  return Math.abs(value) >= 10 ? String(Math.round(value)) : value.toFixed(1);
}

// formatTtftMs renders a TTFT percentile in integer milliseconds; missing → "—".
export function formatTtftMs(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return "—";
  return `${Math.round(value)} ms`;
}

// ratedTps is the only value safe to render as a speed: a rate without any
// qualified sample has no meaningful rate even if a payload carried a number.
export function ratedTps(rate: RateStats | null | undefined): number | null {
  if (!rate || rate.samples <= 0) return null;
  return rate.output_tps;
}

export function hasTtftSamples(rate: RateStats | null | undefined): boolean {
  return !!rate && rate.ttft_samples > 0;
}

export type E2eReference = {
  kind: "upgraded" | "all_time";
  value: number;
  samples: number;
};

// e2eReference picks the auxiliary end-to-end reference: the post-upgrade
// figure (same window as decode) whenever it has samples, otherwise the
// all-time figure (explicitly labelled as including first-output wait and
// wrap-up, not TPS). Never used as the primary output speed.
export function e2eReference(rate: RateStats | null | undefined): E2eReference | null {
  if (!rate) return null;
  if (rate.e2e_samples > 0 && rate.e2e_tps != null) {
    return { kind: "upgraded", value: rate.e2e_tps, samples: rate.e2e_samples };
  }
  if (rate.e2e_all_time_samples > 0 && rate.e2e_all_time_tps != null) {
    return {
      kind: "all_time",
      value: rate.e2e_all_time_tps,
      samples: rate.e2e_all_time_samples,
    };
  }
  return null;
}
