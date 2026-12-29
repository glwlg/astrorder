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
import { ensureGhosttyNativeLib } from './desktop-mygo.mjs'
import { verifyFrontendDist } from './verify-frontend-dist.mjs'
import { verifyOfficialPluginsDir } from './verify-local-release.mjs'
import { verifyWebSentinelExtDist } from './build-web-sentinel-ext.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const desktop = path.join(root, 'desktop-wails')
const mygoDir = path.join(root, 'astrorder-mygo')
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
    throw new Error('scripts/build-macos.mjs must run on macOS (codesign, ditto, and hdiutil require macOS).')
  }

  const { arch, skipDmg } = parseArgs(process.argv.slice(2))
  const appVersion = readAppVersion()
  const appCommit = readGitCommit()
  const appBuildDate = process.env.ASTRORDER_BUILD_DATE?.trim() || new Date().toISOString().replace(/\.\d+Z$/, 'Z')
  const appUpdateRepo = process.env.ASTRORDER_UPDATE_REPO?.trim() || 'glwlg/astrorder'
  const target = `darwin-${arch}`
  const goStage = path.join(root, '.runtime', `go-stage-${target}`)

  const baseEnv = {
    ...process.env,
    GOTOOLCHAIN: `go${versions.go}`,
    ASTRORDER_VERSION: appVersion,
    ASTRORDER_COMMIT: appCommit,
    ASTRORDER_BUILD_DATE: appBuildDate,
    ASTRORDER_UPDATE_REPO: appUpdateRepo,
  }
  const macGoEnv = {
    ...baseEnv,
    GOOS: 'darwin',
    GOARCH: arch,
    CGO_ENABLED: '0',
  }

  console.log(`=== Astrorder MyGo macOS (${target}) v${appVersion} 打包流程 ===`)

  // 1. Stage Go backend & daemon artifacts for darwin-<arch>
  console.log(`\n[1/7] 构建并校验 Go 构件 (${target})...`)
  run(process.execPath, ['scripts/stage-go-artifacts.js', '--target', target, '--output', goStage], root, baseEnv)

  // 2. Compile packaged pure MyGo macOS desktop binary for darwin/<arch>
  console.log(`\n[2/7] 编译正式版 MyGo macOS 原生桌面客户端 (${target})...`)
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
    '-X github.com/egoist/mygo.production=1',
    '-X github.com/egoist/mygo.packageName=Astrorder',
    `-X github.com/egoist/mygo.packageVersion=${appVersion}`,
    '-X github.com/egoist/mygo.packageIdentifier=com.astrorder.desktop',
    `-X main.appVersion=${appVersion}`,
    `-X main.appCommit=${appCommit}`,
    `-X main.appBuildDate=${appBuildDate}`,
    `-X main.appUpdateRepo=${appUpdateRepo}`,
  ].join(' ')
  run(
    'go',
    ['build', '-trimpath', '-ldflags', desktopLdflags, '-o', desktopBin, '.'],
    mygoDir,
    macGoEnv,
  )
  chmodSync(desktopBin, 0o755)

  // 3. Bundle SHA-256 verified libghostty-vt.dylib into Contents/Resources (mygo.PathResources)
  console.log(`\n[3/7] 准备并校验原生终端动态库 libghostty-vt.dylib (${target})...`)
  const ghosttyLib = await ensureGhosttyNativeLib('darwin', arch, resourcesDir, { allowMissingOffline: false })
  chmodSync(ghosttyLib.path, 0o755)
  console.log(`libghostty-vt.dylib 就绪 (${ghosttyLib.source}, ${(ghosttyLib.size / 1024 / 1024).toFixed(2)} MB, SHA256: ${ghosttyLib.sha256})`)

  // 4. Assemble Astrorder.app Info.plist, icon, server binaries, frontend/dist, mygo-web, connectors & plugins
  console.log('\n[4/7] 编排 Astrorder.app 目录结构...')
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

  // MyGo WebAssembly bundle (Resources/server/frontend/mygo-web -> /mygo/)
  run(process.execPath, ['scripts/desktop-mygo.mjs', 'build-wasm'], root, browserEnv)
  const mygoWebSrc = path.join(mygoDir, 'dist', 'web')
  const mygoWebDest = path.join(serverDir, 'frontend', 'mygo-web')
  rmSync(mygoWebDest, { recursive: true, force: true })
  mkdirSync(path.dirname(mygoWebDest), { recursive: true })
  cpSync(mygoWebSrc, mygoWebDest, { recursive: true })
  for (const reqFile of ['index.html', 'wasm_exec.js', 'astrorder.wasm']) {
    const fp = path.join(mygoWebDest, reqFile)
    if (!existsSync(fp) || !statSync(fp).isFile() || statSync(fp).size === 0) {
      throw new Error(`Staged macOS MyGo WASM bundle missing ${reqFile}`)
    }
  }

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

  // Web Sentinel unpacked MV3 browser extension (server/extensions/web-sentinel/dist)
  run(process.execPath, ['scripts/build-web-sentinel-ext.mjs'], root, baseEnv)
  const webSentinelExtSrc = path.join(root, 'extensions', 'web-sentinel', 'dist')
  const webSentinelExtDest = path.join(serverDir, 'extensions', 'web-sentinel', 'dist')
  rmSync(webSentinelExtDest, { recursive: true, force: true })
  mkdirSync(path.dirname(webSentinelExtDest), { recursive: true })
  cpSync(webSentinelExtSrc, webSentinelExtDest, { recursive: true })
  const verifiedWebSentinelExt = verifyWebSentinelExtDist(webSentinelExtDest)

  cpSync(path.join(root, 'tools', 'browser_extension'), path.join(serverDir, 'tools', 'browser_extension'), {
    recursive: true,
    filter: (source) => !source.endsWith('.test.mjs'),
  })

  // 5. Inside-out code signing (Developer ID if configured, otherwise Ad-hoc)
  const signingIdentity = process.env.APPLE_SIGNING_IDENTITY?.trim() || ''
  const entitlements = path.join(desktop, 'assets', 'entitlements.plist')
  console.log(`\n[5/7] 代码签名 (${signingIdentity ? 'Developer ID Hardened Runtime' : 'Ad-hoc'})...`)
  for (const binName of macInstalledBins) {
    codesignBinary(path.join(serverBin, binName), signingIdentity, '')
  }
  codesignBinary(ghosttyLib.path, signingIdentity, '')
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

  // 6. Create .zip (for online self-update) and .dmg (for manual drag-to-Applications)
  console.log('\n[6/7] 生成 .zip 更新归档与 .dmg 安装映像...')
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

  // 7. Optional Apple notarization & stapling
  let notarized = false
  if (signingIdentity) {
    console.log('\n[7/7] 检查 Apple 公证配置...')
    if (maybeNotarize(zipPath, process.env)) {
      notarized = true
      if (dmgCreated && maybeNotarize(dmgPath, process.env)) {
        run('xcrun', ['stapler', 'staple', dmgPath], root, process.env)
      }
    } else {
      console.log('未检测到公证凭据（APPLE_NOTARY_KEYCHAIN_PROFILE 或 APPLE_ID/APPLE_APP_PASSWORD/APPLE_TEAM_ID），跳过公证。')
    }
  } else {
    console.log('\n[7/7] 当前为 Ad-hoc 签名构建，跳过 Apple 公证。')
  }

  const summary = {
    version: appVersion,
    commit: appCommit,
    framework: 'mygo',
    platform: 'darwin',
    arch,
    signed: Boolean(signingIdentity),
    notarized,
    ghosttyDylibSha256: ghosttyLib.sha256,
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
    webSentinelExtFilesCount: verifiedWebSentinelExt.fileCount,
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
