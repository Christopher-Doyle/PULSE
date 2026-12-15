import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

// End-to-end checks against `pulse-server demo`. Every value on screen is
// SYNTHETIC: the demo replays a deterministic scenario, so these tests
// assert behaviour, not particular numbers.

const LAPTOP = "5e1f0000-0000-4000-8000-000000000005";
const BUILD_RUNNER = "5e1f0000-0000-4000-8000-000000000003";

const tile = (page: Page, label: string) =>
  page.locator("article[data-status]", { has: page.getByRole("heading", { name: label }) });

test("demo metrics render on the fleet and device screens", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Synthetic", { exact: true }).first()).toBeVisible();
  await expect(page.locator("article[data-status]")).toHaveCount(6);
  const runner = tile(page, "demo-build-runner");
  await expect(runner.getByText("%").first()).toBeVisible();
  await runner.getByRole("link", { name: "demo-build-runner" }).click();
  await expect(page).toHaveURL(new RegExp(`/devices/${BUILD_RUNNER}$`));
  await expect(page.getByRole("heading", { level: 1, name: "demo-build-runner" })).toBeVisible();
  await expect(page.getByRole("region", { name: /history$/ }).first()).toBeVisible();
});

test("telemetry is marked stale when the live stream cannot be reached", async ({ page }) => {
  test.slow();
  // Block the stream (an open connection survives Chromium's offline
  // emulation, so it is refused from the start instead). The snapshot still
  // loads; after 15 s without a stream every tile must say it is stale
  // rather than show old values as current.
  await page.route("**/api/v1/live**", (route) => route.abort("connectionrefused"));
  await page.goto("/");
  await expect(page.locator("article[data-status]")).toHaveCount(6);
  await expect(page.getByRole("status").filter({ hasText: /stale/i })).toBeVisible({
    timeout: 30_000,
  });
  await expect(page.locator('article[data-status="stale"]')).toHaveCount(6);
  // Once the stream is reachable again the dashboard goes live by itself.
  await page.unroute("**/api/v1/live**");
  await expect(page.getByRole("status").filter({ hasText: "live" })).toBeVisible({
    timeout: 45_000,
  });
});

test("the laptop shows offline during its scheduled lid-closed window", async ({ page }) => {
  // demo-laptop stops reporting for the first 6 minutes of every 30
  // (Unix-time aligned). It is marked offline once the 30 s liveness
  // window has passed. Wait out the boundaries so the state is certain.
  const phase = () => (Date.now() % (30 * 60_000)) / 1000;
  const uncertain = (p: number) => (p > -5 && p < 45) || (p > 355 && p < 375) || p > 1795;
  while (uncertain(phase())) await page.waitForTimeout(5_000);
  const offline = phase() < 360;
  await page.goto("/");
  await expect(tile(page, "demo-laptop")).toHaveAttribute(
    "data-status",
    offline ? "offline" : /healthy|starting/,
  );
  await page.goto(`/devices/${LAPTOP}`);
  await expect(page.getByText(offline ? "Offline" : /Healthy|Starting/).first()).toBeVisible();
});

test("a replayed CPU alert fired and cleared through hysteresis", async ({ page }) => {
  await page.goto("/alerts?view=resolved");
  const card = page
    .locator("article.alert-card", {
      has: page.getByRole("heading", { name: "Build runner saturated" }),
    })
    .first();
  await expect(card).toBeVisible();
  await expect(card.getByText(/clears < 75 %/)).toBeVisible();
  await card.getByRole("button", { name: "Timeline" }).click();
  const steps = card.locator(".tl-step");
  await expect(steps.filter({ hasText: /firing/i }).first()).toBeVisible();
  await expect(steps.filter({ hasText: /resolved/i }).first()).toBeVisible();
});

test("the explorer exports the selected series as CSV", async ({ page }) => {
  await page.goto(`/explorer?device=${BUILD_RUNNER}&metric=cpu.utilisation&range=1h`);
  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Export CSV" }).click();
  const file = await download;
  const text = await (await file.createReadStream()).toArray();
  const csv = Buffer.concat(text).toString("utf8");
  const [header, first] = csv.split(/\r?\n/);
  expect(header).toBe(
    "device_id,device_label,metric,unit,resolution,bucket_start_utc,avg,min,max,count,synthetic",
  );
  expect(first).toMatch(
    new RegExp(`^${BUILD_RUNNER},demo-build-runner,cpu\\.utilisation,percent,`),
  );
  expect(first).toMatch(/,true$/);
});

test("every screen is reachable from the keyboard", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("article[data-status]").first()).toBeVisible();
  for (const [key, heading] of [
    ["a", "Alerts"],
    ["c", "Service checks"],
    ["e", "Explorer"],
    ["s", "Settings"],
    ["f", "Fleet"],
  ] as const) {
    await page.locator("body").press("g");
    await page.locator("body").press(key);
    await expect(page.getByRole("heading", { level: 1, name: heading })).toBeVisible();
  }
  await page.keyboard.press("Control+k");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.type("laptop");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/devices/${LAPTOP}$`));
});

for (const [name, path] of [
  ["fleet", "/"],
  ["device", `/devices/${BUILD_RUNNER}`],
  ["alerts", "/alerts?view=all"],
  ["checks", "/checks"],
  ["explorer", "/explorer"],
  ["settings", "/settings"],
] as const) {
  for (const scheme of ["dark", "light"] as const) {
    test(`${name} has no serious accessibility violations (${scheme})`, async ({ page }) => {
      await page.addInitScript((t) => localStorage.setItem("pulse.theme", t), scheme);
      await page.goto(path);
      await expect(page.locator("main h1")).toBeVisible();
      await page.waitForTimeout(1500); // charts and lazy panels settle
      const result = await new AxeBuilder({ page }).analyze();
      const serious = result.violations.filter(
        (v) => v.impact === "serious" || v.impact === "critical",
      );
      expect(
        serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`),
      ).toEqual([]);
    });
  }
}

for (const scheme of ["dark", "light"] as const) {
  test(`the firing alerts link in the status strip stays readable (${scheme})`, async ({
    page,
  }) => {
    // The demo alert fires on a clock, so the firing state is set directly
    // rather than waited for.
    await page.addInitScript((t) => localStorage.setItem("pulse.theme", t), scheme);
    await page.goto("/");
    const link = page.locator(".strip-link");
    await expect(link).toBeVisible();
    await link.evaluate((el) => el.setAttribute("data-alert", "true"));
    const result = await new AxeBuilder({ page })
      .include(".strip")
      .withRules(["color-contrast"])
      .analyze();
    expect(result.violations.map((v) => v.nodes.map((n) => n.target.join(" ")))).toEqual([]);
  });
}

test("on a phone the status strip keeps to two rows and screens fit the width", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const path of [
    "/",
    `/devices/${BUILD_RUNNER}`,
    "/alerts?view=all",
    "/checks",
    "/explorer",
    "/settings",
  ]) {
    await page.goto(path);
    await expect(page.locator("main h1")).toBeVisible();
    const strip = await page.locator(".strip").boundingBox();
    expect(strip?.height, path).toBeLessThanOrEqual(80);
    const overflow = await page
      .locator("html")
      .evaluate((root) => root.scrollWidth - root.clientWidth);
    expect(overflow, path).toBeLessThanOrEqual(0);
    const mainOverflow = await page.locator("main").evaluate((m) => m.scrollWidth - m.clientWidth);
    expect(mainOverflow, path).toBeLessThanOrEqual(0);
  }
});
