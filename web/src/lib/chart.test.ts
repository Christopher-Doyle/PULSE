import { describe, expect, it } from "vitest";
import { autoResolution, MAX_RANGE, RANGES, rangeMs, toRows } from "./chart";
import type { Series } from "./types";

const base: Series = {
  device_id: "d",
  metric: "cpu.utilisation",
  unit: "percent",
  resolution: "1m",
  from: "2026-12-22T11:00:00Z",
  to: "2026-12-22T12:00:00Z",
  bucket_sec: 60,
  synthetic: true,
  points: [
    { t: "2026-12-22T11:00:00Z", avg: 10, min: 5, max: 15, count: 12 },
    { t: "2026-12-22T11:30:00Z", avg: 20, min: 18, max: 25, count: 12 },
  ],
  gaps: [{ from: "2026-12-22T11:01:00Z", to: "2026-12-22T11:30:00Z" }],
  annotations: [],
};

describe("toRows", () => {
  it("inserts a break at each gap and keeps min-max bands", () => {
    const rows = toRows(base);
    expect(rows.map((r) => r.avg)).toEqual([10, null, 20]);
    expect(rows[0]?.band).toEqual([5, 15]);
  });
  it("drops bands at raw resolution", () => {
    expect(toRows({ ...base, resolution: "raw", gaps: [] }).every((r) => r.band === null)).toBe(
      true,
    );
  });
});

describe("ranges", () => {
  it("picks a resolution the server accepts for every range", () => {
    for (const r of RANGES) expect(r.ms).toBeLessThanOrEqual(MAX_RANGE[autoResolution(r.ms)]);
  });
  it("defaults unknown range keys to one hour", () => {
    expect(rangeMs("bogus")).toBe(3_600_000);
  });
});
