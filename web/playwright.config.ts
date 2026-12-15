import { defineConfig, devices } from "@playwright/test";
import { DEMO_STATE } from "./e2e/global-setup";

// End-to-end tests run against `pulse-server demo` (synthetic data only) on
// port 4322. Set PULSE_E2E_URL to test a server that is already running.
const external = process.env.PULSE_E2E_URL;
const baseURL = external ?? "http://127.0.0.1:4322";

export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/global-setup.ts",
  outputDir: "./test-results/output",
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  // On CI, failures also become annotations on the workflow run.
  reporter: process.env.CI ? [["github"], ["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL,
    trace: "retain-on-failure",
    storageState: DEMO_STATE,
    colorScheme: "dark",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"], viewport: { width: 1366, height: 768 } },
    },
  ],
  webServer: external
    ? undefined
    : {
        // The dashboard must be built first (npm run build) so it is embedded.
        command: "go run ./cmd/server demo",
        cwd: "..",
        url: baseURL + "/health/ready",
        timeout: 180_000,
        reuseExistingServer: !process.env.CI,
        env: {
          APP_PORT: "4322",
          DATA_DIR: "./web/test-results/e2e-data",
          LOG_LEVEL: "warn",
        },
      },
});
