import { spawnSync } from 'node:child_process'
import { cpSync, createReadStream, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { prepareWailsImeFix } from './wails-ime-fix.mjs'
import { verifyFrontendDist } from './verify-frontend-dist.mjs'
import { verifyOfficialPluginsDir } from './verify-local-release.mjs'
import { packDirectoryTarGz, writeTarGz } from './lib-archive.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const desktop = path.join(root, 'desktop-wails')
const release = path.join(root, 'release')
const versions = JSON.parse(readFileSync(path.join(desktop, 'toolchain.json'), 'utf8'))
const windows = process.platform === 'win32'
const nodeDir = path.join(root, '.tools', 'wails', `node-v${versions.node}-win-x64`)
const hasLocalNode = windows && existsSync(path.join(nodeDir, 'node.exe'))
const node = hasLocalNode ? path.join(nodeDir, 'node.exe') : process.execPath
const npm = hasLocalNode ? path.join(nodeDir, 'node_modules', 'npm', 'bin', 'npm-cli.js') : (windows ? 'npm.cmd' : 'npm')
const localWails = path.join(root, '.tools', 'wails', 'bin', 'wails3.exe')
const wails = windows && existsSync(localWails) ? localWails : 'wails3'
function resolveMakensis() {
  if (!windows) return 'makensis'
  const candidates = [
    path.join(root, '.tools', 'nsis', 'makensis.exe'),
    path.join(process.env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)', 'NSIS', 'makensis.exe'),
    path.join(process.env.ProgramFiles || 'C:\\Program Files', 'NSIS', 'makensis.exe'),
  ]
  for (const candidate of candidates) {
    if (existsSync(candidate)) return candidate
  }
  return 'makensis'
}
const makensis = resolveMakensis()
const goStage = path.join(root, '.runtime', 'go-stage')

function readAppVersion() {
  if (process.env.ASTRORDER_VERSION?.trim()) return process.env.ASTRORDER_VERSION.trim().replace(/^v/i, '')
  const versionFile = path.join(root, 'VERSION')
  if (existsSync(versionFile)) return readFileSync(versionFile, 'utf8').trim().replace(/^v/i, '')
  return '0.1.0'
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
// Same environment as scripts/desktop-wails.mjs: pinned Go toolchain and the
// Wails frontend build flag (disables the PWA service worker inside WebView2).
const env = {
  ...process.env,
  GOTOOLCHAIN: `go${versions.go}`,
  ASTRORDER_WAILS: '1',
  ASTRORDER_VERSION: appVersion,
  ASTRORDER_COMMIT: appCommit,
  ASTRORDER_BUILD_DATE: appBuildDate,
  ASTRORDER_UPDATE_REPO: appUpdateRepo,
}
const windowsEnv = { ...env, GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' }

function hashFile(filePath) {
  const content = readFileSync(filePath)
  return createHash('sha256').update(content).digest('hex')
}

function run(cmd, args, cwd, processEnv = env) {
  console.log(`> [${cwd || process.cwd()}] ${cmd} ${args.join(' ')}`)
  const useCmdWrapper = windows && /\.(cmd|bat)$/i.test(cmd)
  const finalCmd = useCmdWrapper ? (process.env.ComSpec || 'cmd.exe') : cmd
  const finalArgs = useCmdWrapper ? ['/d', '/s', '/c', cmd, ...args] : args
  const result = spawnSync(finalCmd, finalArgs, { cwd: cwd || root, env: processEnv, stdio: 'inherit', shell: false, windowsHide: true })
  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new Error(`Command failed with exit code ${result.status}: ${cmd} ${args.join(' ')}`)
  }
}

async function verifyStage(stageDir) {
  const manifestPath = path.join(stageDir, 'SHA256SUMS')
  if (!existsSync(manifestPath)) throw new Error('Missing SHA256SUMS in stage')
  const manifest = readFileSync(manifestPath, 'utf8')
  const lines = manifest.trim().split(/\r?\n/)
  const checked = []
  for (const line of lines) {
    const parts = line.trim().split(/\s+/)
    if (parts.length < 2) continue
    const expectedHash = parts[0]
    const relativeFile = parts[1].replace(/^\*/, '')
    const fullPath = path.join(stageDir, relativeFile)
    if (!existsSync(fullPath)) throw new Error(`Stage artifact missing: ${relativeFile}`)
    const actualHash = hashFile(fullPath)
    if (actualHash !== expectedHash) {
      throw new Error(`Checksum mismatch for ${relativeFile}: expected ${expectedHash}, got ${actualHash}`)
    }
    checked.push({ file: relativeFile, hash: actualHash, size: statSync(fullPath).size })
  }
  return checked
}

export function stageOfficialPluginsForInstaller(srcDist, pkgDir) {
  verifyOfficialPluginsDir(srcDist)
  const destDir = path.join(pkgDir, 'server', 'plugins', 'official')
  rmSync(destDir, { recursive: true, force: true })
  mkdirSync(path.dirname(destDir), { recursive: true })
  cpSync(srcDist, destDir, { recursive: true })
  return verifyOfficialPluginsDir(destDir, srcDist)
}

async function main() {
  console.log('=== Astrorder Wails 3 候选安装器构建流程 ===')

  if (!windows && process.platform !== 'linux') throw new Error('Windows and WSL/Linux build hosts are supported.')
  // Rebuild the canonical kernel artifacts before packaging source changes.
  console.log('\n[1/7] 构建并验证 Go 阶段构件...')
  run(node, ['scripts/stage-go-artifacts.js'], root)
  const verifiedArtifacts = await verifyStage(goStage)
  console.log(`已成功验证 ${verifiedArtifacts.length} 个基础构件及其 SHA256。`)

  // 2. 生成 Wails bindings
  console.log('\n[2/7] 生成 Wails 原生绑定...')
  // Must match scripts/desktop-wails.mjs: the shell embeds assets/bindings.
  run(wails, ['generate', 'bindings', '-b', '-i', '-names', '-d', 'assets/bindings', '.'], desktop, windowsEnv)

  // 3. 写入极简桌面占位 index.html（桌面壳运行时直接读取 server/frontend/dist，消除 18 MB 重复嵌入）
  console.log('\n[3/7] 准备桌面壳占位资源（单一前端构建模式）...')
  const embeddedApp = path.join(desktop, 'assets', 'app')
  rmSync(embeddedApp, { recursive: true, force: true })
  mkdirSync(embeddedApp, { recursive: true })
  writeFileSync(
    path.join(embeddedApp, 'index.html'),
    '<!doctype html><html><head><script type="module" crossorigin src="/assets/index.js"></script></head><body></body></html>\n',
  )

  // 4. 编译 Wails 正式版 Astrorder.exe
  console.log('\n[4/7] 编译正式版 Wails 桌面客户端 Astrorder.exe...')
  const pkgDir = path.join(desktop, 'build-package')
  rmSync(pkgDir, { recursive: true, force: true })
  mkdirSync(pkgDir, { recursive: true })
  const astrorderExe = path.join(pkgDir, 'Astrorder.exe')

  run(wails, ['generate', 'syso', '-arch', 'amd64', '-icon', 'assets/app.ico', '-manifest', 'assets/windows.manifest', '-out', 'rsrc_windows_amd64.syso'], desktop)

  const imeFix = prepareWailsImeFix(desktop, windowsEnv)
  const desktopLdflags = `-H=windowsgui -s -w -X main.defaultPackaged=true -X main.appVersion=${appVersion} -X main.appCommit=${appCommit} -X main.appBuildDate=${appBuildDate} -X main.appUpdateRepo=${appUpdateRepo}`
  try {
    run('go', [
      'build',
      '-modfile', imeFix.modfile,
      '-trimpath',
      '-tags', 'production',
      '-ldflags', desktopLdflags,
      '-o', astrorderExe,
      '.'
    ], desktop, imeFix.env)
  } finally {
    imeFix.cleanup()
  }

  if (!existsSync(astrorderExe)) throw new Error('Astrorder.exe build failed')
  const exeHash = hashFile(astrorderExe)
  console.log(`Astrorder.exe 编译成功，大小: ${(statSync(astrorderExe).size / 1024 / 1024).toFixed(2)} MB, SHA256: ${exeHash}`)

  // 5. 编排打包目录 build-package
  console.log('\n[5/7] 编排安装器文件树 (server/bin, connectors, plugins, dist)...')

  // 5.1 server/bin
  const serverBin = path.join(pkgDir, 'server', 'bin')
  mkdirSync(serverBin, { recursive: true })
  cpSync(goStage, serverBin, { recursive: true })

  // 5.2 connectors/codex/codex-plugin
  const codexDest = path.join(pkgDir, 'server', 'connectors', 'codex', 'codex-plugin')
  mkdirSync(path.dirname(codexDest), { recursive: true })
  cpSync(path.join(root, 'connectors', 'codex', 'codex-plugin'), codexDest, { recursive: true })

  // 5.3 Bundle Hermes under its installed plugin discovery path.
  const hermesSource = path.join(root, 'connectors', 'hermes')
  const hermesPluginDest = path.join(pkgDir, 'server', '.hermes', 'plugins', 'astrorder-hermes')
  const hermesPackage = 'astrorder_hermes_plugin'
  mkdirSync(hermesPluginDest, { recursive: true })
  cpSync(path.join(hermesSource, 'plugin_loader.py'), path.join(hermesPluginDest, '__init__.py'))
  cpSync(path.join(hermesSource, 'plugin.yaml'), path.join(hermesPluginDest, 'plugin.yaml'))
  cpSync(path.join(hermesSource, hermesPackage), path.join(hermesPluginDest, hermesPackage), {
    recursive: true,
    filter: source => path.basename(source) !== '__pycache__' && !/\.(pyc|pyo)$/.test(source),
  })

  // Single unified frontend build shared by both desktop shell (via disk FS) and browser/PWA.
  const browserEnv = { ...env }
  delete browserEnv.ASTRORDER_WAILS
  delete browserEnv.ASTRORDER_OUT_DIR
  run(hasLocalNode ? node : npm, hasLocalNode ? [npm, 'run', 'build'] : ['run', 'build'], path.join(root, 'frontend'), browserEnv)
  verifyFrontendDist(path.join(root, 'frontend', 'dist'), { mode: 'browser' })

  // 5.4 frontend/dist (keep only 'default' studio-robots bundled; remaining 9 characters load on demand)
  const frontDist = path.join(pkgDir, 'server', 'frontend', 'dist')
  mkdirSync(path.dirname(frontDist), { recursive: true })
  const srcRobotsDir = path.join(root, 'frontend', 'dist', 'studio-robots')
  cpSync(path.join(root, 'frontend', 'dist'), frontDist, {
    recursive: true,
    filter: (source) => {
      const rel = path.relative(srcRobotsDir, source)
      if (!rel || rel.startsWith('..') || path.isAbsolute(rel)) return true
      const topDir = rel.split(path.sep)[0]
      return topDir === 'default'
    },
  })
  verifyFrontendDist(frontDist, { mode: 'browser' })

  // 5.5 favicon.ico
  const favDest = path.join(pkgDir, 'server', 'frontend', 'public', 'favicon.ico')
  mkdirSync(path.dirname(favDest), { recursive: true })
  cpSync(path.join(root, 'frontend', 'public', 'favicon.ico'), favDest)

  // 5.6 构建并编排官方 ESM 插件 (server/plugins/official)
  run(node, ['scripts/build-official-plugins.mjs'], root)
  const officialPluginsSrc = path.join(root, 'plugins', 'official-dist')
  const verifiedPlugins = stageOfficialPluginsForInstaller(officialPluginsSrc, pkgDir)
  console.log(`已成功编排并校验 ${verifiedPlugins.count} 个官方 ESM 插件。`)

  cpSync(path.join(root, 'tools', 'browser_extension'), path.join(pkgDir, 'server', 'tools', 'browser_extension'), {
    recursive: true, filter: source => !source.endsWith('.test.mjs'),
  })

  // 5.7 生成组件级增量更新分包与 server/component-state.json（Windows 后续在线更新仅下载变更组件）
  const deltaOutDir = path.join(release, 'delta')
  rmSync(deltaOutDir, { recursive: true, force: true })
  mkdirSync(deltaOutDir, { recursive: true })

  const frontendPack = packDirectoryTarGz(frontDist, path.join(deltaOutDir, 'astrorder-frontend.tar.gz'))
  const pluginsDestDir = path.join(pkgDir, 'server', 'plugins', 'official')
  const pluginsPack = packDirectoryTarGz(pluginsDestDir, path.join(deltaOutDir, 'astrorder-plugins-official.tar.gz'))

  writeFileSync(
    path.join(pkgDir, 'server', 'component-state.json'),
    JSON.stringify(
      {
        version: appVersion,
        components: {
          frontend: frontendPack.contentSha256,
          'plugins-official': pluginsPack.contentSha256,
        },
      },
      null,
      2,
    ) + '\n',
  )

  const packFileGroup = (archiveName, relPaths) => {
    const entries = []
    const files = {}
    for (const rel of relPaths) {
      const fullPath = path.join(pkgDir, ...rel.split('/'))
      files[rel] = hashFile(fullPath)
      entries.push({ name: rel, filePath: fullPath, mode: 0o755 })
    }
    const packed = writeTarGz(path.join(deltaOutDir, archiveName), entries)
    return { filename: archiveName, sha256: packed.sha256, size: packed.size, kind: 'files-tar-gz', files }
  }

  const deltaMeta = {
    version: appVersion,
    delta: {
      frontend: {
        filename: 'astrorder-frontend.tar.gz',
        sha256: frontendPack.sha256,
        size: frontendPack.size,
        kind: 'dir-tar-gz',
        target: 'server/frontend/dist',
        content_sha256: frontendPack.contentSha256,
      },
      'plugins-official': {
        filename: 'astrorder-plugins-official.tar.gz',
        sha256: pluginsPack.sha256,
        size: pluginsPack.size,
        kind: 'dir-tar-gz',
        target: 'server/plugins/official',
        content_sha256: pluginsPack.contentSha256,
      },
      'windows-amd64-desktop': packFileGroup('astrorder-delta-windows-amd64-desktop.tar.gz', ['Astrorder.exe']),
      'windows-amd64-app': packFileGroup('astrorder-delta-windows-amd64-app.tar.gz', ['server/bin/astrorder-app.exe']),
      'windows-amd64-sessiond': packFileGroup('astrorder-delta-windows-amd64-sessiond.tar.gz', ['server/bin/astrorder-sessiond.exe']),
      'windows-amd64-tools': packFileGroup('astrorder-delta-windows-amd64-tools.tar.gz', [
        'server/bin/astrorderctl.exe',
        'server/bin/astrorder-agent.exe',
      ]),
    },
  }
  writeFileSync(path.join(deltaOutDir, 'delta-meta.json'), JSON.stringify(deltaMeta, null, 2) + '\n')

  // 再次核对 staged 出来的 server/bin SHA256 确保无损
  await verifyStage(serverBin)

  // 6. 调用 NSIS 编译打包
  console.log('\n[6/7] 执行 NSIS 编译安装器...')
  mkdirSync(release, { recursive: true })
  const nsiScript = path.join(desktop, 'installer.nsi')
  const flagPrefix = windows ? '/' : '-'
  run(makensis, [`${flagPrefix}INPUTCHARSET`, 'UTF8', `${flagPrefix}DPRODUCT_VERSION=${appVersion}`, nsiScript], desktop)

  const installerExe = path.join(release, `Astrorder-Setup-${appVersion}.exe`)
  if (!existsSync(installerExe)) throw new Error('Installer generation failed')

  // 7. 计算安装器 SHA256 和大小
  console.log('\n[7/7] 产出验证与摘要统计...')
  const installerHash = hashFile(installerExe)
  const installerSize = statSync(installerExe).size

  // 清理临时打包目录
  rmSync(pkgDir, { recursive: true, force: true })

  const summary = {
    version: appVersion,
    commit: appCommit,
    platform: 'windows',
    arch: 'amd64',
    installerPath: installerExe,
    filename: path.basename(installerExe),
    fileSize: installerSize,
    fileSizeMB: (installerSize / (1024 * 1024)).toFixed(2) + ' MB',
    sha256: installerHash,
    executableSha256: exeHash,
    baseArtifactsCount: verifiedArtifacts.length,
    officialPluginsCount: verifiedPlugins.count,
    officialPlugins: verifiedPlugins.plugins.map((p) => p.id),
    timestamp: new Date().toISOString()
  }

  const manifestOutput = path.join(release, 'installer-manifest.json')
  writeFileSync(manifestOutput, JSON.stringify(summary, null, 2))

  console.log('\n=== 安装器构建完成 ===')
  console.log(JSON.stringify(summary, null, 2))
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch(err => {
    console.error('Build installer error:', err)
    process.exit(1)
  })
}
