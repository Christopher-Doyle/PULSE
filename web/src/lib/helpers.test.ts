import { describe, expect, it } from "vitest";
import { tracePath } from "./ecg";
import { formatAge, formatBytes, formatDuration, formatValue } from "./format";
import { matches } from "./match";
import { matrixDots } from "./matrix";
import { sparkPath } from "./sparkline";

describe("format", () => {
  it("formats values with their units kept separate", () => {
    expect(formatValue(42.123, "percent")).toEqual({ value: "42.1", unit: "%" });
    expect(formatValue(812, "ms")).toEqual({ value: "812", unit: "ms" });
    expect(formatValue(null, "percent")).toEqual({ value: "—", unit: "%" });
    expect(formatValue(17179869184, "bytes")).toEqual({ value: "16.0", unit: "GiB" });
  });
  it("formats bytes across units", () => {
    expect(formatBytes(512)).toEqual({ value: "512", unit: "B" });
    expect(formatBytes(1536)).toEqual({ value: "1.50", unit: "KiB" });
    expect(formatBytes(8e12)).toEqual({ value: "7.28", unit: "TiB" });
  });
  it("formats ages and durations", () => {
    expect(formatAge(null)).toBe("never");
    expect(formatAge(4.9)).toBe("4\u202fs");
    expect(formatAge(125)).toBe("2\u202fm");
    expect(formatAge(7200)).toBe("2\u202fh");
    expect(formatDuration(60)).toBe("1 m");
    expect(formatDuration(90)).toBe("1 m 30 s");
    expect(formatDuration(300)).toBe("5 m");
  });
});

describe("matches", () => {
  it("matches subsequences case-insensitively", () => {
    expect(matches("dnas", "demo-nas")).toBe(true);
    expect(matches("NAS", "demo-nas")).toBe(true);
    expect(matches("zz", "demo-nas")).toBe(false);
    expect(matches("  ", "anything")).toBe(true);
  });
});

describe("matrixDots", () => {
  it("lays glyphs out with one blank column between letters", () => {
    const { dots, cols } = matrixDots("IO");
    expect(cols).toBe(11);
    expect(dots.every(([x, y]) => x >= 0 && x < 11 && y >= 0 && y < 7)).toBe(true);
  });
  it("skips characters it has no glyph for", () => {
    expect(matrixDots("?").dots).toHaveLength(0);
  });
});

describe("tracePath", () => {
  const now = 100_000;
  it("is a flat line without recent beats", () => {
    expect(tracePath([], now)).toBe("M0 15  L160 15");
    expect(tracePath([now - 60_000], now)).toBe("M0 15  L160 15");
  });
  it("draws one complex per separated beat and merges overlapping ones", () => {
    const one = tracePath([now - 1000], now);
    const merged = tracePath([now - 1000, now - 1100], now);
    const two = tracePath([now - 1000, now - 10_000], now);
    const spikes = (p: string) => (p.match(/ 4$| 4 /g) ?? []).length;
    expect(spikes(one)).toBe(1);
    expect(spikes(merged)).toBe(1);
    expect(spikes(two)).toBe(2);
  });
});

describe("sparkPath", () => {
  const opts = { from: 0, to: 100, min: 0, max: 100, width: 100, height: 10, maxGapMs: 15 };
  it("breaks the line across gaps instead of bridging them", () => {
    const d = sparkPath(
      [
        { t: 0, v: 0 },
        { t: 10, v: 50 },
        { t: 60, v: 100 },
        { t: 70, v: 100 },
      ],
      opts,
    );
    expect(d).toBe("M0.0 10.0L10.0 5.0M60.0 0.0L70.0 0.0");
  });
  it("clamps values to the scale and skips points outside the window", () => {
    expect(
      sparkPath(
        [
          { t: 50, v: 250 },
          { t: 200, v: 1 },
        ],
        opts,
      ),
    ).toBe("M50.0 0.0");
  });
});
