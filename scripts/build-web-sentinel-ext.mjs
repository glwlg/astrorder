#!/usr/bin/env node
/**
 * Builds the Chrome / Edge Manifest V3 extension `extensions/web-sentinel/`
 * into `extensions/web-sentinel/dist/` using Vite from `frontend/node_modules`,
 * and validates manifest.json + icon assets + MV3 bundle integrity.
 */
import { cpSync, existsSync, mkdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const scriptDir = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(scriptDir, '..')
const extRoot = path.join(repoRoot, 'extensions', 'web-sentinel')
const distDir = path.join(extRoot, 'dist')

export const WEB_SENTINEL_EXT_REQUIRED_FILES = [
  'manifest.json',
  'background/service-worker.js',
  'content/content.js',
  'content/network-hook.js',
  'offscreen/offscreen.html',
  'offscreen/offscreen.js',
  'sidepanel/index.html',
  'sidepanel/sidepanel.js',
  'sidepanel/sidepanel.css',
  'icons/icon-16.png',
  'icons/icon-32.png',
  'icons/icon-48.png',
  'icons/icon-128.png',
]

export function verifyWebSentinelExtDist(targetDistDir = distDir) {
  if (!targetDistDir || !existsSync(targetDistDir)) {
    throw new Error(`Web Sentinel extension dist directory does not exist: ${targetDistDir}`)
  }
  const manifestPath = path.join(targetDistDir, 'manifest.json')
  if (!existsSync(manifestPath)) {
    throw new Error(`Missing built extension manifest: ${manifestPath}`)
  }
  const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'))
  if (manifest.manifest_version !== 3) {
    throw new Error('Manifest must be manifest_version 3')
  }
  if (manifest.action?.default_popup) {
    throw new Error('action.default_popup conflicts with sidePanel openPanelOnActionClick')
  }

  const files = {}
  for (const rel of WEB_SENTINEL_EXT_REQUIRED_FILES) {
    const full = path.join(targetDistDir, ...rel.split('/'))
    if (!existsSync(full)) {
      throw new Error(`Missing built extension asset: ${rel}`)
    }
    const sz = statSync(full).size
    if (sz === 0) {
      throw new Error(`Empty built extension asset: ${rel}`)
    }
    files[rel] = sz
  }

  // Verify exact PNG pixel dimensions for all declared icons
  for (const size of [16, 32, 48, 128]) {
    const png = readFileSync(path.join(targetDistDir, 'icons', `icon-${size}.png`))
    if (png.length < 24) {
      throw new Error(`icon-${size}.png is truncated (${png.length} bytes)`)
    }
    const width = png.readUInt32BE(16)
    const height = png.readUInt32BE(20)
    if (width !== size || height !== size) {
      throw new Error(`icon-${size}.png has dimensions ${width}x${height}, expected ${size}x${size}`)
    }
  }

  return {
    ok: true,
    distDir: targetDistDir,
    version: manifest.version || '',
    fileCount: WEB_SENTINEL_EXT_REQUIRED_FILES.length,
    files,
  }
}

export async function buildWebSentinelExt() {
  const viteEntry = path.join(repoRoot, 'frontend', 'node_modules', 'vite', 'dist', 'node', 'index.js')
  const reactPluginEntry = path.join(
    repoRoot,
    'frontend',
    'node_modules',
    '@vitejs',
    'plugin-react',
    'dist',
    'index.js',
  )

  if (!existsSync(viteEntry)) {
    throw new Error(`Vite not found at ${viteEntry}. Run npm install in frontend/ first.`)
  }

  const { build } = await import(pathToFileURL(viteEntry).href)
  const reactPluginMod = existsSync(reactPluginEntry)
    ? await import(pathToFileURL(reactPluginEntry).href)
    : null
  const reactPlugin = reactPluginMod?.default || null

  rmSync(distDir, { recursive: true, force: true })
  mkdirSync(distDir, { recursive: true })

  const resolveAlias = {
    react: path.join(repoRoot, 'frontend', 'node_modules', 'react'),
    'react-dom': path.join(repoRoot, 'frontend', 'node_modules', 'react-dom'),
    'react/jsx-runtime': path.join(repoRoot, 'frontend', 'node_modules', 'react', 'jsx-runtime.js'),
  }

  async function bundleScript({ name, entry, outSubdir, fileName, format }) {
    await build({
      configFile: false,
      root: extRoot,
      logLevel: 'warn',
      resolve: { alias: resolveAlias },
      define: {
        'process.env.NODE_ENV': JSON.stringify('production'),
      },
      build: {
        outDir: path.join(distDir, outSubdir),
        emptyOutDir: false,
        minify: true,
        sourcemap: false,
        target: 'chrome120',
        lib: {
          entry: path.join(extRoot, entry),
          name,
          formats: [format],
          fileName: () => fileName,
        },
        rollupOptions: {
          output: {
            codeSplitting: false,
          },
        },
      },
    })
  }

  // 1. Background Service Worker (ESM)
  await bundleScript({
    name: 'WebSentinelSW',
    entry: 'src/background/service-worker.ts',
    outSubdir: 'background',
    fileName: 'service-worker.js',
    format: 'es',
  })

  // 2. Content script (isolated world, self-contained IIFE)
  await bundleScript({
    name: 'WebSentinelContent',
    entry: 'src/content/content.ts',
    outSubdir: 'content',
    fileName: 'content.js',
    format: 'iife',
  })

  // 3. MAIN-world network hook (self-contained IIFE)
  await bundleScript({
    name: 'WebSentinelNetHook',
    entry: 'src/content/network-hook.ts',
    outSubdir: 'content',
    fileName: 'network-hook.js',
    format: 'iife',
  })

  // 4. Offscreen DOMParser script (ESM) + HTML
  await bundleScript({
    name: 'WebSentinelOffscreen',
    entry: 'src/offscreen/offscreen.ts',
    outSubdir: 'offscreen',
    fileName: 'offscreen.js',
    format: 'es',
  })
  cpSync(path.join(extRoot, 'src', 'offscreen', 'offscreen.html'), path.join(distDir, 'offscreen', 'offscreen.html'))

  // 5. Side Panel React App (ESM + CSS + HTML)
  await build({
    configFile: false,
    root: extRoot,
    logLevel: 'warn',
    plugins: reactPlugin ? [reactPlugin()] : [],
    resolve: { alias: resolveAlias },
    define: {
      'process.env.NODE_ENV': JSON.stringify('production'),
    },
    build: {
      outDir: path.join(distDir, 'sidepanel'),
      emptyOutDir: false,
      minify: true,
      sourcemap: false,
      target: 'chrome120',
      cssCodeSplit: false,
      lib: {
        entry: path.join(extRoot, 'src', 'sidepanel', 'main.tsx'),
        formats: ['es'],
        fileName: () => 'sidepanel.js',
        cssFileName: 'sidepanel',
      },
      rollupOptions: {
        output: {
          codeSplitting: false,
          assetFileNames: (assetInfo) => {
            if (assetInfo.name && assetInfo.name.endsWith('.css')) return 'sidepanel.css'
            return 'assets/[name][extname]'
          },
        },
      },
    },
  })
  cpSync(path.join(extRoot, 'src', 'sidepanel', 'index.html'), path.join(distDir, 'sidepanel', 'index.html'))

  // 6. Copy manifest.json & icons
  cpSync(path.join(extRoot, 'manifest.json'), path.join(distDir, 'manifest.json'))
  cpSync(path.join(extRoot, 'icons'), path.join(distDir, 'icons'), { recursive: true })

  // 7. Integrity & MV3 Checklist Verification
  return verifyWebSentinelExtDist(distDir)
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const result = await buildWebSentinelExt()
  console.log(JSON.stringify(result, null, 2))
}
