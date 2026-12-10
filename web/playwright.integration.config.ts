import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: './integration',
  outputDir: './integration-results',
  timeout: 120_000,
  workers: 1,
  use: {
    baseURL: 'http://127.0.0.1:18080',
    browserName: 'chromium',
    viewport: { width: 1440, height: 960 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
});
