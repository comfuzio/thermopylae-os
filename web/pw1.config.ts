import { defineConfig } from '@playwright/test'
// The built pages, as the router serves them. Uses the installed Chrome.
export default defineConfig({ fullyParallel: true, outputDir: 'test-results/p1',
  testDir: 'tests/browser',
  testMatch: '*.test.ts',
  workers: 1, // they share one pretend router
  reporter: 'list',
  use: { baseURL: 'http://127.0.0.1:5317', channel: process.env.BROWSER_CHANNEL ?? 'chrome', trace: 'retain-on-failure' },
  webServer: { command: 'npx vite preview --port 5317 --strictPort --bypass-lock --host 127.0.0.1', url: 'http://127.0.0.1:5317', reuseExistingServer: false },
})
