import { defineConfig, devices } from '@playwright/test';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// Every run starts the simulator on a fresh scenario directory, so the
// journey is repeatable. The ports are fixed because opendx's base URL (and so
// every link it delivers to Slack) is built from its address.
const dir = mkdtempSync(join(tmpdir(), 'opendx-sim-'));
const ports = { opendx: 18080, console: 18081, slack: 18082 };

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: 180_000,
  expect: { timeout: 10_000 },
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: `http://localhost:${ports.console}`,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command:
      `go run ./cmd/opendx-sim -quiet -reset -dir ${dir}` +
      ` -addr localhost:${ports.opendx} -console localhost:${ports.console} -slack localhost:${ports.slack}`,
    cwd: '..',
    url: `http://localhost:${ports.console}/api/state`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: 'pipe',
    stderr: 'pipe',
  },
});
