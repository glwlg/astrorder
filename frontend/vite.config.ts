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
        globIgnores: [
          '**/studio-robots/**',
          '**/assets/elk-*.js',
          '**/assets/mermaid*.js',
          '**/assets/cytoscape*.js',
          '**/assets/katex-*.js',
          '**/assets/xterm-*.js',
          '**/assets/*Diagram-*.js',
          '**/assets/cose-bilkent-*.js',
          '**/assets/dagre-*.js',
          '**/assets/swimlanes-*.js',
          '**/assets/grid-*.js',
          '**/assets/diagram-*.js',
          '**/assets/timeline-definition-*.js',
          '**/assets/render-*.js',
          '**/assets/chunk-*.js',
          '**/assets/BlackboardJsonRender-*.js',
          '**/assets/QrScanPage-*.js',
          '**/assets/PptxViewer-*.js',
          '**/assets/*pptx-renderer*.js',
          '**/assets/*echarts*.js',
        ],
        runtimeCaching: [
          {
            urlPattern: ({ url }) => url.pathname.startsWith('/assets/') && /\.(?:js|css)$/.test(url.pathname),
            handler: 'CacheFirst',
            options: {
              cacheName: 'astrorder-lazy-assets',
              expiration: {
                maxEntries: 256,
                maxAgeSeconds: 30 * 24 * 60 * 60,
              },
            },
          },
        ],
        navigateFallback: '/index.html',
        navigateFallbackDenylist: [
          /^\/api\//,
          /^\/ws\//,
          /^\/health/,
          /^\/studio-robots\//,
          /^\/settings(?:$|[/?])/,
          /^\/im-bridge(?:$|[/?])/,
          /^\/studio(?:$|[/?])/,
          /^\/web-sentinel(?:$|[/?])/,
          /^\/colab-compute(?:$|[/?])/,
          /^\/noosphere\/voice(?:$|[/?])/,
          /^\/ext-page\//,
          /^\/sidecar-preview(?:$|[/?])/,
        ],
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
    chunkSizeWarningLimit: 1600,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: 'vendor-react',
              priority: 50,
              tags: ['$initial'],
              test: /[\\/]node_modules[\\/](react|react-dom|react-router|react-router-dom|scheduler)[\\/]/,
            },
            {
              name: 'vendor-mantine',
              priority: 45,
              tags: ['$initial'],
              test: /[\\/]node_modules[\\/](@mantine[\\/][^\\/]+|@floating-ui[\\/][^\\/]+|react-number-format|react-remove-scroll|react-transition-group|aria-hidden|use-callback-ref|use-sidecar|get-nonce|clsx)[\\/]/,
            },
            {
              name: 'vendor-motion',
              priority: 40,
              tags: ['$initial'],
              test: /[\\/]node_modules[\\/](motion|motion-dom|motion-utils|framer-motion)[\\/]/,
            },
            {
              name: 'vendor-markdown',
              priority: 35,
              tags: ['$initial'],
              test: /[\\/]node_modules[\\/](react-markdown|remark-[^\\/]+|rehype-[^\\/]+|micromark[^\\/]*|mdast-[^\\/]+|hast-[^\\/]+|unist-[^\\/]+|unified|vfile[^\\/]*|property-information|comma-separated-tokens|space-separated-tokens|devlop|decode-named-character-reference|character-entities[^\\/]*|bail|is-plain-obj|trough|zwitch|estree-[^\\/]+|html-url-attributes|trim-lines|ccount|escape-string-regexp|markdown-table|longest-streak)[\\/]/,
            },
            {
              name: 'vendor-core',
              priority: 20,
              tags: ['$initial'],
              test: /[\\/]node_modules[\\/]/,
            },
            {
              name: 'app-shell',
              priority: 10,
              tags: ['$initial'],
              test: /[\\/]src[\\/]/,
            },
          ],
        },
      },
    },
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
