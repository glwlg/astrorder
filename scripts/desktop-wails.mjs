import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { prepareWailsImeFix } from './wails-ime-fix.mjs'
import { verifyFrontendDist } from './verify-frontend-dist.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const desktop = path.join(root, 'desktop-wails')
const tools = path.join(root, '.tools', 'wails')
const versions = JSON.parse(readFileSync(path.join(desktop, 'toolchain.json'), 'utf8'))
const windows = process.platform === 'win32'
const macos = process.platform === 'darwin'
const nodeDir = path.join(tools, `node-v${versions.node}-win-x64`)
const node = windows ? path.join(nodeDir, 'node.exe') : process.execPath
const npm = windows ? path.join(nodeDir, 'node_modules', 'npm', 'bin', 'npm-cli.js') : 'npm'
const wails = windows ? path.join(tools, 'bin', 'wails3.exe') : 'wails3'
const action = process.argv[2] || 'check'
const env = { ...process.env, GOTOOLCHAIN: `go${versions.go}` }
delete env.ASTRORDER_WAILS
if (windows) env.PATH = `${nodeDir}${path.delimiter}${path.join(tools, 'bin')}${path.delimiter}${process.env.PATH}`

function readAppVersion() {
  if (process.env.ASTRORDER_VERSION?.trim()) return process.env.ASTRORDER_VERSION.trim()
  const versionFile = path.join(root, 'VERSION')
  if (existsSync(versionFile)) return readFileSync(versionFile, 'utf8').trim()
  return '0.1.0-dev'
}

function readGitCommit() {
  if (process.env.ASTRORDER_COMMIT?.trim()) return process.env.ASTRORDER_COMMIT.trim()
  const res = spawnSync('git', ['-C', root, 'rev-parse', '--short', 'HEAD'], { encoding: 'utf8', windowsHide: true })
  return res.status === 0 && res.stdout.trim() ? res.stdout.trim() : 'unknown'
}

const appVersion = readAppVersion()
const appCommit = readGitCommit()
const appBuildDate = process.env.ASTRORDER_BUILD_DATE?.trim() || new Date().toISOString().replace(/\.\d+Z$/, 'Z')
const appUpdateRepo = process.env.ASTRORDER_UPDATE_REPO?.trim() || 'glwlg/astrorder'
const versionLdflags = `-X main.appVersion=${appVersion} -X main.appCommit=${appCommit} -X main.appBuildDate=${appBuildDate} -X main.appUpdateRepo=${appUpdateRepo}`

const targetArch = process.env.ASTRORDER_GOARCH?.trim() || (macos ? (process.arch === 'arm64' ? 'arm64' : 'amd64') : 'amd64')
const windowsEnv = { ...env, GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' }
const macosEnv = { ...env, GOOS: 'darwin', GOARCH: targetArch, CGO_ENABLED: '1' }
const buildEnv = macos ? macosEnv : windowsEnv
function run(exe, args, cwd = root, extra = {}) {
  const result = spawnSync(exe, args, { cwd, env, stdio: 'inherit', windowsHide: true, ...extra })
  if (result.error) throw result.error
  if (result.status !== 0) throw new Error(`${path.basename(exe)} ${args.join(' ')} exited ${result.status}`)
  return result
}
function bindings() { run(wails, ['generate', 'bindings', '-b', '-i', '-names', '-d', 'assets/bindings', '.'], desktop, { env: buildEnv }) }
function runNpm(args) { run(windows ? node : npm, windows ? [npm, ...args] : args, path.join(root, 'frontend')) }
function withWailsImeFix(callback) {
  const fix = prepareWailsImeFix(desktop, windowsEnv)
  try { callback(fix) } finally { fix.cleanup() }
}
function writeEmbeddedDesktopStub() {
  const target = path.join(desktop, 'assets', 'app')
  rmSync(target, { recursive: true, force: true })
  mkdirSync(target, { recursive: true })
  writeFileSync(
    path.join(target, 'index.html'),
    '<!doctype html><html><head><script type="module" crossorigin src="/assets/index.js"></script></head><body></body></html>\n',
    'utf8',
  )
}
function frontend() {
  const target = path.join(root, 'frontend', 'dist')
  const frontendEnv = { ...env }
  delete frontendEnv.ASTRORDER_WAILS
  delete frontendEnv.ASTRORDER_OUT_DIR
  run(
    windows ? node : npm,
    windows ? [npm, 'run', 'build'] : ['run', 'build'],
    path.join(root, 'frontend'),
    { env: frontendEnv },
  )
  verifyFrontendDist(target, { mode: 'browser' })
}
if (!windows && !macos && process.platform !== 'linux') throw new Error('Windows, macOS, and WSL/Linux build hosts are supported.')
if (windows) {
  for (const tool of [node, npm, wails]) {
    if (!existsSync(tool)) throw new Error(`Missing local tool: ${tool}. Run scripts/setup-desktop-wails.ps1 to install pinned toolchain.`)
  }
}
mkdirSync(path.join(desktop, 'bin'), { recursive: true })
const output = path.join(desktop, 'bin', macos ? 'astrorder-desktop-dev' : 'astrorder-desktop-dev.exe')
const packagedOutput = path.join(desktop, 'bin', macos ? 'Astrorder' : 'Astrorder.exe')
switch (action) {
  case 'install':
    run('go', ['mod', 'download'], desktop)
    runNpm(['ci', '--no-fund', '--no-audit'])
    break
  case 'bindings': bindings(); break
  case 'build':
    bindings()
    frontend()
    writeEmbeddedDesktopStub()
    if (macos) {
      run('go', ['build', '-trimpath', '-tags', 'production', '-ldflags', versionLdflags, '-o', output, '.'], desktop, { env: macosEnv })
      run(output, ['--check'], desktop)
    } else {
      run(wails, ['generate', 'syso', '-arch', 'amd64', '-icon', 'assets/app.ico', '-manifest', 'assets/windows.manifest', '-out', 'rsrc_windows_amd64.syso'], desktop)
      withWailsImeFix(fix => {
        run('go', ['build', '-modfile', fix.modfile, '-trimpath', '-tags', 'production', '-ldflags', `-H=windowsgui ${versionLdflags}`, '-o', output, '.'], desktop, { env: fix.env })
      })
      if (windows) run(output, ['--check'], desktop)
      else console.log('Windows desktop compiled; run --check on Windows.')
    }
    break
  case 'build-packaged':
    bindings()
    frontend()
    writeEmbeddedDesktopStub()
    if (macos) {
      run('go', ['build', '-trimpath', '-tags', 'production', '-ldflags', `-s -w -X main.defaultPackaged=true ${versionLdflags}`, '-o', packagedOutput, '.'], desktop, { env: macosEnv })
      run(packagedOutput, ['--check'], desktop)
    } else {
      run(wails, ['generate', 'syso', '-arch', 'amd64', '-icon', 'assets/app.ico', '-manifest', 'assets/windows.manifest', '-out', 'rsrc_windows_amd64.syso'], desktop)
      withWailsImeFix(fix => {
        run('go', ['build', '-modfile', fix.modfile, '-trimpath', '-tags', 'production', '-ldflags', `-H=windowsgui -s -w -X main.defaultPackaged=true ${versionLdflags}`, '-o', packagedOutput, '.'], desktop, { env: fix.env })
      })
      if (windows) run(packagedOutput, ['--check'], desktop)
      else console.log('Packaged Windows desktop compiled to desktop-wails/bin/Astrorder.exe; verify --check on Windows.')
    }
    break
  case 'check':
    if (!existsSync(path.join(desktop, 'assets', 'app', 'index.html'))) {
      writeEmbeddedDesktopStub()
    }
    run('go', ['version'], desktop)
    run(wails, ['version'], desktop)
    run(node, ['--version'])
    run('go', ['mod', 'verify'], desktop)
    if (macos) {
      run('go', ['test', './...', '-count=1'], desktop, { env: macosEnv })
      run('go', ['vet', './...'], desktop, { env: macosEnv })
    } else {
      withWailsImeFix(fix => {
        if (windows) run('go', ['test', '-modfile', fix.modfile, './...', '-count=1'], desktop, { env: fix.env })
        else {
          run('go', ['test', '-modfile', fix.modfile, '-c', '-o', path.join(desktop, 'bin', 'astrorder-desktop.test.exe'), './...'], desktop, { env: fix.env })
          console.log('Windows desktop tests compiled; run them on Windows.')
        }
        run('go', ['vet', '-modfile', fix.modfile, './...'], desktop, { env: fix.env })
      })
    }
    run(node, ['--test', 'assets/desktop-files.test.mjs', '../scripts/wails-ime-fix.test.mjs', '../scripts/verify-frontend-dist.test.mjs', '../scripts/verify-local-release.test.mjs'], desktop)
    runNpm(['run', 'lint'])
    break
  case 'test': runNpm(['test']); break
  case 'run':
    if (!windows && !macos) throw new Error('Run the desktop executable on Windows or macOS.')
    if (!existsSync(output)) throw new Error('Run build first.')
    run(output, process.argv.slice(3), desktop)
    break
  case 'smoke': {
    if (!windows && !macos) throw new Error('Run the desktop smoke test on Windows or macOS.')
    if (!existsSync(output)) throw new Error('Run build first.')
    const report = path.join(desktop, 'bin', 'smoke-report.json')
    rmSync(report, { force: true })
    run(output, ['--smoke-report', report], desktop, { timeout: 30000 })
    const data = JSON.parse(readFileSync(report, 'utf8'))
    if (data.started !== true || data.bindingReady !== true) throw new Error('GUI startup or native binding verification failed')
    console.log(JSON.stringify(data))
    break
  }
  default: throw new Error('Usage: node scripts/desktop-wails.mjs install|bindings|build|build-packaged|check|test|run|smoke')
}
