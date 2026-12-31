import { createHash } from 'node:crypto'
import { existsSync, readdirSync, readFileSync, statSync, unlinkSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function hashFile(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

function resolveReusableComponentURL(prevEntry, { name, sha256, size, kind, repo }) {
  if (!prevEntry || typeof prevEntry !== 'object') {
    return ''
  }
  const prevSHA = String(prevEntry.sha256 || '').trim().toLowerCase()
  if (!prevSHA || prevSHA !== sha256.toLowerCase()) {
    return ''
  }
  if (Number(prevEntry.size) !== size) {
    return ''
  }
  if (String(prevEntry.filename || '').trim() !== name) {
    return ''
  }
  if (prevEntry.kind && prevEntry.kind !== kind) {
    return ''
  }
  const prevURL = String(prevEntry.url || '').trim()
  const expectedPrefix = `https://github.com/${repo}/releases/download/`
  if (!prevURL.startsWith(expectedPrefix)) {
    return ''
  }
  return prevURL
}

export function generateReleaseManifest({
  dir,
  version,
  repo = 'glwlg/astrorder',
  notes = '',
  publishedAt = new Date().toISOString(),
  previousManifest = null,
  pruneUnchangedComponents = false,
}) {
  const cleanVersion = String(version || '').trim().replace(/^v/i, '')
  if (!cleanVersion) {
    throw new Error('version is required')
  }
  const tag = `v${cleanVersion}`
  const baseURL = `https://github.com/${repo}/releases/download/${tag}`
  const entries = readdirSync(dir, { withFileTypes: true })
    .filter((e) => e.isFile())
    .map((e) => e.name)
    .sort()

  const assets = {}
  const components = {}
  const delta = {}
  const checksumLines = []
  const reusedComponents = []

  const prevComponents =
    previousManifest && typeof previousManifest === 'object' && previousManifest.components && typeof previousManifest.components === 'object'
      ? previousManifest.components
      : null

  const recordChecksum = (filename, sha256) => {
    checksumLines.push(`${sha256}  ${filename}`)
  }

  const registerComponent = (key, kind, { name, fullPath, size, sha256 }) => {
    const reusedURL = resolveReusableComponentURL(prevComponents?.[key], { name, sha256, size, kind, repo })
    if (reusedURL) {
      components[key] = {
        filename: name,
        url: reusedURL,
        sha256,
        size,
        kind,
      }
      reusedComponents.push({
        key,
        filename: name,
        url: reusedURL,
        sha256,
        pruned: Boolean(pruneUnchangedComponents),
      })
      if (pruneUnchangedComponents) {
        unlinkSync(fullPath)
      } else {
        recordChecksum(name, sha256)
      }
      return
    }
    components[key] = {
      filename: name,
      url: `${baseURL}/${name}`,
      sha256,
      size,
      kind,
    }
    recordChecksum(name, sha256)
  }

  let deltaMetaMap = null
  const deltaMetaPath = path.join(dir, 'delta-meta.json')
  if (existsSync(deltaMetaPath)) {
    const parsedMeta = JSON.parse(readFileSync(deltaMetaPath, 'utf8'))
    if (parsedMeta && parsedMeta.delta && typeof parsedMeta.delta === 'object') {
      deltaMetaMap = parsedMeta.delta
    }
  }
  const deltaFilenameToEntry = new Map()
  if (deltaMetaMap) {
    for (const [key, item] of Object.entries(deltaMetaMap)) {
      if (item && typeof item.filename === 'string' && item.filename) {
        deltaFilenameToEntry.set(item.filename.toLowerCase(), { key, item })
      }
    }
  }

  for (const name of entries) {
    if (
      name === 'SHA256SUMS' ||
      name === 'release-manifest.json' ||
      name === 'delta-meta.json' ||
      name.endsWith('-manifest.json')
    ) {
      continue
    }
    const fullPath = path.join(dir, name)
    const size = statSync(fullPath).size
    const sha256 = hashFile(fullPath)
    const lower = name.toLowerCase()

    if (lower === `astrorder-setup-${cleanVersion.toLowerCase()}.exe`) {
      assets['windows-amd64'] = {
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
        kind: 'nsis',
      }
      recordChecksum(name, sha256)
      continue
    }

    const macZipMatch = /^astrorder-(.+)-darwin-(arm64|amd64)\.zip$/i.exec(name)
    if (macZipMatch && macZipMatch[1].toLowerCase() === cleanVersion.toLowerCase()) {
      const arch = macZipMatch[2].toLowerCase()
      const key = `darwin-${arch}`
      assets[key] = {
        ...(assets[key] || {}),
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
        kind: 'macos-app-zip',
      }
      recordChecksum(name, sha256)
      continue
    }

    const macDmgMatch = /^astrorder-(.+)-darwin-(arm64|amd64)\.dmg$/i.exec(name)
    if (macDmgMatch && macDmgMatch[1].toLowerCase() === cleanVersion.toLowerCase()) {
      const arch = macDmgMatch[2].toLowerCase()
      const key = `darwin-${arch}`
      assets[key] = {
        ...(assets[key] || {}),
        dmg_filename: name,
        dmg_url: `${baseURL}/${name}`,
        dmg_sha256: sha256,
        dmg_size: size,
      }
      recordChecksum(name, sha256)
      continue
    }

    const helperPackMatch = /^astrorder-helpers-(linux|darwin)-(amd64|arm64)\.tar\.gz$/i.exec(name)
    if (helperPackMatch) {
      const key = `helpers-${helperPackMatch[1].toLowerCase()}-${helperPackMatch[2].toLowerCase()}`
      registerComponent(key, 'helpers-tar-gz', { name, fullPath, size, sha256 })
      continue
    }

    const puttyMatch = /^astrorder-bastion-putty-(windows)-(amd64|arm64)\.exe$/i.exec(name)
    if (puttyMatch) {
      const key = `bastion-putty-${puttyMatch[1].toLowerCase()}-${puttyMatch[2].toLowerCase()}`
      registerComponent(key, 'binary', { name, fullPath, size, sha256 })
      continue
    }

    if (lower === 'astrorder-studio-robots.tar.gz') {
      registerComponent('studio-robots', 'studio-robots-tar-gz', { name, fullPath, size, sha256 })
      continue
    }

    const matchedDelta = deltaFilenameToEntry.get(lower)
    if (matchedDelta) {
      const { key, item } = matchedDelta
      delta[key] = {
        ...item,
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
      }
      recordChecksum(name, sha256)
    }
  }

  const manifest = {
    version: cleanVersion,
    tag,
    published_at: publishedAt,
    notes: String(notes || '').trim(),
    assets,
    ...(Object.keys(components).length > 0 ? { components } : {}),
    ...(Object.keys(delta).length > 0 ? { delta } : {}),
  }

  writeFileSync(path.join(dir, 'SHA256SUMS'), checksumLines.join('\n') + (checksumLines.length ? '\n' : ''))
  writeFileSync(path.join(dir, 'release-manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
  return { manifest, checksumLines, reusedComponents }
}

function main(argv) {
  let dir = path.join(root, 'release')
  let version = process.env.ASTRORDER_VERSION || ''
  let repo = process.env.ASTRORDER_UPDATE_REPO || 'glwlg/astrorder'
  let notes = ''
  let previousManifest = null
  let pruneUnchangedComponents = false

  for (let i = 0; i < argv.length; ) {
    const flag = argv[i]
    if (flag === '--prune-unchanged-components') {
      pruneUnchangedComponents = true
      i += 1
      continue
    }
    const value = argv[i + 1]
    if (!value) throw new Error(`Missing value for ${flag}`)
    if (flag === '--dir') dir = path.resolve(value)
    else if (flag === '--version') version = value
    else if (flag === '--repo') repo = value
    else if (flag === '--notes') notes = value
    else if (flag === '--notes-file') {
      const notesPath = path.resolve(value)
      if (!existsSync(notesPath)) {
        throw new Error(`Notes file not found: ${notesPath}`)
      }
      notes = readFileSync(notesPath, 'utf8').trim()
    } else if (flag === '--previous-manifest') {
      const prevPath = path.resolve(value)
      if (existsSync(prevPath)) {
        previousManifest = JSON.parse(readFileSync(prevPath, 'utf8'))
      }
    } else {
      throw new Error(`Unknown flag: ${flag}`)
    }
    i += 2
  }

  if (!version) {
    const versionFile = path.join(root, 'VERSION')
    if (existsSync(versionFile)) {
      version = readFileSync(versionFile, 'utf8').trim()
    }
  }
  const result = generateReleaseManifest({
    dir,
    version,
    repo,
    notes,
    previousManifest,
    pruneUnchangedComponents,
  })
  if (result.reusedComponents.length > 0) {
    for (const item of result.reusedComponents) {
      console.error(
        `[manifest] reused unchanged component ${item.key} from ${item.url} (pruned=${item.pruned})`,
      )
    }
  }
  console.log(JSON.stringify(result.manifest, null, 2))
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2))
}
