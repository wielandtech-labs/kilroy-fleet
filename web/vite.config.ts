// SPDX-License-Identifier: AGPL-3.0-or-later
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  // The server embeds this folder in its binary.
  build: { outDir: '../server/internal/dashboard/build/dist', emptyOutDir: true },
  server: {
    proxy: { '/api': 'http://127.0.0.1:8080', '/t/': 'http://127.0.0.1:8080' },
    // Tests import files from these folders with `?raw`. Without this, Vite denies such a file when it
    // changed since the last run and the test that imports it did not, as the test then comes from a cache.
    fs: { allow: ['.', '../docs', '../server/internal/verdict'] },
  },
  test: { environment: 'jsdom', include: ['src/**/*.test.{ts,tsx}'], setupFiles: './src/test/setup.ts' },
})
