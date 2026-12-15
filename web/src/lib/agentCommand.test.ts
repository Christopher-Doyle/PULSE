import { describe, expect, it } from "vitest";
import { registerCommand } from "./agentCommand";

describe("registerCommand", () => {
  it("builds the command for a new device and for re-registering one", () => {
    expect(registerCommand("pr_abc", false, "http://127.0.0.1:4320")).toBe(
      "pulse-agent register --server http://127.0.0.1:4320 --token pr_abc",
    );
    expect(registerCommand("pr_abc", true, "http://127.0.0.1:4320")).toBe(
      "pulse-agent register --replace --server http://127.0.0.1:4320 --token pr_abc",
    );
  });
});
