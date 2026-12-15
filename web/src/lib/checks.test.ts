import { describe, expect, it } from "vitest";
import {
  checkState,
  explainFailure,
  medianLatency,
  mergeChecks,
  targetProblems,
  trailingFailures,
  type CheckPoint,
} from "./checks";

const p = (at: number, success: boolean, latency: number | null = 20, error = ""): CheckPoint => ({
  at,
  success,
  status: success ? 200 : null,
  latency,
  error,
});

describe("service checks", () => {
  it("merges stored and live results without duplicates, oldest first", () => {
    const merged = mergeChecks([p(3, true), p(1, true), p(2, false)], [p(3, true), p(4, false)], 3);
    expect(merged.map((c) => c.at)).toEqual([2, 3, 4]);
  });

  it("counts failures since the newest success", () => {
    expect(trailingFailures([p(1, false), p(2, true), p(3, false), p(4, false)])).toBe(2);
    expect(trailingFailures([p(1, true)])).toBe(0);
    expect(trailingFailures([])).toBe(0);
  });

  it("derives the state from the newest result", () => {
    expect(checkState({ enabled: false }, p(1, true))).toBe("off");
    expect(checkState({ enabled: true }, undefined)).toBe("waiting");
    expect(checkState({ enabled: true }, p(1, false))).toBe("down");
    expect(checkState({ enabled: true }, p(1, true))).toBe("up");
  });

  it("takes the median of successful latencies only", () => {
    expect(medianLatency([p(1, true, 10), p(2, true, 30), p(3, false, 900)])).toBe(20);
    expect(medianLatency([p(1, true, 10), p(2, true, 30), p(3, true, 50)])).toBe(30);
    expect(medianLatency([p(1, false, null)])).toBeNull();
  });

  it("explains failures with a next step", () => {
    expect(explainFailure({ ...p(1, false, 40, "http_status"), status: 503 }, "nas")).toMatch(
      /HTTP 503/,
    );
    expect(explainFailure(p(1, false, null, "not_allowlisted"), "nas")).toMatch(
      /allowlist\.txt on nas/,
    );
    expect(explainFailure(p(1, false, null, "blocked"), "nas")).toMatch(/Local network/);
  });
});

describe("target form checks", () => {
  const ok = { name: "NAS", url: "http://192.168.1.20/health", timeout: "3000", device_id: "d" };
  it("accepts a complete form", () => {
    expect(targetProblems(ok)).toEqual({});
  });
  it("flags each problem by field", () => {
    expect(
      Object.keys(targetProblems({ name: " ", url: "x", timeout: "50", device_id: "" })).sort(),
    ).toEqual(["device_id", "name", "timeout_ms", "url"]);
    expect(targetProblems({ ...ok, url: "ftp://nas/" }).url).toMatch(/http or https/);
    expect(targetProblems({ ...ok, url: "http://me:pw@nas/" }).url).toMatch(/credentials/);
  });
});
