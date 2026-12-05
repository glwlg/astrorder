import { spawnSync } from 'node:child_process'
import {
  chmodSync,
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs'
import { createHash } from 'node:crypto'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { verifyFrontendDist } from './verify-frontend-dist.mjs'
import { verifyOfficialPluginsDir } from './verify-local-release.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const desktop = path.join(root, 'desktop-wails')
const release = path.join(root, 'release')
const versions = JSON.parse(readFileSync(path.join(desktop, 'toolchain.json'), 'utf8'))

function parseArgs(argv) {
  let arch = process.arch === 'arm64' ? 'arm64' : 'amd64'
  let skipDmg = false
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--arch' && argv[i + 1]) {
      arch = argv[i + 1]
      i += 1
    } else if (argv[i] === '--skip-dmg') {
      skipDmg = true
    } else {
      throw new Error(`Unknown argument: ${argv[i]}. Usage: node scripts/build-macos.mjs [--arch arm64|amd64] [--skip-dmg]`)
    }
  }
  if (arch !== 'arm64' && arch !== 'amd64') {
    throw new Error(`Unsupported macOS arch "${arch}" (expected arm64 or amd64)`)
  }
  return { arch, skipDmg }
}

function readAppVersion() {
  if (process.env.ASTRORDER_VERSION?.trim()) {
    return process.env.ASTRORDER_VERSION.trim().replace(/^v/i, '')
  }
  const versionFile = path.join(root, 'VERSION')
  if (existsSync(versionFile)) {
    return readFileSync(versionFile, 'utf8').trim().replace(/^v/i, '')
  }
  return '0.1.0'
}

function readGitCommit() {
  if (process.env.ASTRORDER_COMMIT?.trim()) return process.env.ASTRORDER_COMMIT.trim()
  const res = spawnSync('git', ['-C', root, 'rev-parse', '--short', 'HEAD'], { encoding: 'utf8' })
  return res.status === 0 && res.stdout.trim() ? res.stdout.trim() : 'unknown'
}

function hashFile(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

function run(cmd, args, cwd, processEnv) {
  console.log(`> [${cwd || root}] ${cmd} ${args.join(' ')}`)
  const result = spawnSync(cmd, args, {
    cwd: cwd || root,
    env: processEnv,
    stdio: 'inherit',
    shell: false,
  })
  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new Error(`Command failed with exit code ${result.status}: ${cmd} ${args.join(' ')}`)
  }
}

function codesignBinary(targetPath, signingIdentity, entitlementsPath, isBundle = false) {
  const args = ['--force']
  if (signingIdentity) {
    args.push('--options', 'runtime', '--timestamp', '--sign', signingIdentity)
    if (entitlementsPath) {
      args.push('--entitlements', entitlementsPath)
    }
  } else {
    args.push('--sign', '-')
  }
  if (isBundle) {
    args.push('--preserve-metadata=entitlements')
  }
  args.push(targetPath)
  run('codesign', args, root, process.env)
}

function maybeNotarize(artifactPath, env) {
  const profile = env.APPLE_NOTARY_KEYCHAIN_PROFILE?.trim()
  const appleId = env.APPLE_ID?.trim()
  const appPassword = env.APPLE_APP_PASSWORD?.trim()
  const teamId = env.APPLE_TEAM_ID?.trim()

  if (profile) {
    run('xcrun', ['notarytool', 'submit', artifactPath, '--keychain-profile', profile, '--wait'], root, env)
    return true
  }
  if (appleId && appPassword && teamId) {
    run(
      'xcrun',
      [
        'notarytool',
        'submit',
        artifactPath,
        '--apple-id',
        appleId,
        '--password',
        appPassword,
        '--team-id',
        teamId,
        '--wait',
      ],
      root,
      env,
    )
    return true
  }
  return false
}

async function main() {
  if (process.platform !== 'darwin') {
    throw new Error('scripts/build-macos.mjs must run on macOS (Wails v3 AppKit/WKWebView requires Xcode CLT + CGO).')
  }

  const { arch, skipDmg } = parseArgs(process.argv.slice(2))
  const clangArch = arch === 'arm64' ? 'arm64' : 'x86_64'
  const appVersion = readAppVersion()
  const appCommit = readGitCommit()
  const appBuildDate = process.env.ASTRORDER_BUILD_DATE?.trim() || new Date().toISOString().replace(/\.\d+Z$/, 'Z')
  const appUpdateRepo = process.env.ASTRORDER_UPDATE_REPO?.trim() || 'glwlg/astrorder'
  const target = `darwin-${arch}`
  const goStage = path.join(root, '.runtime', `go-stage-${target}`)

  const baseEnv = {
    ...process.env,
    GOTOOLCHAIN: `go${versions.go}`,
    ASTRORDER_WAILS: '1',
    ASTRORDER_VERSION: appVersion,
    ASTRORDER_COMMIT: appCommit,
    ASTRORDER_BUILD_DATE: appBuildDate,
    ASTRORDER_UPDATE_REPO: appUpdateRepo,
  }
  const macGoEnv = {
    ...baseEnv,
    GOOS: 'darwin',
    GOARCH: arch,
    CGO_ENABLED: '1',
    CGO_CFLAGS: `${process.env.CGO_CFLAGS || ''} -arch ${clangArch}`.trim(),
    CGO_LDFLAGS: `${process.env.CGO_LDFLAGS || ''} -arch ${clangArch}`.trim(),
  }

  console.log(`=== Astrorder macOS (${target}) v${appVersion} 打包流程 ===`)

  // 1. Stage Go backend & daemon artifacts for darwin-<arch>
  console.log(`\n[1/8] 构建并校验 Go 构件 (${target})...`)
  run(process.execPath, ['scripts/stage-go-artifacts.js', '--target', target, '--output', goStage], root, baseEnv)

  // 2. Generate Wails bindings
  console.log('\n[2/8] 生成 Wails 原生绑定...')
  run('wails3', ['generate', 'bindings', '-b', '-i', '-names', '-d', 'assets/bindings', '.'], desktop, macGoEnv)

  // 3. Write minimal embedded placeholder (desktop shell serves unified server/frontend/dist from disk)
  console.log('\n[3/8] 准备桌面壳占位资源（单一前端构建模式）...')
  const embeddedApp = path.join(desktop, 'assets', 'app')
  rmSync(embeddedApp, { recursive: true, force: true })
  mkdirSync(embeddedApp, { recursive: true })
  writeFileSync(
    path.join(embeddedApp, 'index.html'),
    '<!doctype html><html><head><script type="module" crossorigin src="/assets/index.js"></script></head><body></body></html>\n',
  )

  // 4. Compile packaged Wails desktop binary for darwin/<arch>
  console.log(`\n[4/8] 编译正式版 macOS 桌面客户端 (${target})...`)
  const workDir = path.join(desktop, `build-macos-${arch}`)
  rmSync(workDir, { recursive: true, force: true })
  const appBundle = path.join(workDir, 'Astrorder.app')
  const contentsDir = path.join(appBundle, 'Contents')
  const macosDir = path.join(contentsDir, 'MacOS')
  const resourcesDir = path.join(contentsDir, 'Resources')
  const serverDir = path.join(resourcesDir, 'server')
  mkdirSync(macosDir, { recursive: true })
  mkdirSync(serverDir, { recursive: true })

  const desktopBin = path.join(macosDir, 'Astrorder')
  const desktopLdflags = [
    '-s -w',
    '-X main.defaultPackaged=true',
    `-X main.appVersion=${appVersion}`,
    `-X main.appCommit=${appCommit}`,
    `-X main.appBuildDate=${appBuildDate}`,
    `-X main.appUpdateRepo=${appUpdateRepo}`,
  ].join(' ')
  run(
    'go',
    ['build', '-trimpath', '-tags', 'production', '-ldflags', desktopLdflags, '-o', desktopBin, '.'],
    desktop,
    macGoEnv,
  )
  chmodSync(desktopBin, 0o755)

  // 5. Assemble Astrorder.app Info.plist, icon, server binaries, frontend/dist, connectors & plugins
  console.log('\n[5/8] 编排 Astrorder.app 目录结构...')
  const plistTemplate = readFileSync(path.join(desktop, 'assets', 'Info.plist.tmpl'), 'utf8')
  const plistContent = plistTemplate
    .replaceAll('{{VERSION}}', appVersion)
    .replaceAll('{{BUILD_VERSION}}', `${appVersion}.${appCommit}`)
  writeFileSync(path.join(contentsDir, 'Info.plist'), plistContent)

  const icnsSrc = path.join(desktop, 'build', 'darwin', 'AppIcon.icns')
  if (!existsSync(icnsSrc)) {
    throw new Error('Missing desktop-wails/build/darwin/AppIcon.icns. Run python3 scripts/build_brand_icons.py first.')
  }
  cpSync(icnsSrc, path.join(resourcesDir, 'AppIcon.icns'))

  const serverBin = path.join(serverDir, 'bin')
  mkdirSync(serverBin, { recursive: true })
  cpSync(goStage, serverBin, { recursive: true })
  const macCoreBins = [
    'astrorder-sessiond',
    'astrorder-app',
    'astrorderctl',
    'astrorder-agent',
  ]
  const macOptionalBins = [
    'astrorder-helper',
    'astrorder-model-helper',
    'astrorder-memory-helper',
  ]
  const macInstalledBins = [
    ...macCoreBins,
    ...macOptionalBins.filter((name) => existsSync(path.join(serverBin, name))),
  ]
  for (const binName of macInstalledBins) {
    chmodSync(path.join(serverBin, binName), 0o755)
  }

  // Connectors
  const codexDest = path.join(serverDir, 'connectors', 'codex', 'codex-plugin')
  mkdirSync(path.dirname(codexDest), { recursive: true })
  cpSync(path.join(root, 'connectors', 'codex', 'codex-plugin'), codexDest, { recursive: true })

  const hermesSource = path.join(root, 'connectors', 'hermes')
  const hermesDest = path.join(serverDir, '.hermes', 'plugins', 'astrorder-hermes')
  mkdirSync(hermesDest, { recursive: true })
  cpSync(path.join(hermesSource, 'plugin_loader.py'), path.join(hermesDest, '__init__.py'))
  cpSync(path.join(hermesSource, 'plugin.yaml'), path.join(hermesDest, 'plugin.yaml'))
  cpSync(path.join(hermesSource, 'astrorder_hermes_plugin'), path.join(hermesDest, 'astrorder_hermes_plugin'), {
    recursive: true,
    filter: (source) => path.basename(source) !== '__pycache__' && !/\.(pyc|pyo)$/.test(source),
  })

  // Browser/PWA frontend build (separate from Wails desktop build)
  const browserEnv = { ...baseEnv }
  delete browserEnv.ASTRORDER_WAILS
  delete browserEnv.ASTRORDER_OUT_DIR
  run('npm', ['run', 'build'], path.join(root, 'frontend'), browserEnv)
  const frontDist = path.join(serverDir, 'frontend', 'dist')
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

  const favDest = path.join(serverDir, 'frontend', 'public', 'favicon.ico')
  mkdirSync(path.dirname(favDest), { recursive: true })
  cpSync(path.join(root, 'frontend', 'public', 'favicon.ico'), favDest)

  // Official ESM plugins (exclude any Windows-only .exe helper binaries on macOS)
  run(process.execPath, ['scripts/build-official-plugins.mjs'], root, baseEnv)
  const officialPluginsSrc = path.join(root, 'plugins', 'official-dist')
  const officialPluginsDest = path.join(serverDir, 'plugins', 'official')
  mkdirSync(path.dirname(officialPluginsDest), { recursive: true })
  cpSync(officialPluginsSrc, officialPluginsDest, {
    recursive: true,
    filter: (source) => !source.toLowerCase().endsWith('.exe'),
  })
  const verifiedPlugins = verifyOfficialPluginsDir(officialPluginsDest, officialPluginsSrc)

  cpSync(path.join(root, 'tools', 'browser_extension'), path.join(serverDir, 'tools', 'browser_extension'), {
    recursive: true,
    filter: (source) => !source.endsWith('.test.mjs'),
  })

  // 6. Inside-out code signing (Developer ID if configured, otherwise Ad-hoc)
  const signingIdentity = process.env.APPLE_SIGNING_IDENTITY?.trim() || ''
  const entitlements = path.join(desktop, 'assets', 'entitlements.plist')
  console.log(`\n[6/8] 代码签名 (${signingIdentity ? 'Developer ID Hardened Runtime' : 'Ad-hoc'})...`)
  for (const binName of macInstalledBins) {
    codesignBinary(path.join(serverBin, binName), signingIdentity, '')
  }
  codesignBinary(desktopBin, signingIdentity, signingIdentity ? entitlements : '')
  if (signingIdentity) {
    run(
      'codesign',
      ['--force', '--options', 'runtime', '--timestamp', '--entitlements', entitlements, '--sign', signingIdentity, appBundle],
      root,
      process.env,
    )
  } else {
    run('codesign', ['--force', '--sign', '-', appBundle], root, process.env)
  }
  run('codesign', ['--verify', '--verbose=2', appBundle], root, process.env)

  // 7. Create .zip (for online self-update) and .dmg (for manual drag-to-Applications)
  console.log('\n[7/8] 生成 .zip 更新归档与 .dmg 安装映像...')
  mkdirSync(release, { recursive: true })
  const zipPath = path.join(release, `Astrorder-${appVersion}-${target}.zip`)
  const dmgPath = path.join(release, `Astrorder-${appVersion}-${target}.dmg`)
  rmSync(zipPath, { force: true })
  rmSync(dmgPath, { force: true })

  run('ditto', ['-c', '-k', '--sequesterRsrc', '--keepParent', appBundle, zipPath], workDir, process.env)

  let dmgCreated = false
  if (!skipDmg) {
    const dmgRoot = path.join(workDir, 'dmg-root')
    mkdirSync(dmgRoot, { recursive: true })
    run('ditto', [appBundle, path.join(dmgRoot, 'Astrorder.app')], workDir, process.env)
    symlinkSync('/Applications', path.join(dmgRoot, 'Applications'))
    run(
      'hdiutil',
      ['create', '-volname', `Astrorder ${appVersion}`, '-srcfolder', dmgRoot, '-ov', '-format', 'ULMO', dmgPath],
      workDir,
      process.env,
    )
    if (signingIdentity) {
      run('codesign', ['--force', '--timestamp', '--sign', signingIdentity, dmgPath], root, process.env)
    }
    dmgCreated = true
  }

  // 8. Optional Apple notarization & stapling
  let notarized = false
  if (signingIdentity) {
    console.log('\n[8/8] 检查 Apple 公证配置...')
    if (maybeNotarize(zipPath, process.env)) {
      notarized = true
      if (dmgCreated && maybeNotarize(dmgPath, process.env)) {
        run('xcrun', ['stapler', 'staple', dmgPath], root, process.env)
      }
    } else {
      console.log('未检测到公证凭据（APPLE_NOTARY_KEYCHAIN_PROFILE 或 APPLE_ID/APPLE_APP_PASSWORD/APPLE_TEAM_ID），跳过公证。')
    }
  } else {
    console.log('\n[8/8] 当前为 Ad-hoc 签名构建，跳过 Apple 公证。')
  }

  const summary = {
    version: appVersion,
    commit: appCommit,
    platform: 'darwin',
    arch,
    signed: Boolean(signingIdentity),
    notarized,
    zip: {
      path: zipPath,
      filename: path.basename(zipPath),
      size: statSync(zipPath).size,
      sha256: hashFile(zipPath),
    },
    ...(dmgCreated
      ? {
          dmg: {
            path: dmgPath,
            filename: path.basename(dmgPath),
            size: statSync(dmgPath).size,
            sha256: hashFile(dmgPath),
          },
        }
      : {}),
    officialPluginsCount: verifiedPlugins.count,
    timestamp: new Date().toISOString(),
  }

  rmSync(workDir, { recursive: true, force: true })
  writeFileSync(path.join(release, `macos-${arch}-manifest.json`), JSON.stringify(summary, null, 2) + '\n')
  console.log('\n=== macOS 打包完成 ===')
  console.log(JSON.stringify(summary, null, 2))
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((err) => {
    console.error('Build macOS error:', err)
    process.exit(1)
  })
}
