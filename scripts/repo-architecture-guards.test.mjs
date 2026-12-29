import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function readText(relPath) {
  return readFileSync(path.join(ROOT, relPath), 'utf8')
}

function walkFiles(dir, exts) {
  const out = []
  if (!existsSync(dir)) return out
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === 'node_modules' || entry.name === 'dist' || entry.name === '.git') continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...walkFiles(full, exts))
    } else if (entry.isFile() && exts.some((e) => entry.name.endsWith(e))) {
      out.push(full)
    }
  }
  return out
}

test('dual-kernel boundary: no legacy Python daemon/app backend copy in working tree', () => {
  const forbiddenPaths = [
    'backend',
    'session_daemon.py',
    'session-daemon-py',
    'app_server.py',
  ]
  for (const rel of forbiddenPaths) {
    assert.equal(existsSync(path.join(ROOT, rel)), false, `Legacy Python path must not exist: ${rel}`)
  }
})

test('host connector assets: connectors/hermes and connectors/codex/codex-plugin must remain intact', () => {
  assert.equal(existsSync(path.join(ROOT, 'connectors/hermes')), true, 'connectors/hermes host plugin must not be deleted')
  assert.equal(existsSync(path.join(ROOT, 'connectors/codex/codex-plugin')), true, 'connectors/codex/codex-plugin must not be deleted')
})

test('dual-kernel boundary: app-server-go and session-daemon-go are isolated and communicate only via contracts', () => {
  const appMod = readText('app-server-go/go.mod')
  const daemonMod = readText('session-daemon-go/go.mod')

  assert.match(appMod, /astrorder\.dev\/contracts/, 'app-server-go must depend on contracts')
  assert.match(daemonMod, /astrorder\.dev\/contracts/, 'session-daemon-go must depend on contracts')
  assert.doesNotMatch(appMod, /astrorder\.dev\/session-daemon/, 'app-server-go must not import session-daemon-go directly')
  assert.doesNotMatch(daemonMod, /astrorder\.dev\/app-server/, 'session-daemon-go must not import app-server-go directly')
})

test('cross-stack Agent engine registry parity across all 10 frontend, Go store/toolchain/envtarget/lifecycle/connections, and protobuf slots', () => {
  // 1. Frontend AGENT_ENGINE_REGISTRY
  const feRegSrc = readText('frontend/src/features/plugins/agentEngineRegistry.ts')
  const feKinds = [...feRegSrc.matchAll(/kind:\s*'([a-z0-9_-]+)'/g)].map((m) => m[1]).sort()
  assert.ok(feKinds.length >= 4, `Expected >=4 frontend agent kinds, got ${feKinds}`)

  // 2. Frontend AgentBrandIcon labels
  const brandSrc = readText('frontend/src/components/AgentBrandIcon.tsx')
  for (const kind of feKinds) {
    assert.match(brandSrc, new RegExp(`kind\\s*===\\s*'${kind}'`), `AgentBrandIcon.tsx missing brand handling for '${kind}'`)
  }

  // 3. Go store.AgentKinds + CanonicalAgentKind usage in current_agents.go
  const storeSrc = readText('app-server-go/internal/store/plugin_settings.go')
  const storeMatch = storeSrc.match(/var\s+AgentKinds\s*=\s*\[\]string\{([^}]+)\}/)
  assert.ok(storeMatch, 'store/plugin_settings.go must define AgentKinds')
  const storeKinds = [...storeMatch[1].matchAll(/"([a-z0-9_-]+)"/g)].map((m) => m[1]).sort()
  assert.deepEqual(storeKinds, feKinds, 'store.AgentKinds must match frontend AGENT_ENGINE_REGISTRY')

  const curAgentsSrc = readText('app-server-go/internal/store/current_agents.go')
  assert.match(curAgentsSrc, /CanonicalAgentKind/, 'store/current_agents.go must normalize agent kinds via CanonicalAgentKind instead of hardcoded branches')

  // 4. Go toolchain.registeredAgentEngines
  const tcSrc = readText('app-server-go/internal/toolchain/agent_registry.go')
  const tcKinds = [...tcSrc.matchAll(/\n\t\tKind:\s*"([a-z0-9_-]+)"/g)].map((m) => m[1]).sort()
  assert.deepEqual(tcKinds, feKinds, 'toolchain.registeredAgentEngines must match frontend AGENT_ENGINE_REGISTRY')

  // 5. Go envtarget.Paths
  const envSrc = readText('app-server-go/internal/envtarget/envtarget.go')
  const pathsBlock = envSrc.match(/type\s+Paths\s+struct\s*\{([^}]+)\}/)
  assert.ok(pathsBlock, 'envtarget.go must define Paths struct')
  const pathsText = pathsBlock[1].toLowerCase()
  for (const kind of feKinds) {
    assert.ok(pathsText.includes(kind), `envtarget.Paths missing home directory field for '${kind}'`)
  }

  // 6. Go lifecycle/daemon_config.go (EnsureDaemonConfig / UpsertLocalRuntime)
  const daemonCfgSrc = readText('app-server-go/internal/lifecycle/daemon_config.go')
  for (const kind of feKinds) {
    assert.ok(daemonCfgSrc.includes(`"${kind}"`), `lifecycle/daemon_config.go missing runtime wiring for '${kind}'`)
  }

  // 7. Go connections/environments.go
  const connSrc = readText('app-server-go/internal/connections/environments.go')
  const connMatch = connSrc.match(/var\s+environmentKinds\s*=\s*\[\]string\{([^}]+)\}/)
  assert.ok(connMatch, 'connections/environments.go must define environmentKinds')
  const connKinds = [...connMatch[1].matchAll(/"([a-z0-9_-]+)"/g)].map((m) => m[1]).sort()
  assert.deepEqual(connKinds, feKinds, 'connections.environmentKinds must match frontend AGENT_ENGINE_REGISTRY')

  // 8. Go connections/upgrade.go
  const upgradeSrc = readText('app-server-go/internal/connections/upgrade.go')
  for (const kind of feKinds) {
    assert.ok(upgradeSrc.includes(`"${kind}"`), `connections/upgrade.go missing upgrade wiring for '${kind}'`)
  }

  // 9. Go connections/version_check.go
  const versionCheckSrc = readText('app-server-go/internal/connections/version_check.go')
  for (const kind of feKinds) {
    assert.ok(versionCheckSrc.includes(`"${kind}"`), `connections/version_check.go missing version check wiring for '${kind}'`)
  }

  // 10. Protobuf contracts RuntimeKind enum
  const protoSrc = readText('contracts/proto/astrorder/sessiond/v1/sessiond.proto')
  for (const kind of feKinds) {
    const token = `RUNTIME_KIND_${kind.toUpperCase()}`
    assert.ok(protoSrc.includes(token), `sessiond.proto RuntimeKind missing ${token}`)
  }
})

test('Live2D mascot character registry stays in parity with public/studio-robots assets', () => {
  const rigSrc = readText('frontend/src/features/chat/Live2DMascotRig.tsx')
  const match = rigSrc.match(/ALL_LIVE2D_CHARACTER_IDS[^=]*=\s*\[([^\]]+)\]/)
  assert.ok(match, 'Live2DMascotRig.tsx must export ALL_LIVE2D_CHARACTER_IDS')
  const ids = [...match[1].matchAll(/'([a-z0-9_]+)'/g)].map((m) => m[1])
  assert.ok(ids.length > 0, 'ALL_LIVE2D_CHARACTER_IDS must not be empty')

  const baseDir = path.join(ROOT, 'frontend/public/studio-robots')
  for (const id of ids) {
    const charDir = path.join(baseDir, id)
    assert.equal(existsSync(charDir), true, `Missing studio-robots asset directory for Live2D character '${id}'`)
    const files = readdirSync(charDir)
    for (const reqFile of ['working.webp', 'idle.webp', 'approval.webp', 'happy.webp']) {
      assert.ok(files.includes(reqFile), `studio-robots/${id} missing ${reqFile}`)
    }
  }
})

test('release and build scripts enforce packaged desktop builds, verified browser dist, IME fix, and Small Kernel immutability', () => {
  const deploySrc = readText('scripts/deploy-local.mjs')
  assert.match(deploySrc, /verifyFrontendDist\([^)]*mode:\s*'browser'/, 'deploy-local.mjs must gate browser dist with verifyFrontendDist')
  assert.match(deploySrc, /assertPackagedBinaryCandidate/, 'deploy-local.mjs must reject non-packaged desktop binaries')
  assert.match(deploySrc, /verifyLocalRelease/, 'deploy-local.mjs must run verifyLocalRelease gates')
  assert.doesNotMatch(deploySrc, /service\s+daemon\s+(stop|restart|update)/i, 'deploy-local.mjs must never stop/restart/update Small Kernel')

  const wailsSrc = readText('scripts/desktop-wails.mjs')
  assert.match(wailsSrc, /ASTRORDER_WAILS/, 'desktop-wails.mjs must isolate desktop frontend with ASTRORDER_WAILS=1')
  assert.match(wailsSrc, /defaultPackaged=true/, 'desktop-wails.mjs build-packaged must stamp -X main.defaultPackaged=true')
  assert.match(wailsSrc, /wails-ime-fix/, 'desktop-wails.mjs must apply wails-ime-fix')

  const installerSrc = readText('scripts/build-installer.mjs')
  assert.match(installerSrc, /astrorder-mygo/, 'build-installer.mjs must build pure MyGo primary desktop client')
  assert.match(installerSrc, /defaultPackaged=true/, 'build-installer.mjs must stamp -X main.defaultPackaged=true')
  assert.match(installerSrc, /ensureGhosttyNativeLib/, 'build-installer.mjs must bundle verified ghostty-vt.dll')
  assert.match(installerSrc, /astrorder-mygo-web\.tar\.gz/, 'build-installer.mjs must emit mygo-web WASM delta package')
  assert.match(installerSrc, /build-web-sentinel-ext\.mjs/, 'build-installer.mjs must build extensions/web-sentinel/dist')
  assert.match(installerSrc, /stageWebSentinelExtForInstaller/, 'build-installer.mjs must stage & verify extensions/web-sentinel/dist')
  assert.match(installerSrc, /astrorder-web-sentinel-ext\.tar\.gz/, 'build-installer.mjs must emit web-sentinel-ext delta package')

  const macosSrc = readText('scripts/build-macos.mjs')
  assert.match(macosSrc, /astrorder-mygo/, 'build-macos.mjs must build pure MyGo primary macOS client')
  assert.match(macosSrc, /defaultPackaged=true/, 'build-macos.mjs must stamp -X main.defaultPackaged=true')
  assert.match(macosSrc, /ensureGhosttyNativeLib/, 'build-macos.mjs must bundle verified libghostty-vt.dylib')
  assert.match(macosSrc, /build-wasm/, 'build-macos.mjs must stage MyGo WebAssembly bundle')
  assert.match(macosSrc, /build-web-sentinel-ext\.mjs/, 'build-macos.mjs must build extensions/web-sentinel/dist')
  assert.match(macosSrc, /verifyWebSentinelExtDist/, 'build-macos.mjs must verify staged extensions/web-sentinel/dist')
})

test('docs/reports contains only the two active frozen parity baseline JSON fixtures', () => {
  const entries = readdirSync(path.join(ROOT, 'docs/reports')).sort()
  assert.deepEqual(entries, ['full-go-baseline.json', 'full-go-migration-matrix.json'])
  for (const rel of ['docs/reports/full-go-baseline.json', 'docs/reports/full-go-migration-matrix.json']) {
    const raw = readText(rel)
    assert.doesNotThrow(() => JSON.parse(raw), `${rel} must be valid JSON`)
  }
})

test('repo code and any future .agents/skills stay free of dangling doc references and auto-deploy contradictions', () => {
  const deletedDocs = [
    'docs/ADDING_AN_AGENT.md',
    'docs/NOOSPHERE_DIGITAL_TWIN.md',
    'docs/PLUGIN_DEVELOPMENT_GUIDE.md',
    'docs/ARCHITECTURE.md',
    'docs/DEPLOYMENT.md',
    'desktop-wails/README.md',
  ]
  const codeFiles = [
    ...walkFiles(path.join(ROOT, 'frontend/src'), ['.ts', '.tsx']),
    ...walkFiles(path.join(ROOT, 'app-server-go'), ['.go']),
    ...walkFiles(path.join(ROOT, 'scripts'), ['.js', '.mjs']),
  ]
  const dangling = []
  for (const fp of codeFiles) {
    if (fp.endsWith('repo-architecture-guards.test.mjs')) continue
    const txt = readFileSync(fp, 'utf8')
    for (const doc of deletedDocs) {
      if (txt.includes(doc)) {
        dangling.push(`${path.relative(ROOT, fp)} -> ${doc}`)
      }
    }
  }
  assert.deepEqual(dangling, [], 'Source files must not point to deleted markdown docs')

  // Guard against any future repo skill re-introducing unchecked local deploy commands
  const skillDocs = walkFiles(path.join(ROOT, '.agents/skills'), ['.md'])
  for (const fp of skillDocs) {
    const txt = readFileSync(fp, 'utf8')
    assert.doesNotMatch(
      txt,
      /node\s+scripts\/deploy-local\.mjs/,
      `${path.relative(ROOT, fp)} must not instruct unchecked deploy-local.mjs execution`,
    )
  }
})
