import { expect, test } from "@playwright/test";

// Visual QA: screenshots of each screen at three viewports in both themes.
// Run with SCREENS=1; images go to test-results/screens for review.
const VIEWPORTS = [
  { name: "1920", width: 1920, height: 1080 },
  { name: "1366", width: 1366, height: 768 },
  { name: "390", width: 390, height: 844 },
];
const THEMES = ["dark", "light"] as const;
const SCREENS = (process.env.SCREEN_PATHS ?? "/").split(",");

test.skip(!process.env.SCREENS, "set SCREENS=1 to capture QA screenshots");

for (const vp of VIEWPORTS) {
  for (const theme of THEMES) {
    for (const path of SCREENS) {
      test(`${path} ${vp.name} ${theme}`, async ({ page }) => {
        await page.setViewportSize({ width: vp.width, height: vp.height });
        await page.addInitScript((t) => localStorage.setItem("pulse.theme", t), theme);
        await page.goto(path);
        await expect(page.locator("main")).toBeVisible();
        await page.waitForTimeout(6500); // let at least one reporting step arrive
        const slug =
          path === "/" ? "fleet" : path.replace(/[^a-z0-9]+/gi, "-").replace(/^-|-$/g, "");
        await page.screenshot({
          path: `test-results/screens/${slug}-${vp.name}-${theme}.png`,
          fullPage: true,
        });
      });
    }
  }
}
