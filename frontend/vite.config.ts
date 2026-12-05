import react from '@vitejs/plugin-react'
import { existsSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitest/config'
import { VitePWA } from 'vite-plugin-pwa'

const require = createRequire(import.meta.url)
function resolveWorkboxWindowDir(): string | undefined {
  try {
    const pwaPkg = require.resolve('vite-plugin-pwa/package.json')
    return path.dirname(createRequire(pwaPkg).resolve('workbox-window/package.json'))
  } catch {
    return undefined
  }
}
const workboxWindowDir = resolveWorkboxWindowDir()

const backendUrl = process.env.ASTRORDER_BACKEND_URL || 'http://127.0.0.1:30002'
// Optional machine-local host allowlist; never commit private hostnames.
const hostsFile = new URL('./vite.hosts.local.json', import.meta.url)
const allowedHosts: unknown = existsSync(hostsFile) ? JSON.parse(readFileSync(hostsFile, 'utf8')) : []
if (!Array.isArray(allowedHosts) || !allowedHosts.every(host => typeof host === 'string' && host.length > 0)) {
  throw new Error('vite.hosts.local.json must contain an array of hostnames')
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    react(),
    VitePWA({
      disable: process.env.VITEST === 'true' || process.env.ASTRORDER_WAILS === '1',
      registerType: 'autoUpdate',
      injectRegister: false,
      manifest: false,
      filename: 'sw-astrorder.js',
      includeAssets: ['favicon.png', 'favicon.ico', 'apple-touch-icon.png', 'pwa-192.png', 'pwa-512.png'],
      workbox: {
        importScripts: ['sw-notification-events.js'],
        skipWaiting: true,
        clientsClaim: true,
        globPatterns: ['**/*.{js,css,html,ico,png,webp,svg,woff2,webmanifest}'],
        globIgnores: ['**/studio-robots/**'],
        navigateFallback: '/index.html',
        navigateFallbackDenylist: [/^\/api\//, /^\/ws\//, /^\/health/, /^\/studio-robots\//],
        maximumFileSizeToCacheInBytes: 4 * 1024 * 1024,
      },
    }),
  ],
  server: {
    host: '127.0.0.1',
    port: 30001,
    strictPort: true,
    allowedHosts,
    proxy: {
      '/api': backendUrl,
      '/health': backendUrl,
      '/ws': { target: backendUrl.replace(/^http/, 'ws'), ws: true },
    },
  },
  build: {
    outDir: process.env.ASTRORDER_OUT_DIR || 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 3000,
  },
  resolve: process.env.VITEST === 'true'
    ? {
        alias: {
          'react/jsx-runtime': fileURLToPath(new URL('./node_modules/react/jsx-runtime.js', import.meta.url)),
          'react/jsx-dev-runtime': fileURLToPath(new URL('./node_modules/react/jsx-dev-runtime.js', import.meta.url)),
          react: fileURLToPath(new URL('./node_modules/react', import.meta.url)),
          '@mantine/core': fileURLToPath(new URL('./node_modules/@mantine/core', import.meta.url)),
          '@astrorder/sdk': fileURLToPath(new URL('../packages/astrorder-plugin-sdk/index.d.ts', import.meta.url)),
        },
      }
    : workboxWindowDir
      ? { alias: { 'workbox-window': workboxWindowDir } }
      : undefined,
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.{test,spec}.{ts,tsx}', 'tests/**/*.{test,spec}.{ts,tsx}'],
    exclude: ['**/node_modules/**', '**/dist/**'],
  },
})
