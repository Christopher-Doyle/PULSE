import { expect, test, type Page } from "@playwright/test";

// README screenshots of the demo (SYNTHETIC data only). Run with
// README_SHOTS=1, or `make screenshots` / scripts/screenshots.ps1.
// Images are written to docs/screenshots.

const BUILD_RUNNER = "5e1f0000-0000-4000-8000-000000000003";
const OUT = "../docs/screenshots";

test.skip(!process.env.README_SHOTS, "set README_SHOTS=1 to capture README screenshots");
test.use({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });

// Charts draw in after the data arrives; wait for the live state too.
async function settle(page: Page) {
  await expect(page.getByRole("status").filter({ hasText: "live" })).toBeVisible({
    timeout: 30_000,
  });
  await page.waitForTimeout(1_500);
}

test("fleet overview", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("article[data-status]")).toHaveCount(6);
  await settle(page);
  await page.screenshot({ path: `${OUT}/fleet.png` });
});

test("device detail", async ({ page }) => {
  await page.goto(`/devices/${BUILD_RUNNER}`);
  await expect(page.getByRole("heading", { level: 1, name: "demo-build-runner" })).toBeVisible();
  await settle(page);
  await page.screenshot({ path: `${OUT}/device.png` });
});

test("alert centre", async ({ page }) => {
  await page.goto("/alerts");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await settle(page);
  await page.screenshot({ path: `${OUT}/alerts.png` });
});
