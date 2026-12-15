/// <reference types="vitest/config" />
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

/**
 * `MAIL_WEB_ORIGIN=https://<web-host> npm run dev` borrows /config.json and
 * /api from a deployment, so the dev server signs in against the real pool.
 */
const devOrigin = process.env.MAIL_WEB_ORIGIN
const devProxy = devOrigin
  ? { '/config.json': { target: devOrigin, changeOrigin: true }, '/api': { target: devOrigin, changeOrigin: true } }
  : undefined

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: { proxy: devProxy },
  build: {
    rolldownOptions: {
      output: {
        // Libraries change less often than the app, so keep them in their own
        // long-cached chunks; an app release then downloads only the app chunk.
        codeSplitting: {
          groups: [
            { name: 'amplify', test: /node_modules[\\/](@aws-amplify|aws-amplify|@aws-crypto|@smithy|@aws-sdk)/ },
            { name: 'fluent', test: /node_modules[\\/](@fluentui|@griffel|@floating-ui|tabster|keyborg)/ },
            // The message editor loads only when a message is written (ComposeContext).
            { name: 'editor', test: /node_modules[\\/](@tiptap|prosemirror-|orderedmap|rope-sequence|w3c-keyname|linkifyjs)/ },
            { name: 'vendor', test: /node_modules/ },
          ],
        },
      },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    // userEvent types character by character; long fields under coverage exceed the 5 s default.
    testTimeout: 15_000,
    // Date formatting tests assume the owner's time zone, whatever the machine's.
    env: { TZ: 'Asia/Bangkok' },
    coverage: {
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/main.tsx', 'src/test/**', 'src/**/*.test.{ts,tsx}'],
      thresholds: { lines: 80, statements: 80, functions: 80, branches: 75 },
    },
  },
})
