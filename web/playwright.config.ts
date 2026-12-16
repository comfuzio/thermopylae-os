import { defineConfig } from '@playwright/test'
// The built pages, as the router serves them. Uses the installed Chrome.
export default defineConfig({
  testDir: 'tests/browser',
  testMatch: '*.test.ts',
  workers: 1, // they share one pretend router
  reporter: 'list',
  use: { baseURL: 'http://127.0.0.1:4173', channel: process.env.BROWSER_CHANNEL ?? 'chrome', trace: 'retain-on-failure' },
  webServer: { command: 'npm run build && npx vite preview --port 4173 --strictPort --host 127.0.0.1', url: 'http://127.0.0.1:4173', reuseExistingServer: false },
})
