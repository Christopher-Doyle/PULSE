import { render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

function respond(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }),
  );
}

afterEach(() => vi.unstubAllGlobals());

test("asks for the owner account on a fresh server", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => respond({ state: "setup_required", read_only: false, demo: false })),
  );
  render(<App />);
  expect(
    await screen.findByRole("heading", { name: "Create the owner account" }),
  ).toBeInTheDocument();
  expect(screen.getByLabelText("Password")).toHaveAttribute("autocomplete", "new-password");
});

test("asks a signed-out visitor to sign in", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => respond({ state: "signed_out", read_only: false, demo: false })),
  );
  render(<App />);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
});

test("explains an unreachable server and offers a retry", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => Promise.reject(new TypeError("Failed to fetch"))),
  );
  render(<App />);
  expect(
    await screen.findByRole("heading", { name: "The PULSE server is not answering" }),
  ).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
});
