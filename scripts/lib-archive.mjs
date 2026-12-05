import { createHash } from 'node:crypto'
import { mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { gzipSync } from 'node:zlib'

function encodeOctal(value, length) {
  const str = Math.max(0, Number(value) || 0).toString(8)
  const padded = str.padStart(length - 1, '0').slice(-(length - 1))
  return Buffer.from(`${padded}\0`, 'ascii')
}

function splitTarPath(posixPath) {
  const bytes = Buffer.from(posixPath, 'utf8')
  if (bytes.length <= 100) {
    return { name: posixPath, prefix: '' }
  }
  const slashIdx = posixPath.lastIndexOf('/')
  if (slashIdx > 0) {
    const prefix = posixPath.slice(0, slashIdx)
    const name = posixPath.slice(slashIdx + 1)
    if (Buffer.byteLength(prefix, 'utf8') <= 155 && Buffer.byteLength(name, 'utf8') <= 100) {
      return { name, prefix }
    }
  }
  throw new Error(`Tar entry path exceeds ustar limit (255 bytes): ${posixPath}`)
}

function makeTarHeader(posixPath, size, mode = 0o644) {
  const header = Buffer.alloc(512, 0)
  const { name, prefix } = splitTarPath(posixPath)
  Buffer.from(name, 'utf8').copy(header, 0, 0, 100)
  encodeOctal(mode & 0o777, 8).copy(header, 100)
  encodeOctal(0, 8).copy(header, 108) // uid
  encodeOctal(0, 8).copy(header, 116) // gid
  encodeOctal(size, 12).copy(header, 124)
  encodeOctal(0, 12).copy(header, 136) // deterministic mtime
  header.fill(0x20, 148, 156) // checksum placeholder
  header[156] = 0x30 // '0' regular file
  Buffer.from('ustar\0', 'ascii').copy(header, 257)
  Buffer.from('00', 'ascii').copy(header, 263)
  if (prefix) {
    Buffer.from(prefix, 'utf8').copy(header, 345, 0, 155)
  }
  let checksum = 0
  for (let i = 0; i < 512; i += 1) {
    checksum += header[i]
  }
  const chkStr = checksum.toString(8).padStart(6, '0')
  Buffer.from(`${chkStr}\0 `, 'ascii').copy(header, 148)
  return header
}

/**
 * Creates a deterministic POSIX ustar .tar.gz archive from an array of
 * `{ name: string, filePath?: string, content?: Buffer, mode?: number }` entries.
 */
export function writeTarGz(outPath, entries) {
  const chunks = []
  const sorted = [...entries].sort((a, b) => a.name.localeCompare(b.name))
  for (const entry of sorted) {
    const posixName = String(entry.name || '')
      .replace(/\\/g, '/')
      .replace(/^\.?\//, '')
    if (!posixName || posixName.includes('..') || posixName.startsWith('/')) {
      throw new Error(`Unsafe tar entry name: ${entry.name}`)
    }
    const data = entry.content !== undefined ? Buffer.from(entry.content) : readFileSync(entry.filePath)
    const mode = entry.mode ?? 0o644
    chunks.push(makeTarHeader(posixName, data.length, mode))
    chunks.push(data)
    const remainder = data.length % 512
    if (remainder !== 0) {
      chunks.push(Buffer.alloc(512 - remainder, 0))
    }
  }
  // End-of-archive marker (two 512-byte zero blocks).
  chunks.push(Buffer.alloc(1024, 0))
  const gz = gzipSync(Buffer.concat(chunks), { level: 9 })
  mkdirSync(path.dirname(outPath), { recursive: true })
  writeFileSync(outPath, gz)
  return {
    path: outPath,
    size: gz.length,
    sha256: createHash('sha256').update(gz).digest('hex'),
  }
}

export function collectDirectoryEntries(dirPath, { prefix = '', filter } = {}) {
  const entries = []
  function walk(curDir, relDir) {
    const items = readdirSync(curDir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))
    for (const item of items) {
      const fullPath = path.join(curDir, item.name)
      const relPosix = relDir ? `${relDir}/${item.name}` : item.name
      if (filter && !filter(fullPath, relPosix, item)) {
        continue
      }
      if (item.isDirectory()) {
        walk(fullPath, relPosix)
      } else if (item.isFile()) {
        const st = statSync(fullPath)
        const mode = st.mode & 0o111 ? 0o755 : 0o644
        const archiveName = prefix ? `${prefix.replace(/\/+$/, '')}/${relPosix}` : relPosix
        entries.push({ name: archiveName, filePath: fullPath, mode })
      }
    }
  }
  walk(dirPath, '')
  return entries
}

/**
 * Computes a deterministic SHA-256 hash over all regular files in a directory tree
 * (relative path + file content hash), independent of filesystem ordering or timestamps.
 */
export function hashDirectoryTree(dirPath, options = {}) {
  const entries = collectDirectoryEntries(dirPath, options)
  const treeHash = createHash('sha256')
  for (const entry of entries) {
    const fileHash = createHash('sha256').update(readFileSync(entry.filePath)).digest('hex')
    treeHash.update(`${entry.name}\0${fileHash}\n`)
  }
  return treeHash.digest('hex')
}

export function packDirectoryTarGz(srcDir, outPath, options = {}) {
  const entries = collectDirectoryEntries(srcDir, options)
  const result = writeTarGz(outPath, entries)
  const contentSha256 = hashDirectoryTree(srcDir, options)
  return { ...result, contentSha256, fileCount: entries.length }
}
