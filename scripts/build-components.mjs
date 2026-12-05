import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { writeTarGz } from './lib-archive.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function parseArgs(argv) {
  let outDir = path.join(root, 'release-components')
  let version = process.env.ASTRORDER_VERSION || ''
  let repo = process.env.ASTRORDER_UPDATE_REPO || 'glwlg/astrorder'
  let commit = process.env.ASTRORDER_COMMIT || ''
  let buildDate = process.env.ASTRORDER_BUILD_DATE || ''
  let goBin = process.env.ASTRORDER_GO || 'go'

  for (let i = 0; i < argv.length; i += 2) {
    const flag = argv[i]
    const value = argv[i + 1]
    if (!value) throw new Error(`Missing value for ${flag}`)
    if (flag === '--out') outDir = path.resolve(value)
    else if (flag === '--version') version = value
    else if (flag === '--repo') repo = value
    else if (flag === '--commit') commit = value
    else if (flag === '--build-date') buildDate = value
    else if (flag === '--go') goBin = value
    else throw new Error(`Unknown flag: ${flag}`)
  }

  if (!version) {
    const vf = path.join(root, 'VERSION')
    if (existsSync(vf)) version = readFileSync(vf, 'utf8').trim()
  }
  version = version.replace(/^v/i, '') || '0.1.0-dev'

  if (!commit) {
    const res = spawnSync('git', ['-C', root, 'rev-parse', '--short', 'HEAD'], { encoding: 'utf8' })
    commit = res.status === 0 && res.stdout.trim() ? res.stdout.trim() : 'unknown'
  }
  if (!buildDate) {
    buildDate = new Date().toISOString().replace(/\.\d+Z$/, 'Z')
  }
  return { outDir, version, repo, commit, buildDate, goBin }
}

function sha256File(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

function runGoBuild(goBin, cwd, args, extraEnv) {
  console.log(`> [${path.basename(cwd)}] ${goBin} ${args.join(' ')}`)
  const res = spawnSync(goBin, args, {
    cwd,
    env: { ...process.env, CGO_ENABLED: '0', ...extraEnv },
    stdio: 'inherit',
    shell: false,
  })
  if (res.error) throw res.error
  if (res.status !== 0) {
    throw new Error(`go build failed (exit ${res.status}): ${args.join(' ')}`)
  }
}

export function buildOnDemandComponents({ outDir, version, repo, commit, buildDate, goBin = 'go' }) {
  mkdirSync(outDir, { recursive: true })
  const appDir = path.join(root, 'app-server-go')
  const daemonDir = path.join(root, 'session-daemon-go')
  const appLdflags = `-s -w -X astrorder.dev/app-server/internal/buildinfo.Version=${version} -X astrorder.dev/app-server/internal/buildinfo.Commit=${commit} -X astrorder.dev/app-server/internal/buildinfo.BuildDate=${buildDate} -X astrorder.dev/app-server/internal/buildinfo.UpdateRepo=${repo}`
  const helperLdflags = '-s -w'
  const puttyLdflags = '-H=windowsgui -s -w'

  const tmpDir = mkdtempSync(path.join(os.tmpdir(), 'astrorder-components-'))
  const summary = { version, components: {} }
  try {
    // 1. On-demand remote Linux helper packs (amd64 + arm64)
    for (const arch of ['amd64', 'arm64']) {
      const platform = `linux-${arch}`
      const stageDir = path.join(tmpDir, platform)
      mkdirSync(stageDir, { recursive: true })
      const goEnv = { GOOS: 'linux', GOARCH: arch, CGO_ENABLED: '0' }

      const helperBin = path.join(stageDir, 'astrorder-helper')
      const modelHelperBin = path.join(stageDir, 'astrorder-model-helper')
      const agentBin = path.join(stageDir, 'astrorder-agent')

      runGoBuild(goBin, appDir, ['build', '-trimpath', '-ldflags', helperLdflags, '-o', helperBin, './cmd/astrorder-helper'], goEnv)
      runGoBuild(goBin, daemonDir, ['build', '-trimpath', '-ldflags', helperLdflags, '-o', modelHelperBin, './cmd/astrorder-model-helper'], goEnv)
      runGoBuild(goBin, appDir, ['build', '-trimpath', '-ldflags', appLdflags, '-o', agentBin, './cmd/astrorder-agent'], goEnv)

      const modelSha = sha256File(modelHelperBin)
      const archiveName = `astrorder-helpers-${platform}.tar.gz`
      const archivePath = path.join(outDir, archiveName)
      const packed = writeTarGz(archivePath, [
        { name: 'astrorder-helper', filePath: helperBin, mode: 0o755 },
        { name: 'astrorder-model-helper', filePath: modelHelperBin, mode: 0o755 },
        { name: 'astrorder-agent', filePath: agentBin, mode: 0o755 },
        { name: 'SHA256SUMS', content: Buffer.from(`${modelSha}  astrorder-model-helper\n`, 'utf8'), mode: 0o644 },
      ])
      summary.components[`helpers-${platform}`] = {
        filename: archiveName,
        size: packed.size,
        sha256: packed.sha256,
      }
    }

    // 2. On-demand Windows PuTTY bastion bridge executable (not bundled in base installers)
    const puttyName = 'astrorder-bastion-putty-windows-amd64.exe'
    const puttyPath = path.join(outDir, puttyName)
    runGoBuild(
      goBin,
      appDir,
      ['build', '-trimpath', '-ldflags', puttyLdflags, '-o', puttyPath, './cmd/astrorder-bastion-putty'],
      { GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' },
    )
    summary.components['bastion-putty-windows-amd64'] = {
      filename: puttyName,
      size: statSync(puttyPath).size,
      sha256: sha256File(puttyPath),
    }

    // 3. On-demand Studio Robots 3D sprite packs (all characters except bundled 'default')
    const robotsSrcDir = path.join(root, 'frontend', 'public', 'studio-robots')
    if (existsSync(robotsSrcDir)) {
      const robotEntries = []
      const kinds = readdirSync(robotsSrcDir, { withFileTypes: true })
        .filter((d) => d.isDirectory() && d.name !== 'default' && !d.name.startsWith('.'))
        .map((d) => d.name)
        .sort()
      for (const kind of kinds) {
        const kindDir = path.join(robotsSrcDir, kind)
        const files = readdirSync(kindDir, { withFileTypes: true })
          .filter((f) => f.isFile() && f.name.toLowerCase().endsWith('.webp'))
          .map((f) => f.name)
          .sort()
        for (const file of files) {
          robotEntries.push({
            name: `${kind}/${file}`,
            filePath: path.join(kindDir, file),
            mode: 0o644,
          })
        }
      }
      if (robotEntries.length > 0) {
        const robotsName = 'astrorder-studio-robots.tar.gz'
        const robotsPath = path.join(outDir, robotsName)
        const packedRobots = writeTarGz(robotsPath, robotEntries)
        summary.components['studio-robots'] = {
          filename: robotsName,
          size: packedRobots.size,
          sha256: packedRobots.sha256,
          files: robotEntries.length,
        }
      }
    }
  } finally {
    rmSync(tmpDir, { recursive: true, force: true })
  }

  return summary
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const opts = parseArgs(process.argv.slice(2))
  const result = buildOnDemandComponents(opts)
  console.log(JSON.stringify(result, null, 2))
}
