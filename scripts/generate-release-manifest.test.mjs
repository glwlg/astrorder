import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { generateReleaseManifest } from './generate-release-manifest.mjs'

const scriptPath = path.resolve(path.dirname(fileURLToPath(import.meta.url)), 'generate-release-manifest.mjs')

test('generateReleaseManifest indexes Windows NSIS and macOS arm64/amd64 zip+dmg with SHA256SUMS', () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'astrorder-manifest-'))
  try {
    writeFileSync(path.join(dir, 'Astrorder-Setup-0.2.0.exe'), 'win-installer-bytes')
    writeFileSync(path.join(dir, 'Astrorder-0.2.0-darwin-arm64.zip'), 'mac-arm64-zip')
    writeFileSync(path.join(dir, 'Astrorder-0.2.0-darwin-arm64.dmg'), 'mac-arm64-dmg')
    writeFileSync(path.join(dir, 'Astrorder-0.2.0-darwin-amd64.zip'), 'mac-amd64-zip')
    writeFileSync(path.join(dir, 'Astrorder-0.2.0-darwin-amd64.dmg'), 'mac-amd64-dmg')

    const { manifest } = generateReleaseManifest({
      dir,
      version: 'v0.2.0',
      repo: 'glwlg/astrorder',
      notes: 'Release 0.2.0',
    })

    assert.equal(manifest.version, '0.2.0')
    assert.equal(manifest.tag, 'v0.2.0')
    assert.equal(manifest.assets['windows-amd64'].kind, 'nsis')
    assert.equal(manifest.assets['windows-amd64'].filename, 'Astrorder-Setup-0.2.0.exe')
    assert.equal(manifest.assets['darwin-arm64'].kind, 'macos-app-zip')
    assert.equal(manifest.assets['darwin-arm64'].dmg_filename, 'Astrorder-0.2.0-darwin-arm64.dmg')
    assert.equal(manifest.assets['darwin-amd64'].filename, 'Astrorder-0.2.0-darwin-amd64.zip')
    assert.equal(manifest.assets['darwin-amd64'].dmg_filename, 'Astrorder-0.2.0-darwin-amd64.dmg')

    const sums = readFileSync(path.join(dir, 'SHA256SUMS'), 'utf8').trim().split('\n')
    assert.equal(sums.length, 5)
    for (const line of sums) {
      assert.match(line, /^[a-f0-9]{64}  Astrorder-/)
    }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('CLI embeds markdown release notes from --notes-file into release-manifest.json', () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'astrorder-manifest-notes-'))
  try {
    writeFileSync(path.join(dir, 'Astrorder-Setup-0.2.1.exe'), 'win-installer-bytes')
    const notesPath = path.join(dir, 'release-notes.md')
    const notesBody = '## 更新内容\n\n- 优先走免配额静态清单\n\n**Full Changelog**: https://github.com/glwlg/astrorder/compare/v0.2.0...v0.2.1\n'
    writeFileSync(notesPath, notesBody, 'utf8')

    execFileSync(
      process.execPath,
      [scriptPath, '--dir', dir, '--version', '0.2.1', '--repo', 'glwlg/astrorder', '--notes-file', notesPath],
      { encoding: 'utf8' },
    )

    const written = JSON.parse(readFileSync(path.join(dir, 'release-manifest.json'), 'utf8'))
    assert.equal(written.version, '0.2.1')
    assert.equal(written.tag, 'v0.2.1')
    assert.equal(written.notes, notesBody.trim())
    assert.equal(written.assets['windows-amd64'].filename, 'Astrorder-Setup-0.2.1.exe')
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
