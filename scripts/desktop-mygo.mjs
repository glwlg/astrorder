import { spawnSync } from 'node:child_process'
import { copyFileSync, existsSync, mkdirSync, readFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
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
  const action = argv[0] || 'check'
  const pure = argv.includes('--pure')
  return { action, pure }
}

const { action, pure } = parseCliArgs(process.argv.slice(2))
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

mkdirSync(distDir, { recursive: true })
const devOutput = path.join(distDir, isWindowsTarget ? 'astrorder-desktop-dev.exe' : 'astrorder-desktop-dev')
const packagedOutput = path.join(distDir, isWindowsTarget ? 'Astrorder.exe' : 'Astrorder')

function compileDesktop({ packaged, outPath }) {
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
  }
  console.log(JSON.stringify(summary, null, 2))
}

switch (action) {
  case 'build':
    compileDesktop({ packaged: false, outPath: devOutput })
    break
  case 'build-packaged':
    compileDesktop({ packaged: true, outPath: packagedOutput })
    break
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
    throw new Error('Usage: node scripts/desktop-mygo.mjs build|build-packaged|check [--pure]')
}
