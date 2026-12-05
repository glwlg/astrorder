const { createReadStream } = require('node:fs')
const fs = require('node:fs/promises')
const path = require('node:path')
const { createHash } = require('node:crypto')
const { spawn } = require('node:child_process')

const LINUX_HELPER_ARTIFACTS = Object.freeze([
  'helpers/linux-amd64/astrorder-model-helper',
  'helpers/linux-arm64/astrorder-model-helper',
  'helpers/linux-amd64/astrorder-helper',
  'helpers/linux-arm64/astrorder-helper',
  'helpers/linux-amd64/astrorder-agent',
  'helpers/linux-arm64/astrorder-agent',
])

function artifactsForTarget(target = 'windows-amd64', { includeExtraHelpers = false, includeLinuxHelpers = false } = {}) {
  const ext = target.startsWith('windows-') ? '.exe' : ''
  const base = [
    `astrorder-sessiond${ext}`, `astrorder-app${ext}`, `astrorderctl${ext}`,
    `astrorder-agent${ext}`,
  ]
  if (includeExtraHelpers) {
    base.push(
      `astrorder-helper${ext}`,
      `astrorder-model-helper${ext}`,
      `astrorder-memory-helper${ext}`,
    )
  }
  if (includeLinuxHelpers) {
    base.push(...LINUX_HELPER_ARTIFACTS)
  }
  return Object.freeze(base)
}

const requiredArtifacts = artifactsForTarget('windows-amd64')

async function hashFile(file) {
  const hash = createHash('sha256')
  for await (const chunk of createReadStream(file)) hash.update(chunk)
  return hash.digest('hex')
}

async function regularFile(root, relative) {
  let current = root
  for (const part of relative.split('/')) {
    current = path.join(current, part)
    const info = await fs.lstat(current)
    if (info.isSymbolicLink()) throw new Error(`artifact must not traverse a link: ${relative}`)
  }
  if (!(await fs.stat(current)).isFile()) throw new Error(`artifact is not a regular file: ${relative}`)
  return current
}

async function verifyArtifacts(directory, target = 'windows-amd64') {
  const root = path.resolve(directory)
  const info = await fs.lstat(root)
  if (!info.isDirectory() || info.isSymbolicLink()) throw new Error('artifact directory must be a regular directory')
  const manifestFile = await regularFile(root, 'SHA256SUMS')
  const manifest = await fs.readFile(manifestFile, 'utf8')
  const lines = manifest.trim().split(/\r?\n/)
  const ext = target.startsWith('windows-') ? '.exe' : ''
  const hasExtraHelpers = lines.some(line => line.endsWith(` astrorder-helper${ext}`) || line.endsWith(`*astrorder-helper${ext}`))
  const hasLinuxHelpers = lines.some(line => line.includes('helpers/linux-'))
  const expectedArtifacts = artifactsForTarget(target, { includeExtraHelpers: hasExtraHelpers, includeLinuxHelpers: hasLinuxHelpers })
  const expected = new Map()
  for (const line of lines) {
    const match = /^([a-f0-9]{64}) [ *]([A-Za-z0-9_./-]+)$/.exec(line)
    if (!match || !expectedArtifacts.includes(match[2]) || expected.has(match[2])) throw new Error('invalid artifact manifest entry')
    expected.set(match[2], match[1])
  }
  if (expected.size !== expectedArtifacts.length) throw new Error('artifact manifest is incomplete')
  const artifacts = []
  for (const name of expectedArtifacts) {
    const file = await regularFile(root, name)
    const sha256 = await hashFile(file)
    if (sha256 !== expected.get(name)) throw new Error(`artifact checksum mismatch: ${name}`)
    if (name.endsWith('/astrorder-model-helper')) {
      const helperManifest = await regularFile(root, path.posix.join(path.posix.dirname(name), 'SHA256SUMS'))
      if ((await fs.readFile(helperManifest, 'utf8')).trim() !== `${sha256}  astrorder-model-helper`) throw new Error(`helper checksum mismatch: ${name}`)
    }
    artifacts.push({ name, sha256, bytes: (await fs.stat(file)).size })
  }
  return artifacts
}

async function stageArtifacts(source, destination, target = 'windows-amd64') {
  source = path.resolve(source)
  destination = path.resolve(destination)
  for (const relative of [path.relative(source, destination), path.relative(destination, source)]) {
    if (!relative || (relative !== '..' && !relative.startsWith('..' + path.sep) && !path.isAbsolute(relative))) throw new Error('staging destination overlaps source')
  }
  const artifacts = await verifyArtifacts(source, target)
  const expectedArtifacts = artifacts.map(a => a.name)
  const hasLinuxHelpers = expectedArtifacts.some(name => name.startsWith('helpers/linux-'))
  const extraFiles = ['SHA256SUMS']
  if (hasLinuxHelpers) {
    extraFiles.push('helpers/linux-amd64/SHA256SUMS', 'helpers/linux-arm64/SHA256SUMS')
  }
  const parent = path.dirname(destination)
  await fs.mkdir(parent, { recursive: true })
  const temporary = await fs.mkdtemp(path.join(parent, '.go-stage-'))
  const backup = temporary + '.previous'
  let movedPrevious = false
  try {
    for (const name of [...expectedArtifacts, ...extraFiles]) {
      const targetFile = path.join(temporary, name)
      await fs.mkdir(path.dirname(targetFile), { recursive: true })
      await fs.copyFile(await regularFile(source, name), targetFile)
    }
    await verifyArtifacts(temporary, target)
    await fs.writeFile(path.join(temporary, 'build-manifest.json'), JSON.stringify({ target, source, artifacts }, null, 2) + '\n')
    try {
      await fs.rename(destination, backup)
      movedPrevious = true
    } catch (error) {
      if (error.code !== 'ENOENT') throw error
    }
    try {
      await fs.rename(temporary, destination)
    } catch (error) {
      if (movedPrevious) await fs.rename(backup, destination)
      throw error
    }
    await fs.rm(backup, { recursive: true, force: true })
    return { source, destination, artifacts }
  } finally {
    await fs.rm(temporary, { recursive: true, force: true })
  }
}

function run(command, args, options) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, { ...options, stdio: 'inherit', windowsHide: true, shell: false })
    child.on('error', reject)
    child.on('exit', (code, signal) => code === 0 ? resolve() : reject(new Error(`Go build failed: ${signal || code}`)))
  })
}

async function main(args) {
  const root = path.resolve(__dirname, '..')
  let source = process.env.ASTRORDER_GO_CANDIDATE_DIR
  let destination = path.join(root, '.runtime', 'go-stage')
  let target = process.env.ASTRORDER_GO_TARGET || 'windows-amd64'
  let explicitDestination = false
  for (let index = 0; index < args.length; index += 2) {
    if (!args[index + 1] || !['--candidate', '--output', '--target'].includes(args[index])) {
      throw new Error('usage: stage-go-artifacts [--candidate DIR] [--output DIR] [--target windows-amd64|darwin-arm64|darwin-amd64]')
    }
    if (args[index] === '--candidate') source = args[index + 1]
    else if (args[index] === '--output') { destination = args[index + 1]; explicitDestination = true }
    else target = args[index + 1]
  }
  if (!explicitDestination && target !== 'windows-amd64') {
    destination = path.join(root, '.runtime', `go-stage-${target}`)
  }
  if (!source) {
    const runtime = path.join(root, '.runtime')
    await fs.mkdir(runtime, { recursive: true })
    const buildOutput = await fs.mkdtemp(path.join(runtime, 'desktop-build-'))
    const env = { ...process.env, ASTRORDER_GO_OUTPUT_DIR: buildOutput }
    if (process.platform === 'win32' && target === 'windows-amd64') {
      await run('powershell.exe', ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', path.join(root, 'scripts', 'build-go.ps1')], { cwd: root, env })
    } else {
      await run('bash', [path.join(root, 'scripts', 'build-go.sh'), '--build-only', '--target', target], { cwd: root, env })
    }
    const candidates = (await fs.readdir(buildOutput, { withFileTypes: true })).filter(entry => entry.isDirectory() && entry.name.startsWith('candidate-'))
    if (candidates.length !== 1) throw new Error('canonical Go build did not produce exactly one candidate')
    source = path.join(buildOutput, candidates[0].name)
  }
  console.log(JSON.stringify({ ok: true, target, ...await stageArtifacts(source, destination, target) }))
}

module.exports = { artifactsForTarget, requiredArtifacts, stageArtifacts, verifyArtifacts }
if (require.main === module) main(process.argv.slice(2)).catch(error => { console.error(error.message); process.exitCode = 1 })
