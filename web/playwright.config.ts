import { defineConfig } from "@playwright/test"

// Needs SHIPBETA_TEST_DATABASE_URL and a built dashboard. "make e2e" takes care of both.
export default defineConfig({
  testDir: "tests",
  timeout: 40_000,
  forbidOnly: !!process.env.CI,
  workers: 1,
  use: { baseURL: "http://localhost:8099", actionTimeout: 5_000, trace: "retain-on-failure" },
  webServer: {
    command: "go run ./internal/e2eserver",
    cwd: "..",
    url: "http://localhost:8099/healthz",
    gracefulShutdown: { signal: "SIGTERM", timeout: 12_000 },
  },
})
