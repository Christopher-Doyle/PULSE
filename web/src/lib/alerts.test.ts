import { describe, expect, it } from "vitest";
import { ruleProblems, ruleSentence } from "./alerts";

describe("ruleSentence", () => {
  it("matches the server's wording", () => {
    // Same expectation as internal/alerts TestSentence.
    expect(
      ruleSentence(
        {
          metric: "cpu.utilisation",
          op: ">",
          threshold: 90,
          duration_sec: 60,
          clear_threshold: 75,
          clear_duration_sec: 30,
          cooldown_sec: 300,
        },
        "percent",
      ),
    ).toBe("cpu.utilisation > 90 % for 1 m, clears < 75 % for 30 s, cooldown 5 m");
  });
  it("flips the clear direction for low-value rules", () => {
    expect(
      ruleSentence(
        {
          metric: "disk.used",
          op: "<",
          threshold: 1.5,
          duration_sec: 3600,
          clear_threshold: 2,
          clear_duration_sec: 0,
          cooldown_sec: 90,
        },
        "bytes",
      ),
    ).toBe("disk.used < 1.5 for 1 h, clears > 2 for 0 s, cooldown 90 s");
  });
});

describe("ruleProblems", () => {
  it("reports an inverted hysteresis band and out-of-range values", () => {
    const p = ruleProblems(
      {
        name: "",
        metric: "cpu.utilisation",
        op: ">",
        threshold: 90,
        duration_sec: -1,
        clear_threshold: 95,
        clear_duration_sec: 30,
        cooldown_sec: 300,
      },
      "percent",
    );
    expect(Object.keys(p).sort()).toEqual(["clear_threshold", "duration_sec", "name"]);
  });
});
