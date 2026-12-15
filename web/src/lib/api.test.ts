import { describe, expect, it } from "vitest";
import { ApiError } from "./api";

describe("ApiError", () => {
  it("adds the correlation ID to server-side failures so they can be reported", () => {
    const e = new ApiError(500, {
      code: "internal",
      message: "unexpected error; quote the correlation ID when reporting it",
      correlation_id: "c0ffee12",
    });
    expect(e.message).toBe(
      "unexpected error; quote the correlation ID when reporting it (reference c0ffee12)",
    );
  });

  it("leaves the user's own mistakes as they are", () => {
    const e = new ApiError(422, {
      code: "validation_failed",
      message: "check the highlighted fields",
      correlation_id: "c0ffee12",
      fields: [{ field: "url", message: "must start with http:// or https://" }],
    });
    expect(e.message).toBe("check the highlighted fields");
    expect(e.fieldError("url")).toBe("must start with http:// or https://");
  });
});
