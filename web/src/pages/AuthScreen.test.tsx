import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionContext } from "../app/contexts";
import { AuthScreen } from "./AuthScreen";

afterEach(() => vi.restoreAllMocks());

function renderSetup() {
  const setSession = vi.fn();
  render(
    <SessionContext.Provider
      value={{ session: null, error: null, setSession, refresh: vi.fn(), logout: vi.fn() }}
    >
      <AuthScreen mode="setup" />
    </SessionContext.Provider>,
  );
  return setSession;
}

describe("first-run setup", () => {
  it("sends the setup code and shows the server's answer about it", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          error: {
            code: "validation_failed",
            message: "check the highlighted fields",
            fields: [
              {
                field: "setup_code",
                message: "does not match the code in setup-code.txt in the server's data folder",
              },
            ],
          },
        }),
        { status: 400, headers: { "Content-Type": "application/json" } },
      ),
    );
    const setSession = renderSetup();
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Setup code"), "abcd-efgh");
    await user.type(screen.getByLabelText("Username"), "owner");
    await user.type(screen.getByLabelText("Password"), "a long passphrase");
    await user.click(screen.getByRole("button", { name: "Create owner" }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const [, init] = fetchMock.mock.calls[0] ?? [];
    expect(JSON.parse(String(init?.body))).toEqual({
      username: "owner",
      password: "a long passphrase",
      setup_code: "abcd-efgh",
    });
    expect(
      await screen.findByText(/Setup code does not match the code in setup-code.txt/),
    ).toBeVisible();
    expect(screen.getByLabelText("Setup code")).toHaveAttribute("aria-invalid", "true");
    expect(setSession).not.toHaveBeenCalled();
  });
});
