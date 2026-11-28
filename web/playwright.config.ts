import process from "node:process";
import { defineConfig, devices } from "@playwright/test";

const PORT = Number(process.env.TODO_E2E_PORT ?? 8799);
const BASE_URL = `http://127.0.0.1:${PORT}`;
// Clearly test-only. The real server is started with an isolated data dir.
const TEST_TOKEN =
  process.env.TODO_TEST_TOKEN ??
  "e2e-test-token-0123456789abcdef0123456789";

// The test process and the webServer must agree on the token.
process.env.TODO_TEST_TOKEN = TEST_TOKEN;
process.env.TODO_E2E_BASE_URL = BASE_URL;

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: [["list"]],
  use: {
    baseURL: BASE_URL,
    trace: "on-first-retry",
  },
  webServer: {
    command:
      "rm -rf test-results/e2e-data && npm run build && cd .. && go run ./cmd/todo serve",
    url: `${BASE_URL}/api/v1/health`,
    reuseExistingServer: !process.env.CI,
    timeout: 180_000,
    env: {
      TODO_LISTEN: `127.0.0.1:${PORT}`,
      TODO_DATA_DIR: "web/test-results/e2e-data",
      TODO_TOKEN: TEST_TOKEN,
      TODO_LOG_LEVEL: "warn",
    },
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
});
