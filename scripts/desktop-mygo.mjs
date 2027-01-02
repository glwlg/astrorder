import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, existsSync, mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { brotliCompressSync, constants as zlibConstants, gzipSync } from 'node:zlib'
import {
  assertDesktopCheckOutput,
  assertPeExecutable,
  isWindowsHost,
  runDesktopCheckOnWindows,
} from './verify-local-release.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const mygoDir = path.join(root, 'astrorder-mygo')
const distDir = path.join(mygoDir, 'dist')
const wailsAssetsDir = path.join(root, 'desktop-wails', 'assets')
const windows = process.platform === 'win32'
const macos = process.platform === 'darwin'

function readAppVersion() {
  if (process.env.ASTRORDER_VERSION?.trim()) return process.env.ASTRORDER_VERSION.trim()
  const versionFile = path.join(root, 'VERSION')
  if (existsSync(versionFile)) return readFileSync(versionFile, 'utf8').trim()
  return '0.1.0-dev'
}

function readGitCommit() {
  if (process.env.ASTRORDER_COMMIT?.trim()) return process.env.ASTRORDER_COMMIT.trim()
  const res = spawnSync('git', ['-C', root, 'rev-parse', '--short', 'HEAD'], {
    encoding: 'utf8',
    windowsHide: true,
  })
  return res.status === 0 && res.stdout.trim() ? res.stdout.trim() : 'unknown'
}

function run(exe, args, cwd = mygoDir, extra = {}) {
  const result = spawnSync(exe, args, {
    cwd,
    env: process.env,
    stdio: 'inherit',
    windowsHide: true,
    ...extra,
  })
  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new Error(`${path.basename(exe)} ${args.join(' ')} exited ${result.status}`)
  }
  return result
}

function findWails3Tool() {
  const candidates = []
  if (windows) {
    candidates.push(path.join(root, '.tools', 'wails', 'bin', 'wails3.exe'))
  } else {
    candidates.push(path.join(os.homedir(), '.local', 'bin', 'wails3'))
    candidates.push('wails3')
  }
  for (const cand of candidates) {
    if (cand !== 'wails3' && !existsSync(cand)) continue
    const probe = spawnSync(cand, ['version'], { encoding: 'utf8', windowsHide: true })
    if (!probe.error && probe.status === 0) return cand
  }
  return ''
}

function ensureWindowsSyso() {
  const sysoPath = path.join(mygoDir, 'rsrc_windows_amd64.syso')
  const iconPath = path.join(wailsAssetsDir, 'app.ico')
  const manifestPath = path.join(wailsAssetsDir, 'windows.manifest')
  const wailsTool = findWails3Tool()

  if (wailsTool && existsSync(iconPath) && existsSync(manifestPath)) {
    run(
      wailsTool,
      [
        'generate',
        'syso',
        '-arch',
        'amd64',
        '-icon',
        iconPath,
        '-manifest',
        manifestPath,
        '-out',
        sysoPath,
      ],
      mygoDir,
    )
    return sysoPath
  }

  if (existsSync(sysoPath)) {
    return sysoPath
  }

  const wailsSyso = path.join(root, 'desktop-wails', 'rsrc_windows_amd64.syso')
  if (existsSync(wailsSyso)) {
    copyFileSync(wailsSyso, sysoPath)
    return sysoPath
  }

  throw new Error(
    `Missing Windows resource file ${sysoPath} and neither wails3 nor desktop-wails/rsrc_windows_amd64.syso is available`,
  )
}

function buildLdflags({ packaged, appVersion, appCommit, appBuildDate, isWindowsTarget }) {
  const parts = []
  if (isWindowsTarget) {
    parts.push('-H=windowsgui')
  }
  if (packaged) {
    parts.push('-s', '-w')
    parts.push('-X main.defaultPackaged=true')
    parts.push('-X github.com/egoist/mygo.production=1')
    parts.push('-X github.com/egoist/mygo.packageName=Astrorder')
    parts.push(`-X github.com/egoist/mygo.packageVersion=${appVersion}`)
    parts.push('-X github.com/egoist/mygo.packageIdentifier=dev.astrorder.mygo')
  } else {
    parts.push('-X main.defaultPackaged=false')
  }
  parts.push(`-X main.appVersion=${appVersion}`)
  parts.push(`-X main.appCommit=${appCommit}`)
  parts.push(`-X main.appBuildDate=${appBuildDate}`)
  return parts.join(' ')
}

function parseCliArgs(argv) {
  const first = argv[0] || 'check'
  const action = first === '-h' || first === '--help' || first === 'help' ? 'help' : first
  const pure = argv.includes('--pure')
  let cliOS = ''
  let cliArch = ''
  for (let i = 1; i < argv.length; i++) {
    if (argv[i] === '--os') cliOS = argv[++i] || ''
    else if (argv[i] === '--arch') cliArch = argv[++i] || ''
  }
  return { action, pure, cliOS, cliArch }
}

const GHOSTTY_FALLBACK_MANIFEST = {
  'windows-amd64': {
    name: 'ghostty-vt.dll',
    sha256: '53e8e2dd979702e8f2c48107af19be5a76efc2e88eb7cf1097218e899665da41',
    url: 'https://github.com/egoist/mygo/releases/download/libghostty-vt-befcdfd2c3a1/libghostty-vt-windows-amd64.dll',
  },
}

function getUserCacheDir() {
  if (process.platform === 'win32') {
    return process.env.LOCALAPPDATA || path.join(os.homedir(), 'AppData', 'Local')
  }
  if (process.platform === 'darwin') {
    return path.join(os.homedir(), 'Library', 'Caches')
  }
  return process.env.XDG_CACHE_HOME || path.join(os.homedir(), '.cache')
}

export function readGhosttyManifestEntry(goos, goarch) {
  const target = `${goos}-${goarch}`
  let manifestPath = ''
  const modRes = spawnSync('go', ['list', '-m', '-f', '{{.Dir}}', 'github.com/egoist/mygo'], {
    cwd: mygoDir,
    env: process.env,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  })
  if (!modRes.error && modRes.status === 0 && modRes.stdout.trim()) {
    const candidate = path.join(modRes.stdout.trim(), 'plugins', 'terminal', 'mygo-plugin.json')
    if (existsSync(candidate)) {
      manifestPath = candidate
    }
  }

  if (manifestPath) {
    const parsed = JSON.parse(readFileSync(manifestPath, 'utf8'))
    const libs = Array.isArray(parsed?.libraries) ? parsed.libraries : []
    const ghosttyLib = libs.find((item) => item?.name === 'libghostty-vt')
    const fileEntry = ghosttyLib?.files?.[target]
    if (fileEntry?.name && fileEntry?.sha256 && fileEntry?.url) {
      return {
        target,
        name: String(fileEntry.name),
        sha256: String(fileEntry.sha256).toLowerCase(),
        url: String(fileEntry.url),
        manifestPath,
      }
    }
  }

  const fallback = GHOSTTY_FALLBACK_MANIFEST[target]
  if (fallback) {
    return { target, ...fallback, manifestPath: manifestPath || null }
  }
  throw new Error(`libghostty-vt manifest has no entry for target ${target}`)
}

function hasVerifiedSha256(filePath, expectedSha) {
  if (!filePath || !existsSync(filePath)) return false
  const st = statSync(filePath)
  if (!st.isFile() || st.size === 0) return false
  return sha256OfFile(filePath).toLowerCase() === expectedSha.toLowerCase()
}

function atomicWriteVerifiedFile(targetPath, data, expectedSha) {
  const actualSha = createHash('sha256').update(data).digest('hex').toLowerCase()
  if (actualSha !== expectedSha.toLowerCase()) {
    throw new Error(`SHA-256 mismatch writing ${path.basename(targetPath)}: got ${actualSha}, expected ${expectedSha}`)
  }
  mkdirSync(path.dirname(targetPath), { recursive: true })
  const tmpPath = `${targetPath}.tmp-${process.pid}-${Date.now()}`
  try {
    writeFileSync(tmpPath, data)
    renameSync(tmpPath, targetPath)
  } finally {
    if (existsSync(tmpPath)) {
      rmSync(tmpPath, { force: true })
    }
  }
}

function atomicCopyVerifiedFile(srcPath, targetPath, expectedSha) {
  if (path.resolve(srcPath) === path.resolve(targetPath)) return
  mkdirSync(path.dirname(targetPath), { recursive: true })
  const tmpPath = `${targetPath}.tmp-${process.pid}-${Date.now()}`
  try {
    copyFileSync(srcPath, tmpPath)
    const actualSha = sha256OfFile(tmpPath).toLowerCase()
    if (actualSha !== expectedSha.toLowerCase()) {
      throw new Error(`SHA-256 mismatch copying ${path.basename(targetPath)}: got ${actualSha}, expected ${expectedSha}`)
    }
    renameSync(tmpPath, targetPath)
  } finally {
    if (existsSync(tmpPath)) {
      rmSync(tmpPath, { force: true })
    }
  }
}

export async function ensureGhosttyNativeLib(
  goos,
  goarch,
  destDir = distDir,
  { allowMissingOffline = false, manifestEntry = null, cacheBaseDir = '', fetchImpl = fetch } = {},
) {
  const entry = manifestEntry || readGhosttyManifestEntry(goos, goarch)
  const expectedSha = entry.sha256.toLowerCase()
  const resolvedCacheBase = cacheBaseDir || getUserCacheDir()
  const primaryCachePath = path.join(resolvedCacheBase, 'mygo', 'natives', expectedSha, entry.name)
  const homeCachePath = cacheBaseDir
    ? primaryCachePath
    : path.join(os.homedir(), '.cache', 'mygo', 'natives', expectedSha, entry.name)
  const destPath = destDir ? path.join(destDir, entry.name) : ''
  const defaultDistPath = path.join(distDir, entry.name)

  // 1. Offline check: already present & verified at destination.
  if (destPath && hasVerifiedSha256(destPath, expectedSha)) {
    try {
      if (!hasVerifiedSha256(primaryCachePath, expectedSha)) {
        atomicCopyVerifiedFile(destPath, primaryCachePath, expectedSha)
      }
    } catch {
      // Best-effort cache seed; destination is already verified.
    }
    return {
      ok: true,
      available: true,
      source: 'dest-cached',
      target: entry.target,
      name: entry.name,
      path: destPath,
      cachePath: primaryCachePath,
      sha256: expectedSha,
      size: statSync(destPath).size,
      url: entry.url,
    }
  }

  // 2. Offline check: cached in user mygo natives cache or astrorder-mygo/dist.
  const localCandidates = []
  for (const cand of [primaryCachePath, homeCachePath, defaultDistPath, process.env.MYGO_GHOSTTY_VT?.trim()]) {
    if (cand && !localCandidates.includes(cand)) {
      localCandidates.push(cand)
    }
  }
  for (const cand of localCandidates) {
    if (hasVerifiedSha256(cand, expectedSha)) {
      if (destPath) {
        atomicCopyVerifiedFile(cand, destPath, expectedSha)
      }
      try {
        if (!hasVerifiedSha256(primaryCachePath, expectedSha)) {
          atomicCopyVerifiedFile(cand, primaryCachePath, expectedSha)
        }
      } catch {
        // Best-effort cache sync.
      }
      const finalPath = destPath || cand
      return {
        ok: true,
        available: true,
        source: 'local-cache',
        target: entry.target,
        name: entry.name,
        path: finalPath,
        cachePath: primaryCachePath,
        sha256: expectedSha,
        size: statSync(finalPath).size,
        url: entry.url,
      }
    }
    if (cand !== process.env.MYGO_GHOSTTY_VT?.trim() && existsSync(cand) && statSync(cand).isFile()) {
      console.warn(`[desktop-mygo] Ignoring ${cand}: SHA-256 mismatch (expected ${expectedSha})`)
    }
  }

  // 3. Download when online, verify exact SHA-256, save to cache and destDir.
  try {
    const resp = await fetchImpl(entry.url, {
      redirect: 'follow',
      signal: AbortSignal.timeout(60_000),
    })
    if (!resp.ok) {
      throw new Error(`HTTP ${resp.status} ${resp.statusText}`)
    }
    const buf = Buffer.from(await resp.arrayBuffer())
    const actualSha = createHash('sha256').update(buf).digest('hex').toLowerCase()
    if (actualSha !== expectedSha) {
      throw new Error(`Downloaded ${entry.name} SHA-256 mismatch: got ${actualSha}, expected ${expectedSha}`)
    }
    atomicWriteVerifiedFile(primaryCachePath, buf, expectedSha)
    if (destPath) {
      atomicWriteVerifiedFile(destPath, buf, expectedSha)
    }
    const finalPath = destPath || primaryCachePath
    return {
      ok: true,
      available: true,
      source: 'downloaded',
      target: entry.target,
      name: entry.name,
      path: finalPath,
      cachePath: primaryCachePath,
      sha256: expectedSha,
      size: buf.length,
      url: entry.url,
    }
  } catch (err) {
    const detail = [
      `Unable to obtain ${entry.name} (${entry.target}): ${err?.message || err}`,
      `  URL:    ${entry.url}`,
      `  SHA256: ${expectedSha}`,
      `  Dest:   ${destPath || primaryCachePath}`,
      `  Cache:  ${primaryCachePath}`,
      `Run "node scripts/desktop-mygo.mjs fetch-ghostty" when online, or place the verified file in Dest/Cache.`,
    ].join('\n')
    if (allowMissingOffline) {
      console.warn(`[desktop-mygo] WARNING: ${detail}`)
      return {
        ok: false,
        available: false,
        source: 'missing-offline',
        target: entry.target,
        name: entry.name,
        expectedPath: destPath || primaryCachePath,
        cachePath: primaryCachePath,
        sha256: expectedSha,
        url: entry.url,
        warning: err?.message || String(err),
      }
    }
    throw new Error(detail)
  }
}

function printUsage() {
  console.log(`Usage: node scripts/desktop-mygo.mjs <command> [options]

Commands:
  build             Build dev MyGo desktop binary into astrorder-mygo/dist/
  build-packaged    Build packaged MyGo desktop binary and bundle ghostty-vt native library
  build-wasm        Build self-contained MyGo WebAssembly bundle into astrorder-mygo/dist/web/
  fetch-ghostty     Fetch & SHA-256 verify libghostty-vt native library into cache and dist/
  check             Run go vet/test/wasm build checks and inspect packaged binary if present
  --help, -h, help  Show this usage help

Options:
  --pure            Build with -tags mygo_nowebview
  --os <goos>       Override target OS for fetch-ghostty (default: ${targetOS})
  --arch <goarch>   Override target arch for fetch-ghostty (default: ${targetArch})`)
}

const { action, pure, cliOS, cliArch } = parseCliArgs(process.argv.slice(2))
const appVersion = readAppVersion()
const appCommit = readGitCommit()
const appBuildDate =
  process.env.ASTRORDER_BUILD_DATE?.trim() || new Date().toISOString().replace(/\.\d+Z$/, 'Z')

const targetOS = process.env.ASTRORDER_GOOS?.trim() || (macos ? 'darwin' : 'windows')
const targetArch =
  process.env.ASTRORDER_GOARCH?.trim() ||
  (targetOS === 'darwin' ? (process.arch === 'arm64' ? 'arm64' : 'amd64') : 'amd64')
const isWindowsTarget = targetOS === 'windows'

const buildEnv = {
  ...process.env,
  GOOS: targetOS,
  GOARCH: targetArch,
  CGO_ENABLED: targetOS === 'darwin' ? '1' : '0',
}

const devOutput = path.join(distDir, isWindowsTarget ? 'astrorder-desktop-dev.exe' : 'astrorder-desktop-dev')
const packagedOutput = path.join(distDir, isWindowsTarget ? 'Astrorder.exe' : 'Astrorder')

async function compileDesktop({ packaged, outPath }) {
  mkdirSync(distDir, { recursive: true })
  if (isWindowsTarget) {
    ensureWindowsSyso()
  }
  const ldflags = buildLdflags({
    packaged,
    appVersion,
    appCommit,
    appBuildDate,
    isWindowsTarget,
  })
  const args = ['build', '-trimpath']
  if (pure) {
    args.push('-tags', 'mygo_nowebview')
  }
  args.push('-ldflags', ldflags, '-o', outPath, '.')
  run('go', args, mygoDir, { env: buildEnv })

  let fileInfo = null
  if (isWindowsTarget) {
    fileInfo = assertPeExecutable(outPath, packaged ? 'Packaged MyGo desktop binary' : 'Dev MyGo desktop binary')
  }

  let ghosttyNativeLib = null
  if (packaged) {
    const ghosttyOS = isWindowsTarget ? 'windows' : targetOS
    const ghosttyArch = isWindowsTarget ? 'amd64' : targetArch
    ghosttyNativeLib = await ensureGhosttyNativeLib(ghosttyOS, ghosttyArch, distDir, {
      allowMissingOffline: true,
    })
  }

  const summary = {
    ok: true,
    framework: 'mygo',
    mode: packaged ? 'packaged' : 'dev',
    pure,
    target: `${targetOS}/${targetArch}`,
    version: appVersion,
    commit: appCommit,
    buildDate: appBuildDate,
    path: outPath,
    size: fileInfo?.size,
    sha256: fileInfo?.sha256,
    ...(ghosttyNativeLib ? { ghosttyNativeLib } : {}),
  }
  console.log(JSON.stringify(summary, null, 2))
}

function findWasmExecJs() {
  const res = spawnSync('go', ['env', 'GOROOT'], {
    cwd: mygoDir,
    env: process.env,
    encoding: 'utf8',
    windowsHide: true,
  })
  if (res.error) throw res.error
  if (res.status !== 0 || !res.stdout.trim()) {
    throw new Error(`Failed to resolve GOROOT via 'go env GOROOT' (exit ${res.status})`)
  }
  const goroot = res.stdout.trim()
  const candidates = [
    path.join(goroot, 'lib', 'wasm', 'wasm_exec.js'),
    path.join(goroot, 'misc', 'wasm', 'wasm_exec.js'),
  ]
  for (const cand of candidates) {
    if (existsSync(cand)) return cand
  }
  throw new Error(`Could not find wasm_exec.js in ${candidates.join(' or ')}`)
}

function sha256OfFile(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

function buildWasmIndexHtml({ appVersion: ver, hasIcon, wasmVersion = '', wasmRawBytes = 0 }) {
  const safeVersion = String(ver || '0.1.0-dev').replace(/[<>&"']/g, '')
  const safeWasmVer = String(wasmVersion || '').replace(/[^a-zA-Z0-9._-]/g, '')
  const verQuery = safeWasmVer ? `?v=${safeWasmVer}` : ''
  const safeRawBytes = Number.isFinite(wasmRawBytes) && wasmRawBytes > 0 ? Math.floor(wasmRawBytes) : 0
  const iconTag = hasIcon ? '    <link rel="icon" type="image/png" href="/icon.png" />\n' : ''
  return `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover" />
    <title>星序 · Astrorder</title>
${iconTag}    <style>
      :root {
        color-scheme: light dark;
        --bg: #F5F4F0;
        --surface: #FFFFFF;
        --well: #F0EEE8;
        --border: #E2DFD7;
        --ink: #1C1917;
        --muted: #78716C;
        --accent: #E85D04;
        --danger: #B91C1C;
        --danger-border: rgba(185, 28, 28, 0.35);
      }
      @media (prefers-color-scheme: dark) {
        :root {
          --bg: #131416;
          --surface: #1B1C20;
          --well: #141519;
          --border: #2A2C31;
          --ink: #ECEBE7;
          --muted: #9A9893;
          --accent: #F97316;
          --danger: #F87171;
          --danger-border: rgba(248, 113, 113, 0.35);
        }
      }
      * { box-sizing: border-box; }
      html, body {
        margin: 0;
        width: 100%;
        height: 100%;
        overflow: hidden;
        background: var(--bg);
        color: var(--ink);
        font: 13px/1.5 system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
        -webkit-font-smoothing: antialiased;
      }
      #astrorder-boot {
        position: fixed;
        inset: 0;
        display: flex;
        align-items: center;
        justify-content: center;
        padding: 24px;
        background: var(--bg);
      }
      .boot-card {
        width: min(380px, 100%);
        padding: 24px 26px;
        border-radius: 12px;
        background: var(--surface);
        border: 1px solid var(--border);
        display: flex;
        flex-direction: column;
        gap: 14px;
      }
      .boot-head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 12px;
      }
      .boot-brand {
        display: flex;
        align-items: center;
        gap: 10px;
        font-weight: 600;
        font-size: 14.5px;
        letter-spacing: 0.01em;
      }
      .boot-dot {
        width: 8px;
        height: 8px;
        border-radius: 50%;
        background: var(--accent);
        flex-shrink: 0;
      }
      .boot-meta {
        font: 11px/1 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        color: var(--muted);
      }
      .boot-status {
        display: flex;
        align-items: center;
        gap: 10px;
        color: var(--muted);
        font-size: 12.5px;
      }
      .spinner {
        width: 18px;
        height: 18px;
        flex-shrink: 0;
        animation: spin 1s steps(12) infinite;
      }
      .spinner line {
        stroke: currentColor;
        stroke-width: 2;
        stroke-linecap: round;
      }
      @keyframes spin { to { transform: rotate(360deg); } }
      .auth-form {
        display: none;
        flex-direction: column;
        gap: 10px;
      }
      .auth-hint {
        margin: 0;
        font-size: 12px;
        color: var(--muted);
        line-height: 1.5;
      }
      .auth-input {
        width: 100%;
        height: 36px;
        padding: 0 11px;
        border-radius: 8px;
        border: 1px solid var(--border);
        background: var(--well);
        color: var(--ink);
        font: 13px/1.4 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        outline: none;
      }
      .auth-input:focus {
        border-color: var(--accent);
      }
      .auth-err {
        display: none;
        margin: 0;
        font-size: 12px;
        color: var(--danger);
      }
      .auth-err.visible {
        display: block;
      }
      .auth-submit {
        height: 36px;
        padding: 0 14px;
        border-radius: 8px;
        border: none;
        background: var(--accent);
        color: #FFFFFF;
        font: 600 13px/1 inherit;
        cursor: pointer;
      }
      .auth-submit:disabled {
        opacity: 0.55;
        cursor: not-allowed;
      }
      .boot-error {
        display: none;
        margin: 0;
        padding: 10px 12px;
        border-radius: 6px;
        border: 1px solid var(--danger-border);
        color: var(--danger);
        font: 12px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        white-space: pre-wrap;
        word-break: break-word;
      }
      .boot-retry {
        display: none;
        align-self: flex-start;
        padding: 6px 12px;
        border-radius: 6px;
        border: 1px solid var(--border);
        background: transparent;
        color: var(--ink);
        font: 500 12px/1.2 inherit;
        cursor: pointer;
      }
      .boot-retry:hover { border-color: var(--muted); }
      .boot-progress {
        display: none;
        width: 100%;
        height: 4px;
        border-radius: 999px;
        background: var(--well);
        overflow: hidden;
      }
      .boot-progress.visible { display: block; }
      .boot-progress-fill {
        width: 0%;
        height: 100%;
        border-radius: 999px;
        background: var(--accent);
        transition: width 120ms ease-out;
      }
      .is-auth .boot-status,
      .is-auth .boot-progress { display: none; }
      .is-auth .auth-form { display: flex; }
      .is-error .boot-status,
      .is-error .boot-progress { display: none; }
      .is-error .auth-form { display: none; }
      .is-error .boot-error,
      .is-error .boot-retry { display: block; }
    </style>
  </head>
  <body>
    <main id="astrorder-boot" aria-live="polite">
      <section class="boot-card" id="boot-card">
        <div class="boot-head">
          <div class="boot-brand">
            <span class="boot-dot" aria-hidden="true"></span>
            <span>星序 · Astrorder</span>
          </div>
          <span class="boot-meta">Web · ${safeVersion}</span>
        </div>
        <div class="boot-status">
          <svg class="spinner" viewBox="0 0 24 24" role="progressbar" aria-label="Loading">
            <g transform="translate(12 12)">
              <line y1="-5.5" y2="-10" opacity="1.00" transform="rotate(0)" />
              <line y1="-5.5" y2="-10" opacity="0.92" transform="rotate(-30)" />
              <line y1="-5.5" y2="-10" opacity="0.84" transform="rotate(-60)" />
              <line y1="-5.5" y2="-10" opacity="0.76" transform="rotate(-90)" />
              <line y1="-5.5" y2="-10" opacity="0.68" transform="rotate(-120)" />
              <line y1="-5.5" y2="-10" opacity="0.60" transform="rotate(-150)" />
              <line y1="-5.5" y2="-10" opacity="0.52" transform="rotate(-180)" />
              <line y1="-5.5" y2="-10" opacity="0.44" transform="rotate(-210)" />
              <line y1="-5.5" y2="-10" opacity="0.36" transform="rotate(-240)" />
              <line y1="-5.5" y2="-10" opacity="0.28" transform="rotate(-270)" />
              <line y1="-5.5" y2="-10" opacity="0.20" transform="rotate(-300)" />
              <line y1="-5.5" y2="-10" opacity="0.20" transform="rotate(-330)" />
            </g>
          </svg>
          <span id="boot-label">正在验证会话并加载星序工作台…</span>
        </div>
        <div class="boot-progress" id="boot-progress" aria-hidden="true">
          <div class="boot-progress-fill" id="boot-progress-fill"></div>
        </div>
        <form class="auth-form" id="auth-form">
          <p class="auth-hint">请输入访问口令登录星序工作台（可在桌面端托盘菜单「复制访问令牌」获取）。</p>
          <input class="auth-input" id="auth-token" type="password" autocomplete="current-password" placeholder="粘贴访问令牌…" required />
          <p class="auth-err" id="auth-err"></p>
          <button class="auth-submit" id="auth-submit" type="submit">进入工作台</button>
        </form>
        <pre class="boot-error" id="boot-error"></pre>
        <button class="boot-retry" id="boot-retry" type="button" onclick="location.reload()">重新加载</button>
      </section>
    </main>
    <script src="/wasm_exec.js${verQuery}"></script>
    <script>
      (function () {
        // Proactively clean up any legacy Workbox PWA Service Worker from older releases
        // so navigateFallback('/index.html') can never hijack ?embed=1 routes into recursion.
        async function cleanupLegacyServiceWorkers() {
          try {
            if ("serviceWorker" in navigator) {
              const regs = await navigator.serviceWorker.getRegistrations()
              await Promise.all(regs.map((r) => r.unregister().catch(() => {})))
            }
          } catch (_) {}
          try {
            if (typeof caches !== "undefined") {
              const keys = await caches.keys()
              await Promise.all(keys.map((k) => caches.delete(k).catch(() => {})))
            }
          } catch (_) {}
        }

        const bootParams = new URLSearchParams(window.location.search)
        const rawEmbed = (bootParams.get("embed") || "").trim().toLowerCase()
        if (rawEmbed === "1" || rawEmbed === "true") {
          // Stale SW/cache served primary Web WASM index.html for an ?embed=1 route:
          // never boot WASM recursively; clean SW/cache and perform a single clean reload.
          const resetKey = "astrorder:sw-embed-reset:" + window.location.pathname
          cleanupLegacyServiceWorkers().finally(() => {
            try {
              if (!sessionStorage.getItem(resetKey)) {
                sessionStorage.setItem(resetKey, "1")
                window.location.reload()
                return
              }
            } catch (_) {}
            const errEl = document.getElementById("boot-error")
            const cEl = document.getElementById("boot-card")
            if (cEl) cEl.classList.add("is-error")
            if (errEl) errEl.textContent = "检测到旧版浏览器缓存劫持了内嵌页面，请点击下方重新加载按钮刷新。"
          })
          return
        }
        void cleanupLegacyServiceWorkers()

        const bootEl = document.getElementById("astrorder-boot")
        const cardEl = document.getElementById("boot-card")
        const labelEl = document.getElementById("boot-label")
        const progressEl = document.getElementById("boot-progress")
        const progressFillEl = document.getElementById("boot-progress-fill")
        const errorEl = document.getElementById("boot-error")
        const authForm = document.getElementById("auth-form")
        const authInput = document.getElementById("auth-token")
        const authErr = document.getElementById("auth-err")
        const authSubmit = document.getElementById("auth-submit")

        function showError(err) {
          if (cardEl) {
            cardEl.classList.remove("is-auth")
            cardEl.classList.add("is-error")
          }
          if (errorEl) errorEl.textContent = "无法启动星序 Web：\\n" + String(err && err.message ? err.message : err)
        }

        function showAuthForm(msg) {
          if (cardEl) {
            cardEl.classList.remove("is-error")
            cardEl.classList.add("is-auth")
          }
          if (authErr) {
            authErr.textContent = msg || ""
            authErr.classList.toggle("visible", Boolean(msg))
          }
          if (authInput) authInput.focus()
        }

        const observer = new MutationObserver(() => {
          if (document.querySelector(".mygo-window")) {
            observer.disconnect()
            if (bootEl && bootEl.parentNode) bootEl.remove()
          }
        })
        observer.observe(document.body, { childList: true, subtree: true })

        if (typeof WebAssembly !== "object" || typeof Go !== "function") {
          showError("当前浏览器不支持 WebAssembly 或运行库未正确加载。")
          return
        }

        const go = new Go()
        const wasmUrl = "/astrorder.wasm${verQuery}"
        const wasmRawBytes = ${safeRawBytes}

        // Guard against dropping huge files (>100MB) into MyGo's browser virtual FS
        // before Go-side validation runs, preventing tab OOM crashes.
        const MAX_DROP_BYTES = 100 * 1024 * 1024
        window.addEventListener("drop", (ev) => {
          try {
            const files = ev.dataTransfer && ev.dataTransfer.files
            if (!files || !files.length) return
            for (let i = 0; i < files.length; i++) {
              if (files[i] && typeof files[i].size === "number" && files[i].size > MAX_DROP_BYTES) {
                ev.preventDefault()
                ev.stopImmediatePropagation()
                window.alert("文件「" + (files[i].name || "未命名") + "」超过 100MB 浏览器拖放安全上限，请分卷或通过桌面端上传。")
                return
              }
            }
          } catch (_) {}
        }, true)

        function isLoopbackHost(hostname) {
          const h = String(hostname || "").toLowerCase().replace(/^\\[|\\]$/g, "")
          return h === "localhost" || h === "::1" || /^127(?:\\.\\d{1,3}){3}$/.test(h)
        }

        // Honor ?api= / ?backend= with the exact same origin/loopback whitelist
        // enforced by Go's api.ValidateBrowserAPIURL.
        function resolveApiTarget() {
          const raw = (bootParams.get("api") || bootParams.get("backend") || "").trim()
          if (!raw || raw === "/") {
            return { base: "", credentials: "same-origin" }
          }
          if (/[\\r\\n\\x00\\\\]/.test(raw) || raw.startsWith("//")) {
            return { base: "", credentials: "same-origin" }
          }
          try {
            const u = new URL(raw)
            if (u.username || u.password) return { base: "", credentials: "same-origin" }
            if (u.protocol !== "http:" && u.protocol !== "https:") return { base: "", credentials: "same-origin" }
            const sameOrigin = u.origin === window.location.origin
            if (!sameOrigin && !isLoopbackHost(u.hostname)) {
              return { base: "", credentials: "same-origin" }
            }
            const cleanPath = u.pathname.replace(/\\/+$/, "")
            if (sameOrigin && !cleanPath) {
              return { base: "", credentials: "same-origin" }
            }
            return {
              base: u.origin + cleanPath,
              credentials: sameOrigin ? "same-origin" : "include",
            }
          } catch (_) {
            return { base: "", credentials: "same-origin" }
          }
        }

        const apiTarget = resolveApiTarget()
        const authSessionUrl = apiTarget.base + "/api/v1/auth/session"

        async function exchangeToken(token) {
          const res = await fetch(authSessionUrl, {
            method: "POST",
            credentials: apiTarget.credentials,
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ token: String(token || "").trim() }),
          })
          if (res.ok) return true
          const body = await res.json().catch(() => null)
          throw new Error((body && body.detail) || (res.status === 401 ? "访问口令无效，请核对后重试" : "登录失败 (" + res.status + ")"))
        }

        async function ensureAuthenticated() {
          const params = new URLSearchParams(window.location.search)
          const urlToken = (params.get("token") || "").trim()
          if (urlToken) {
            try {
              await exchangeToken(urlToken)
              params.delete("token")
              const cleanSearch = params.toString()
              const cleanUrl = window.location.pathname + (cleanSearch ? "?" + cleanSearch : "") + window.location.hash
              window.history.replaceState(null, "", cleanUrl)
              return true
            } catch (_e) {
              // Fall through to standard session probe / login form
            }
          }
          try {
            const res = await fetch(authSessionUrl, { credentials: apiTarget.credentials, cache: "no-store" })
            if (res.status === 404) return true
            if (res.ok) {
              const data = await res.json().catch(() => null)
              if (data && data.authenticated) return true
            }
          } catch (_e) {
            return true
          }
          return false
        }

        function updateProgress(loadedBytes, totalBytes) {
          if (!totalBytes || totalBytes <= 0) return
          const pct = Math.max(1, Math.min(100, Math.round((loadedBytes / totalBytes) * 100)))
          if (progressEl) progressEl.classList.add("visible")
          if (progressFillEl) progressFillEl.style.width = pct + "%"
          if (labelEl) {
            labelEl.textContent = pct >= 100 ? "正在初始化星序工作台…" : "正在加载星序工作台… " + pct + "%"
          }
        }

        function wrapProgressResponse(resp) {
          if (!resp.body || typeof ReadableStream !== "function") return resp
          const headerLen = Number(resp.headers.get("content-length") || "0")
          const totalBytes = wasmRawBytes > 0 ? wasmRawBytes : headerLen
          if (!totalBytes || totalBytes <= 0) return resp
          const reader = resp.body.getReader()
          let loaded = 0
          let lastPaint = 0
          const stream = new ReadableStream({
            async pull(controller) {
              const { done, value } = await reader.read()
              if (done) {
                updateProgress(totalBytes, totalBytes)
                controller.close()
                return
              }
              loaded += value.byteLength
              const now = performance.now()
              if (now - lastPaint >= 60 || loaded >= totalBytes) {
                lastPaint = now
                updateProgress(loaded, totalBytes)
              }
              controller.enqueue(value)
            },
            cancel(reason) {
              return reader.cancel(reason)
            },
          })
          const headers = new Headers(resp.headers)
          headers.delete("content-encoding")
          headers.delete("content-length")
          return new Response(stream, { status: resp.status, statusText: resp.statusText, headers })
        }

        function assertWasmMagic(bytes) {
          const view = new Uint8Array(bytes, 0, Math.min(4, bytes.byteLength))
          const isWasm = view.length === 4 && view[0] === 0x00 && view[1] === 0x61 && view[2] === 0x73 && view[3] === 0x6d
          if (!isWasm) {
            const head = new TextDecoder("utf-8", { fatal: false }).decode(new Uint8Array(bytes, 0, Math.min(64, bytes.byteLength))).trimStart().toLowerCase()
            if (head.startsWith("<!doctype") || head.startsWith("<html") || head.startsWith("<head") || head.startsWith("<body")) {
              throw new Error("检测到反向代理或认证网关拦截了资源请求（返回了 HTML 页面），请先完成网关登录后再刷新。")
            }
            throw new Error("加载到的星序 Web 运行包格式异常（非合法 WASM 二进制），请刷新或清理浏览器缓存后重试。")
          }
        }

        async function instantiateAndRun() {
          if (cardEl) cardEl.classList.remove("is-auth")
          if (labelEl) labelEl.textContent = "正在加载星序工作台…"
          const resp = await fetch(wasmUrl)
          if (!resp.ok) {
            throw new Error("HTTP " + resp.status + " " + resp.statusText + " (" + wasmUrl + ")")
          }
          const ct = (resp.headers.get("content-type") || "").toLowerCase()
          if (ct.includes("text/html")) {
            throw new Error("检测到反向代理或认证网关拦截了资源请求（返回了 HTML 页面），请先完成网关登录后再刷新。")
          }
          let result
          if (typeof WebAssembly.instantiateStreaming === "function" && ct.includes("application/wasm")) {
            // Clone the single fetched Response so a streaming failure never
            // triggers a silent second 10-50MB network download.
            const fallbackClone = typeof resp.clone === "function" ? resp.clone() : null
            try {
              result = await WebAssembly.instantiateStreaming(wrapProgressResponse(resp), go.importObject)
              if (fallbackClone && fallbackClone.body) {
                void fallbackClone.body.cancel().catch(() => {})
              }
            } catch (streamErr) {
              if (!fallbackClone) throw streamErr
              const bytes = await fallbackClone.arrayBuffer()
              assertWasmMagic(bytes)
              result = await WebAssembly.instantiate(bytes, go.importObject)
            }
          } else {
            const bytes = await wrapProgressResponse(resp).arrayBuffer()
            assertWasmMagic(bytes)
            result = await WebAssembly.instantiate(bytes, go.importObject)
          }
          return go.run(result.instance)
        }

        if (authForm) {
          authForm.addEventListener("submit", async (e) => {
            e.preventDefault()
            const tok = authInput ? authInput.value.trim() : ""
            if (!tok) return
            if (authSubmit) authSubmit.disabled = true
            if (authErr) authErr.classList.remove("visible")
            try {
              await exchangeToken(tok)
              if (authInput) authInput.value = ""
              await instantiateAndRun()
            } catch (err) {
              showAuthForm(err && err.message ? err.message : "登录失败，请重试")
            } finally {
              if (authSubmit) authSubmit.disabled = false
            }
          })
        }

        ensureAuthenticated()
          .then((ok) => {
            if (ok) return instantiateAndRun()
            showAuthForm("")
          })
          .catch((err) => {
            observer.disconnect()
            showError(err)
          })
      })()
    </script>
  </body>
</html>
`
}

function compileWasm() {
  const webDistDir = path.join(distDir, 'web')
  mkdirSync(webDistDir, { recursive: true })

  // Remove legacy filename so dist/web stays clean and self-contained.
  rmSync(path.join(webDistDir, 'astrorder-mygo.wasm'), { force: true })

  const wasmOutPath = path.join(webDistDir, 'astrorder.wasm')
  const wasmLdflags = [
    '-s',
    '-w',
    '-X main.defaultPackaged=false',
    '-X github.com/egoist/mygo.production=1',
    '-X github.com/egoist/mygo.packageName=Astrorder',
    `-X github.com/egoist/mygo.packageVersion=${appVersion}`,
    '-X github.com/egoist/mygo.packageIdentifier=dev.astrorder.mygo',
    `-X main.appVersion=${appVersion}`,
    `-X main.appCommit=${appCommit}`,
    `-X main.appBuildDate=${appBuildDate}`,
  ].join(' ')

  const args = ['build', '-trimpath']
  if (pure) {
    args.push('-tags', 'mygo_nowebview')
  }
  args.push('-ldflags', wasmLdflags, '-o', wasmOutPath, '.')

  run('go', args, mygoDir, {
    env: {
      ...process.env,
      GOOS: 'js',
      GOARCH: 'wasm',
      CGO_ENABLED: '0',
    },
  })

  const wasmExecSrc = findWasmExecJs()
  const wasmExecOutPath = path.join(webDistDir, 'wasm_exec.js')
  rmSync(wasmExecOutPath, { force: true })
  writeFileSync(wasmExecOutPath, readFileSync(wasmExecSrc))

  const iconCandidates = [
    path.join(mygoDir, 'resources', 'icons', 'raster', 'brand-logo.png'),
    path.join(mygoDir, 'resources', 'icon.png'),
  ]
  const iconSrc = iconCandidates.find((p) => existsSync(p))
  let hasIcon = false
  const iconOutPath = path.join(webDistDir, 'icon.png')
  if (iconSrc) {
    rmSync(iconOutPath, { force: true })
    writeFileSync(iconOutPath, readFileSync(iconSrc))
    hasIcon = true
  }

  const wasmStat = statSync(wasmOutPath)
  const wasmSha256 = sha256OfFile(wasmOutPath)
  const wasmVersion = wasmSha256.slice(0, 12)

  // Pre-compress WASM and JS runtime sidecars (.br + .gz) so astrorder-app can serve
  // ~5x smaller Brotli/Gzip payloads with zero runtime CPU cost and immutable caching.
  const wasmRawBuf = readFileSync(wasmOutPath)
  const wasmBrPath = `${wasmOutPath}.br`
  const wasmGzPath = `${wasmOutPath}.gz`
  writeFileSync(
    wasmBrPath,
    brotliCompressSync(wasmRawBuf, {
      params: { [zlibConstants.BROTLI_PARAM_QUALITY]: 9 },
    }),
  )
  writeFileSync(wasmGzPath, gzipSync(wasmRawBuf, { level: 6 }))

  const wasmExecRawBuf = readFileSync(wasmExecOutPath)
  writeFileSync(
    `${wasmExecOutPath}.br`,
    brotliCompressSync(wasmExecRawBuf, {
      params: { [zlibConstants.BROTLI_PARAM_QUALITY]: 9 },
    }),
  )
  writeFileSync(`${wasmExecOutPath}.gz`, gzipSync(wasmExecRawBuf, { level: 6 }))

  const wasmBrStat = statSync(wasmBrPath)
  const wasmGzStat = statSync(wasmGzPath)

  const indexOutPath = path.join(webDistDir, 'index.html')
  writeFileSync(
    indexOutPath,
    buildWasmIndexHtml({ appVersion, hasIcon, wasmVersion, wasmRawBytes: wasmStat.size }),
    'utf8',
  )

  const wasmExecStat = statSync(wasmExecOutPath)
  const indexStat = statSync(indexOutPath)

  const summary = {
    ok: true,
    framework: 'mygo',
    mode: 'wasm',
    pure,
    target: 'js/wasm',
    version: appVersion,
    wasmVersion,
    commit: appCommit,
    buildDate: appBuildDate,
    distDir: webDistDir,
    files: {
      'index.html': { size: indexStat.size, sha256: sha256OfFile(indexOutPath) },
      'wasm_exec.js': { size: wasmExecStat.size, sha256: sha256OfFile(wasmExecOutPath), source: wasmExecSrc },
      'astrorder.wasm': { size: wasmStat.size, sha256: wasmSha256 },
      'astrorder.wasm.br': { size: wasmBrStat.size },
      'astrorder.wasm.gz': { size: wasmGzStat.size },
      ...(hasIcon ? { 'icon.png': { size: statSync(iconOutPath).size } } : {}),
    },
  }
  console.log(JSON.stringify(summary, null, 2))
}

async function main() {
  switch (action) {
    case 'help':
      printUsage()
      break
    case 'build':
      await compileDesktop({ packaged: false, outPath: devOutput })
      break
    case 'build-packaged':
      await compileDesktop({ packaged: true, outPath: packagedOutput })
      break
    case 'build-wasm':
      compileWasm()
      break
    case 'fetch-ghostty': {
      mkdirSync(distDir, { recursive: true })
      const ghosttyOS = cliOS || targetOS
      const ghosttyArch = cliArch || targetArch
      const res = await ensureGhosttyNativeLib(ghosttyOS, ghosttyArch, distDir, {
        allowMissingOffline: false,
      })
      console.log(JSON.stringify(res, null, 2))
      break
    }
    case 'check':
      run('go', ['vet', '.', './internal/shell/...'], mygoDir)
      run('go', ['test', '-count=1', '.', './internal/shell/...'], mygoDir)
      run('go', ['build', '.', './internal/shell/...'], mygoDir, {
        env: { ...process.env, GOOS: 'js', GOARCH: 'wasm' },
      })
      if (isWindowsTarget && existsSync(packagedOutput)) {
        const pe = assertPeExecutable(packagedOutput, 'Packaged MyGo desktop binary')
        if (isWindowsHost()) {
          const raw = runDesktopCheckOnWindows(packagedOutput)
          const info = assertDesktopCheckOutput(raw, {
            requirePackaged: true,
            requireKernelManagement: false,
          })
          console.log(JSON.stringify({ ok: true, mode: 'check', ...pe, check: info }, null, 2))
        } else {
          console.log(JSON.stringify({ ok: true, mode: 'check', ...pe }, null, 2))
        }
      }
      break
    default:
      throw new Error(
        'Usage: node scripts/desktop-mygo.mjs build|build-packaged|build-wasm|fetch-ghostty|check|--help [--pure]',
      )
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((err) => {
    console.error(`[desktop-mygo] FAILED: ${err.message}`)
    process.exit(1)
  })
}
