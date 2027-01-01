import type { PluginOptions } from '@grafana/plugin-e2e';
import { defineConfig } from '@playwright/test';
import { join } from 'node:path';

// The installed Playwright uses this switch to suppress the automatic failure page snapshot.
process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1';

export default defineConfig<PluginOptions>({
  testDir: './tests/entra',
  testMatch: 'currentUser.spec.ts',
  workers: 1,
  retries: 0,
  forbidOnly: true,
  timeout: 10 * 60_000,
  reporter: [['list', { printSteps: true }]],
  captureGitInfo: { commit: false, diff: false },
  outputDir: join(process.env.TMPDIR || '/dev/shm', 'azure-monitor-entra-results'),
  preserveOutput: 'never',
  use: {
    baseURL: 'http://localhost:3300',
    provisioningRootDir: './tests/entra/provisioning',
    browserName: 'chromium',
    headless: false,
    viewport: { width: 1440, height: 900 },
    trace: 'off',
    screenshot: 'off',
    video: 'off',
    acceptDownloads: false,
  },
});
