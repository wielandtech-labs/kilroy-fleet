// SPDX-License-Identifier: AGPL-3.0-or-later
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  // The server embeds this folder in its binary.
  build: { outDir: '../server/internal/dashboard/build/dist', emptyOutDir: true },
  server: { proxy: { '/api': 'http://127.0.0.1:8080', '/t/': 'http://127.0.0.1:8080' } },
  test: { environment: 'jsdom', include: ['src/**/*.test.{ts,tsx}'], setupFiles: './src/test/setup.ts' },
})
