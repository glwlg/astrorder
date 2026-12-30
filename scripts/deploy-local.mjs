import { cpSync, existsSync, mkdirSync, readdirSync, renameSync, rmSync, statSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { verifyBuiltPluginDist } from './build-official-plugins.mjs'
import { verifyFrontendDist } from './verify-frontend-dist.mjs'
import {
  assertDaemonServiceStatus,
  assertDesktopCheckOutput,
  assertPackagedBinaryCandidate,
  assertPeExecutable,
  psQuote,
  resolveInstalledEnv,
  runDesktopCheckOnWindows,
  runPowerShell,
  sha256File,
  toWindowsPath,
  verifyLocalRelease,
  verifyOfficialPluginsDir,
} from './verify-local-release.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function parseArgs(argv) {
  const opts = {
    frontend: false,
    mygoWeb: false,
    desktop: false,
    app: false,
    companion: false,
    plugins: false,
    dryRun: false,
    installDir: '',
    desktopExe: path.join(root, 'astrorder-mygo', 'dist', 'Astrorder.exe'),
    wailsExe: path.join(root, 'desktop-wails', 'bin', 'Astrorder.exe'),
    wailsExeExplicit: false,
    appExe: path.join(root, 'app-server-go', 'bin', 'astrorder-app.exe'),
    companionExe: path.join(root, 'app-server-go', 'bin', 'astrorder-companion.exe'),
    frontendDist: path.join(root, 'frontend', 'dist'),
    mygoWebDist: path.join(root, 'astrorder-mygo', 'dist', 'web'),
    officialPluginsDist: path.join(root, 'plugins', 'official-dist'),
  }
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--frontend') opts.frontend = true
    else if (arg === '--mygo-web' || arg === '--web') opts.mygoWeb = true
    else if (arg === '--desktop') opts.desktop = true
    else if (arg === '--app') opts.app = true
    else if (arg === '--companion') opts.companion = true
    else if (arg === '--plugins') opts.plugins = true
    else if (arg === '--all') {
      opts.frontend = true
      opts.mygoWeb = true
      opts.desktop = true
      opts.app = true
      opts.companion = true
      opts.plugins = true
    } else if (arg === '--dry-run') opts.dryRun = true
    else if (arg === '--install-dir') opts.installDir = argv[++i] || ''
    else if (arg === '--desktop-exe') opts.desktopExe = path.resolve(argv[++i] || '')
    else if (arg === '--wails-exe') {
      opts.wailsExe = path.resolve(argv[++i] || '')
      opts.wailsExeExplicit = true
    } else if (arg === '--app-exe') opts.appExe = path.resolve(argv[++i] || '')
    else if (arg === '--frontend-dist') opts.frontendDist = path.resolve(argv[++i] || '')
    else if (arg === '--mygo-web-dist') opts.mygoWebDist = path.resolve(argv[++i] || '')
    else if (arg === '--official-plugins-dist') opts.officialPluginsDist = path.resolve(argv[++i] || '')
    else throw new Error(`Unknown argument: ${arg}`)
  }
  if (!opts.frontend && !opts.mygoWeb && !opts.desktop && !opts.app && !opts.companion && !opts.plugins) {
    throw new Error('Usage: node scripts/deploy-local.mjs [--frontend] [--mygo-web] [--desktop] [--app] [--companion] [--plugins] [--all] [--install-dir <dir>] [--desktop-exe <exe>] [--wails-exe <exe>] [--mygo-web-dist <dir>] [--official-plugins-dist <dir>] [--dry-run]')
  }
  return opts
}

export function verifyMyGoWebDist(srcDir) {
  if (!srcDir || !existsSync(srcDir) || !statSync(srcDir).isDirectory()) {
    throw new Error(`MyGo web dist directory does not exist: ${srcDir}`)
  }
  const required = ['index.html', 'wasm_exec.js', 'astrorder.wasm']
  for (const name of required) {
    const fp = path.join(srcDir, name)
    if (!existsSync(fp) || !statSync(fp).isFile() || statSync(fp).size < 64) {
      throw new Error(`MyGo web dist missing valid ${name}: ${fp}`)
    }
  }
  const wasmPath = path.join(srcDir, 'astrorder.wasm')
  return {
    dir: srcDir,
    wasmSize: statSync(wasmPath).size,
    wasmSha256: sha256File(wasmPath),
  }
}

function syncMyGoWebVerified(srcDist, installDirHost) {
  const expected = verifyMyGoWebDist(srcDist)
  const frontendRoot = path.join(installDirHost, 'server', 'frontend')
  const staging = path.join(frontendRoot, 'web.staging')
  const liveDist = path.join(frontendRoot, 'web')
  const backup = path.join(frontendRoot, 'web.old')
  const legacyDir = path.join(frontendRoot, 'mygo-web')
  rmSync(staging, { recursive: true, force: true })
  mkdirSync(frontendRoot, { recursive: true })
  cpSync(srcDist, staging, { recursive: true })
  const stagedCheck = verifyMyGoWebDist(staging)
  if (stagedCheck.wasmSha256 !== expected.wasmSha256) {
    rmSync(staging, { recursive: true, force: true })
    throw new Error(`Staged web astrorder.wasm SHA-256 mismatch: got ${stagedCheck.wasmSha256}, expected ${expected.wasmSha256}`)
  }

  rmSync(backup, { recursive: true, force: true })
  let swapped = false
  const liveDistWin = toWindowsPath(liveDist)
  const stagingWin = toWindowsPath(staging)
  const backupWin = toWindowsPath(backup)
  try {
    if (existsSync(liveDist)) {
      runPowerShell(`Move-Item -Force ${psQuote(liveDistWin)} ${psQuote(backupWin)}`)
    }
    runPowerShell(`Move-Item -Force ${psQuote(stagingWin)} ${psQuote(liveDistWin)}`)
    rmSync(backup, { recursive: true, force: true })
    swapped = true
  } catch {
    if (!existsSync(liveDist) && existsSync(backup)) {
      try {
        runPowerShell(`Move-Item -Force ${psQuote(backupWin)} ${psQuote(liveDistWin)}`)
      } catch {
        // Restore best-effort before falling through
      }
    }
  }
  if (!swapped) {
    mkdirSync(liveDist, { recursive: true })
    cpSync(staging, liveDist, { recursive: true, force: true })
    rmSync(staging, { recursive: true, force: true })
    rmSync(backup, { recursive: true, force: true })
  }
  const liveCheck = verifyMyGoWebDist(liveDist)
  if (liveCheck.wasmSha256 !== expected.wasmSha256) {
    throw new Error(`Live web astrorder.wasm SHA-256 mismatch: got ${liveCheck.wasmSha256}, expected ${expected.wasmSha256}`)
  }
  // Remove deprecated mygo-web directory once canonical server/frontend/web is verified live.
  rmSync(legacyDir, { recursive: true, force: true })
  return liveCheck
}

function syncFrontendVerified(srcDist, installDirHost) {
  verifyFrontendDist(srcDist, { mode: 'browser' })
  const frontendRoot = path.join(installDirHost, 'server', 'frontend')
  const staging = path.join(frontendRoot, 'dist.staging')
  const liveDist = path.join(frontendRoot, 'dist')
  const backup = path.join(frontendRoot, 'dist.old')
  rmSync(staging, { recursive: true, force: true })
  mkdirSync(frontendRoot, { recursive: true })
  cpSync(srcDist, staging, { recursive: true })
  verifyFrontendDist(staging, { mode: 'browser' })

  // Atomic swap when unobstructed; fall back to verified in-place copy if Windows holds a directory handle.
  rmSync(backup, { recursive: true, force: true })
  let swapped = false
  const liveDistWin = toWindowsPath(liveDist)
  const stagingWin = toWindowsPath(staging)
  const backupWin = toWindowsPath(backup)
  try {
    if (existsSync(liveDist)) {
      runPowerShell(`Move-Item -Force ${psQuote(liveDistWin)} ${psQuote(backupWin)}`)
    }
    runPowerShell(`Move-Item -Force ${psQuote(stagingWin)} ${psQuote(liveDistWin)}`)
    rmSync(backup, { recursive: true, force: true })
    swapped = true
  } catch {
    if (!existsSync(liveDist) && existsSync(backup)) {
      try {
        runPowerShell(`Move-Item -Force ${psQuote(backupWin)} ${psQuote(liveDistWin)}`)
      } catch {
        // Restore best-effort before falling through
      }
    }
  }
  if (!swapped) {
    mkdirSync(liveDist, { recursive: true })
    cpSync(staging, liveDist, { recursive: true, force: true })
    rmSync(staging, { recursive: true, force: true })
    rmSync(backup, { recursive: true, force: true })
  }
  return verifyFrontendDist(liveDist, { mode: 'browser' })
}

export function syncOfficialPluginsVerified(srcDir, installDirHost) {
  if (!srcDir || !existsSync(srcDir) || !statSync(srcDir).isDirectory()) {
    throw new Error(`Official plugins dist directory does not exist: ${srcDir}`)
  }
  const pluginDirs = readdirSync(srcDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory() && !entry.name.startsWith('.'))
    .map((entry) => path.join(srcDir, entry.name))
    .filter((dir) => existsSync(path.join(dir, 'plugin.json')))
    .sort()
  if (pluginDirs.length === 0) {
    throw new Error(`No official plugins found in ${srcDir}`)
  }

  const expectedById = new Map()
  for (const pluginDir of pluginDirs) {
    const verified = verifyBuiltPluginDist(pluginDir)
    if (expectedById.has(verified.id)) {
      throw new Error(`Duplicate official plugin id "${verified.id}" in ${srcDir}`)
    }
    expectedById.set(verified.id, { srcPluginDir: pluginDir, verified })
  }

  const pluginsRoot = path.join(installDirHost, 'server', 'plugins')
  const officialRoot = path.join(pluginsRoot, 'official')
  const stagingRoot = path.join(pluginsRoot, '.official.staging')
  const backupRoot = path.join(pluginsRoot, '.official.old')

  mkdirSync(pluginsRoot, { recursive: true })
  rmSync(stagingRoot, { recursive: true, force: true })
  mkdirSync(stagingRoot, { recursive: true })

  for (const [id, { srcPluginDir, verified }] of expectedById.entries()) {
    const stagedPluginDir = path.join(stagingRoot, id)
    cpSync(srcPluginDir, stagedPluginDir, { recursive: true })
    const stagedVerified = verifyBuiltPluginDist(stagedPluginDir)
    if (stagedVerified.entrySha256 !== verified.entrySha256) {
      rmSync(stagingRoot, { recursive: true, force: true })
      throw new Error(
        `Staged official plugin "${id}" SHA-256 mismatch: got ${stagedVerified.entrySha256}, expected ${verified.entrySha256}`,
      )
    }
  }

  // Atomic swap when unobstructed; preserve server/plugins/external/ completely untouched.
  rmSync(backupRoot, { recursive: true, force: true })
  let swapped = false
  try {
    if (existsSync(officialRoot)) {
      renameSync(officialRoot, backupRoot)
    }
    renameSync(stagingRoot, officialRoot)
    rmSync(backupRoot, { recursive: true, force: true })
    swapped = true
  } catch {
    if (!existsSync(officialRoot) && existsSync(backupRoot)) {
      try {
        renameSync(backupRoot, officialRoot)
      } catch {
        // Restore best-effort before falling through to in-place verified copy.
      }
    }
  }

  if (!swapped) {
    mkdirSync(officialRoot, { recursive: true })
    for (const entry of readdirSync(officialRoot, { withFileTypes: true })) {
      if (!expectedById.has(entry.name)) {
        rmSync(path.join(officialRoot, entry.name), { recursive: true, force: true })
      }
    }
    for (const id of expectedById.keys()) {
      const targetPluginDir = path.join(officialRoot, id)
      rmSync(targetPluginDir, { recursive: true, force: true })
      cpSync(path.join(stagingRoot, id), targetPluginDir, { recursive: true, force: true })
    }
    rmSync(stagingRoot, { recursive: true, force: true })
    rmSync(backupRoot, { recursive: true, force: true })
  }

  return verifyOfficialPluginsDir(officialRoot, srcDir)
}

function defaultInspectDesktopFramework(exePath) {
  try {
    const raw = runDesktopCheckOnWindows(exePath)
    const parsed = JSON.parse(String(raw || '').trim())
    return String(parsed?.framework || '')
  } catch {
    return ''
  }
}

// Preserves the classic Wails WebView edition alongside primary MyGo Astrorder.exe as
// <installDir>/Astrorder-Wails.exe so Quick Command HUD ("快捷指挥") can launch it anytime.
export function preserveClassicWailsBinary({
  installDirHost,
  wailsExe,
  wailsExeExplicit = false,
  inspectFramework = defaultInspectDesktopFramework,
}) {
  const classicTarget = path.join(installDirHost, 'Astrorder-Wails.exe')
  const installedDesktop = path.join(installDirHost, 'Astrorder.exe')

  if (wailsExeExplicit) {
    const info = assertPackagedBinaryCandidate(wailsExe)
    cpSync(wailsExe, classicTarget, { force: true })
    return {
      preserved: true,
      source: 'explicit-wails-exe',
      path: classicTarget,
      sha256: info.sha256,
    }
  }

  if (existsSync(classicTarget)) {
    return {
      preserved: true,
      source: 'already-present',
      path: classicTarget,
      sha256: sha256File(classicTarget),
    }
  }

  if (existsSync(installedDesktop)) {
    const fw = String(inspectFramework(installedDesktop) || '').toLowerCase()
    if (fw.includes('wails')) {
      cpSync(installedDesktop, classicTarget, { force: true })
      return {
        preserved: true,
        source: 'installed-wails',
        path: classicTarget,
        sha256: sha256File(classicTarget),
      }
    }
  }

  if (wailsExe && existsSync(wailsExe)) {
    const info = assertPackagedBinaryCandidate(wailsExe)
    cpSync(wailsExe, classicTarget, { force: true })
    return {
      preserved: true,
      source: 'workspace-wails',
      path: classicTarget,
      sha256: info.sha256,
    }
  }

  return {
    preserved: false,
    source: 'unavailable',
    path: classicTarget,
  }
}

export function resolveDesktopGhosttyDll(desktopExe) {
  if (!desktopExe) return null
  const dllPath = path.join(path.dirname(desktopExe), 'ghostty-vt.dll')
  if (!existsSync(dllPath)) return null
  const info = statSync(dllPath)
  if (!info.isFile() || info.size < 64) {
    throw new Error(`Candidate ghostty-vt.dll is not a valid file: ${dllPath}`)
  }
  return { path: dllPath, size: info.size, sha256: sha256File(dllPath) }
}

export function runDeploy(argv) {
  const opts = parseArgs(argv)
  const plan = { dryRun: opts.dryRun, components: [] }

  let desktopCandidate = null
  let appCandidate = null
  let officialPluginsCheck = null
  let mygoWebCandidate = null
  if (opts.frontend) {
    verifyFrontendDist(opts.frontendDist, { mode: 'browser' })
    plan.components.push('frontend')
  }
  const shouldSyncMyGoWeb = opts.mygoWeb || (opts.frontend && existsSync(path.join(opts.mygoWebDist, 'astrorder.wasm')))
  if (shouldSyncMyGoWeb) {
    mygoWebCandidate = verifyMyGoWebDist(opts.mygoWebDist)
    plan.components.push('mygo-web')
  }
  if (opts.plugins) {
    officialPluginsCheck = verifyOfficialPluginsDir(opts.officialPluginsDist)
    plan.components.push('plugins')
  }
  let companionCandidate = null
  if (opts.app) {
    appCandidate = assertPeExecutable(opts.appExe, 'Candidate astrorder-app.exe')
    plan.components.push('app')
  }
  if (opts.companion) {
    companionCandidate = assertPeExecutable(opts.companionExe, 'Candidate astrorder-companion.exe')
    plan.components.push('companion')
  }
  let wailsCandidate = null
  let ghosttyDllCandidate = null
  if (opts.desktop) {
    desktopCandidate = assertPackagedBinaryCandidate(opts.desktopExe)
    ghosttyDllCandidate = resolveDesktopGhosttyDll(opts.desktopExe)
    if (opts.wailsExeExplicit) {
      wailsCandidate = assertPackagedBinaryCandidate(opts.wailsExe)
    } else if (existsSync(opts.wailsExe)) {
      wailsCandidate = assertPackagedBinaryCandidate(opts.wailsExe)
    }
    plan.components.push('desktop')
  }
  if (opts.dryRun) {
    return {
      ok: true,
      dryRun: true,
      components: plan.components,
      desktopExe: opts.desktop ? opts.desktopExe : undefined,
      desktopSha: desktopCandidate?.sha256,
      ghosttyDll: opts.desktop && ghosttyDllCandidate ? ghosttyDllCandidate.path : undefined,
      ghosttyDllSha: ghosttyDllCandidate?.sha256,
      wailsExe: opts.desktop && wailsCandidate ? opts.wailsExe : undefined,
      wailsSha: wailsCandidate?.sha256,
      preserveClassicWails: opts.desktop ? true : undefined,
      appSha: appCandidate?.sha256,
      mygoWebWasmSha: mygoWebCandidate?.wasmSha256,
      officialPluginsCount: officialPluginsCheck?.count,
    }
  }

  const env = resolveInstalledEnv(opts.installDir)
  const serverRootWin = `${env.installDirWin}\\server`
  const ctlWin = `${serverRootWin}\\bin\\astrorderctl.exe`

  // Capture session daemon PID BEFORE touching anything so post-deploy gate proves daemon was untouched.
  const preDaemonRaw = runPowerShell(
    `(& ${psQuote(ctlWin)} service daemon status --root ${psQuote(serverRootWin)} --state-dir ${psQuote(env.stateDirWin)} | Out-String).Trim()`,
  )
  const preDaemon = assertDaemonServiceStatus(preDaemonRaw)
  const preDaemonPid = Number(preDaemon.process.pid)

  // 1. Frontend sync (browser/PWA verified) + MyGo Web WASM (/mygo/)
  if (opts.frontend) {
    syncFrontendVerified(opts.frontendDist, env.installDirHost)
  }
  let deployedMyGoWeb = null
  if (shouldSyncMyGoWeb) {
    deployedMyGoWeb = syncMyGoWebVerified(opts.mygoWebDist, env.installDirHost)
  }

  // 2. Official ESM plugins sync BEFORE restarting astrorder-app.exe so the restarted app discovers updates immediately
  if (opts.plugins) {
    syncOfficialPluginsVerified(opts.officialPluginsDist, env.installDirHost)
    const extDistSrc = path.join(root, 'extensions', 'web-sentinel', 'dist')
    if (existsSync(path.join(extDistSrc, 'manifest.json'))) {
      const extDistDst = path.join(env.installDirHost, 'server', 'extensions', 'web-sentinel', 'dist')
      rmSync(extDistDst, { recursive: true, force: true })
      mkdirSync(path.dirname(extDistDst), { recursive: true })
      cpSync(extDistSrc, extDistDst, { recursive: true })
    }
  }

  // 3. App server update via astrorderctl ONLY (never raw kill/start)
  if (opts.app && appCandidate) {
    const installedAppHost = path.join(env.installDirHost, 'server', 'bin', 'astrorder-app.exe')
    runPowerShell(
      `(& ${psQuote(ctlWin)} service app stop --root ${psQuote(serverRootWin)} --state-dir ${psQuote(env.stateDirWin)} | Out-String).Trim()`,
    )
    cpSync(opts.appExe, installedAppHost, { force: true })
    const actualSha = sha256File(installedAppHost)
    if (actualSha !== appCandidate.sha256) {
      throw new Error(`Copied astrorder-app.exe SHA-256 mismatch: got ${actualSha}, expected ${appCandidate.sha256}`)
    }
    const companionSrc = opts.companionExe
    if (existsSync(companionSrc)) {
      cpSync(companionSrc, path.join(env.installDirHost, 'server', 'bin', 'astrorder-companion.exe'), { force: true })
    }
    const appDir = path.dirname(opts.appExe)
    const agentExeSrc = path.join(appDir, 'astrorder-agent.exe')
    if (existsSync(agentExeSrc)) {
      assertPeExecutable(agentExeSrc, 'Candidate astrorder-agent.exe')
      cpSync(agentExeSrc, path.join(env.installDirHost, 'server', 'bin', 'astrorder-agent.exe'), { force: true })
    }
    const linuxAgentSrc = path.join(appDir, 'helpers', 'linux-amd64', 'astrorder-agent')
    if (existsSync(linuxAgentSrc)) {
      const linuxAgentDst = path.join(env.installDirHost, 'server', 'bin', 'helpers', 'linux-amd64', 'astrorder-agent')
      mkdirSync(path.dirname(linuxAgentDst), { recursive: true })
      cpSync(linuxAgentSrc, linuxAgentDst, { force: true })
    }
    runPowerShell(
      `(& ${psQuote(ctlWin)} service app start --root ${psQuote(serverRootWin)} --state-dir ${psQuote(env.stateDirWin)} | Out-String).Trim()`,
    )
  } else if (opts.companion && companionCandidate) {
    const installedCompHost = path.join(env.installDirHost, 'server', 'bin', 'astrorder-companion.exe')
    cpSync(opts.companionExe, installedCompHost, { force: true })
    const actualCompSha = sha256File(installedCompHost)
    if (actualCompSha !== companionCandidate.sha256) {
      throw new Error(`Copied astrorder-companion.exe SHA-256 mismatch: got ${actualCompSha}, expected ${companionCandidate.sha256}`)
    }
  } else if (opts.plugins) {
    // Official ESM plugins are indexed at startup with 1-year immutable ?v=<digest> caching;
    // restarting app refreshes ContentDigest so clients immediately fetch updated plugin assets.
    runPowerShell(
      `(& ${psQuote(ctlWin)} service app restart --root ${psQuote(serverRootWin)} --state-dir ${psQuote(env.stateDirWin)} | Out-String).Trim()`,
    )
  }

  // 4. Packaged desktop update with pre-swap --check gate
  let deployedGhosttyDll = null
  if (opts.desktop && desktopCandidate) {
    const stagedDesktopHost = path.join(env.installDirHost, 'Astrorder.new.exe')
    const stagedDesktopWin = `${env.installDirWin}\\Astrorder.new.exe`
    const installedDesktopWin = `${env.installDirWin}\\Astrorder.exe`
    const stagedGhosttyHost = path.join(env.installDirHost, 'ghostty-vt.dll.new')
    const stagedGhosttyWin = `${env.installDirWin}\\ghostty-vt.dll.new`
    const installedGhosttyHost = path.join(env.installDirHost, 'ghostty-vt.dll')
    const installedGhosttyWin = `${env.installDirWin}\\ghostty-vt.dll`

    cpSync(opts.desktopExe, stagedDesktopHost, { force: true })
    try {
      const checkRaw = runDesktopCheckOnWindows(stagedDesktopHost)
      assertDesktopCheckOutput(checkRaw, {
        expectedStateDir: env.stateDirWin,
        requirePackaged: true,
      })
    } catch (err) {
      rmSync(stagedDesktopHost, { force: true })
      throw new Error(`Pre-deploy desktop gate aborted before stopping running client: ${err.message}`)
    }

    if (ghosttyDllCandidate) {
      cpSync(ghosttyDllCandidate.path, stagedGhosttyHost, { force: true })
    }

    // Preserve classic Wails WebView edition as Astrorder-Wails.exe BEFORE swapping Astrorder.exe
    preserveClassicWailsBinary({
      installDirHost: env.installDirHost,
      wailsExe: opts.wailsExe,
      wailsExeExplicit: opts.wailsExeExplicit,
    })

    const swapGhosttySnippet = ghosttyDllCandidate
      ? `
      $targetGhostty = ${psQuote(installedGhosttyWin)}
      $stagedGhostty = ${psQuote(stagedGhosttyWin)}
      $movedGhostty = $false
      $lastGhosttyErr = $null
      for ($i = 0; $i -lt 20; $i++) {
        try {
          Move-Item -LiteralPath $stagedGhostty -Destination $targetGhostty -Force -ErrorAction Stop
          $movedGhostty = $true
          break
        } catch {
          $lastGhosttyErr = $_
          Start-Sleep -Milliseconds 250
        }
      }
      if (-not $movedGhostty) {
        throw ("Failed to replace " + $targetGhostty + " with " + $stagedGhostty + ": " + $lastGhosttyErr)
      }`
      : ''

    runPowerShell(`
      $ErrorActionPreference = 'Stop'
      $targetExe = ${psQuote(installedDesktopWin)}
      $stagedExe = ${psQuote(stagedDesktopWin)}
      $procs = @(Get-Process -Name Astrorder -ErrorAction SilentlyContinue | Where-Object {
        try { $_.Path -and ($_.Path.ToLowerInvariant() -eq $targetExe.ToLowerInvariant()) } catch { $false }
      })
      foreach ($p in $procs) {
        try { Stop-Process -Id $p.Id -Force -ErrorAction Stop } catch {}
      }
      for ($i = 0; $i -lt 30; $i++) {
        $alive = @(Get-Process -Name Astrorder -ErrorAction SilentlyContinue | Where-Object {
          try { $_.Path -and ($_.Path.ToLowerInvariant() -eq $targetExe.ToLowerInvariant()) } catch { $false }
        })
        if ($alive.Count -eq 0) { break }
        Start-Sleep -Milliseconds 250
      }
      $moved = $false
      $lastMoveErr = $null
      for ($i = 0; $i -lt 20; $i++) {
        try {
          Move-Item -LiteralPath $stagedExe -Destination $targetExe -Force -ErrorAction Stop
          $moved = $true
          break
        } catch {
          $lastMoveErr = $_
          Start-Sleep -Milliseconds 250
        }
      }
      if (-not $moved) {
        throw ("Failed to replace " + $targetExe + " with " + $stagedExe + ": " + $lastMoveErr)
      }${swapGhosttySnippet}
      Start-Process -FilePath $targetExe -ArgumentList '--packaged' -WorkingDirectory ${psQuote(env.installDirWin)}
      Start-Sleep -Seconds 3
    `)

    if (ghosttyDllCandidate) {
      const actualGhosttySha = sha256File(installedGhosttyHost)
      if (actualGhosttySha.toLowerCase() !== ghosttyDllCandidate.sha256.toLowerCase()) {
        throw new Error(
          `Copied ghostty-vt.dll SHA-256 mismatch: got ${actualGhosttySha}, expected ${ghosttyDllCandidate.sha256}`,
        )
      }
      deployedGhosttyDll = {
        path: installedGhosttyWin,
        size: ghosttyDllCandidate.size,
        sha256: actualGhosttySha,
      }
    }
  }

  // 5. Mandatory end-to-end post-deploy gate (retries briefly while packaged client reconciles startup)
  let lastErr = null
  for (let attempt = 1; attempt <= 4; attempt++) {
    try {
      const report = verifyLocalRelease({
        installDir: env.installDirWin,
        expectDesktopSha: desktopCandidate?.sha256,
        expectAppSha: appCandidate?.sha256,
        expectDaemonPid: preDaemonPid,
        expectOfficialPluginsDir: opts.plugins ? opts.officialPluginsDist : undefined,
      })
      const extra = {}
      if (deployedGhosttyDll) extra.ghosttyDll = deployedGhosttyDll
      if (deployedMyGoWeb) extra.mygoWeb = deployedMyGoWeb
      return { ...report, ...extra }
    } catch (err) {
      lastErr = err
      if (attempt < 4) {
        runPowerShell('Start-Sleep -Seconds 2')
      }
    }
  }
  throw lastErr
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const result = runDeploy(process.argv.slice(2))
    console.log(JSON.stringify(result, null, 2))
  } catch (err) {
    console.error(`[deploy-local] FAILED: ${err.message}`)
    process.exit(1)
  }
}
