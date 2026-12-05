import { createHash } from 'node:crypto'
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function hashFile(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

export function generateReleaseManifest({
  dir,
  version,
  repo = 'glwlg/astrorder',
  notes = '',
  publishedAt = new Date().toISOString(),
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

  const recordChecksum = (filename, sha256) => {
    checksumLines.push(`${sha256}  ${filename}`)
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
      components[key] = {
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
        kind: 'helpers-tar-gz',
      }
      recordChecksum(name, sha256)
      continue
    }

    const puttyMatch = /^astrorder-bastion-putty-(windows)-(amd64|arm64)\.exe$/i.exec(name)
    if (puttyMatch) {
      const key = `bastion-putty-${puttyMatch[1].toLowerCase()}-${puttyMatch[2].toLowerCase()}`
      components[key] = {
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
        kind: 'binary',
      }
      recordChecksum(name, sha256)
      continue
    }

    if (lower === 'astrorder-studio-robots.tar.gz') {
      components['studio-robots'] = {
        filename: name,
        url: `${baseURL}/${name}`,
        sha256,
        size,
        kind: 'studio-robots-tar-gz',
      }
      recordChecksum(name, sha256)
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
  return { manifest, checksumLines }
}

function main(argv) {
  let dir = path.join(root, 'release')
  let version = process.env.ASTRORDER_VERSION || ''
  let repo = process.env.ASTRORDER_UPDATE_REPO || 'glwlg/astrorder'
  let notes = ''

  for (let i = 0; i < argv.length; i += 2) {
    const flag = argv[i]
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
    }
    else throw new Error(`Unknown flag: ${flag}`)
  }

  if (!version) {
    const versionFile = path.join(root, 'VERSION')
    if (existsSync(versionFile)) {
      version = readFileSync(versionFile, 'utf8').trim()
    }
  }
  const result = generateReleaseManifest({ dir, version, repo, notes })
  console.log(JSON.stringify(result.manifest, null, 2))
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2))
}
