import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig } from 'vitest/config'
import { mock } from './mock/plugin.ts'

// `npm run dev` serves the pages with a pretend router. To use a real one:
// ROUTER=https://192.168.10.1 npm run dev
const router = process.env.ROUTER

export default defineConfig({
  plugins: [svelte(), ...(router ? [] : [mock()])],
  server: router ? { proxy: { '/api': { target: router, secure: false } } } : {},
  build: {
    target: 'es2023',
    assetsInlineLimit: 0, // the security policy of the router allows no inline scripts
    modulePreload: { polyfill: false },
    reportCompressedSize: true,
  },
  test: { include: ['tests/unit/**/*.test.ts'], environment: 'node' },
})
