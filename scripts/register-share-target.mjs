import { cpSync, existsSync, mkdirSync, rmSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  assertPeExecutable,
  psQuote,
  resolveInstalledEnv,
  runPowerShell,
  sha256File,
  toWindowsPath,
} from './verify-local-release.mjs'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function parseArgs(argv) {
  const opts = {
    unregister: false,
    installDir: '',
    shareExe: path.join(root, 'app-server-go', 'bin', 'AstrorderShareTarget.exe'),
    packageSrc: path.join(root, 'desktop-wails', 'sharetarget'),
  }
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--unregister') opts.unregister = true
    else if (arg === '--install-dir') opts.installDir = argv[++i] || ''
    else if (arg === '--share-exe') opts.shareExe = path.resolve(argv[++i] || '')
    else if (arg === '--package-src') opts.packageSrc = path.resolve(argv[++i] || '')
    else throw new Error(`Unknown argument: ${arg}`)
  }
  return opts
}

function main() {
  const opts = parseArgs(process.argv.slice(2))
  const env = resolveInstalledEnv(opts.installDir)

  if (opts.unregister) {
    runPowerShell(`
      $ErrorActionPreference = 'Stop'
      Get-AppxPackage -Name 'Astrorder.ShareTarget' -ErrorAction SilentlyContinue | Remove-AppxPackage
    `)
    console.log(JSON.stringify({ ok: true, action: 'unregister', installDir: env.installDirWin }, null, 2))
    return
  }

  const exeInfo = assertPeExecutable(opts.shareExe, 'AstrorderShareTarget.exe')
  const manifestSrc = path.join(opts.packageSrc, 'AppxManifest.xml')
  const exeManifestSrc = path.join(opts.packageSrc, 'AstrorderShareTarget.exe.manifest')
  const assetsSrc = path.join(opts.packageSrc, 'Assets')
  if (!existsSync(manifestSrc) || !existsSync(assetsSrc)) {
    throw new Error(`ShareTarget package assets missing under ${opts.packageSrc}`)
  }

  const installedPkgDirHost = path.join(env.installDirHost, 'share-target')
  const installedExeHost = path.join(installedPkgDirHost, 'AstrorderShareTarget.exe')
  const installedExeManifestHost = path.join(installedPkgDirHost, 'AstrorderShareTarget.exe.manifest')

  // Remove legacy root-level helper if present from an earlier registration.
  rmSync(path.join(env.installDirHost, 'AstrorderShareTarget.exe'), { force: true })
  rmSync(path.join(env.installDirHost, 'AstrorderShareTarget.exe.manifest'), { force: true })

  rmSync(installedPkgDirHost, { recursive: true, force: true })
  mkdirSync(installedPkgDirHost, { recursive: true })
  cpSync(opts.shareExe, installedExeHost, { force: true })
  if (sha256File(installedExeHost) !== exeInfo.sha256) {
    throw new Error('AstrorderShareTarget.exe SHA-256 mismatch after copy')
  }
  if (existsSync(exeManifestSrc)) {
    cpSync(exeManifestSrc, installedExeManifestHost, { force: true })
  }
  cpSync(manifestSrc, path.join(installedPkgDirHost, 'AppxManifest.xml'), { force: true })
  cpSync(assetsSrc, path.join(installedPkgDirHost, 'Assets'), { recursive: true, force: true })

  const manifestWin = toWindowsPath(path.join(installedPkgDirHost, 'AppxManifest.xml'))
  const externalLocWin = toWindowsPath(installedPkgDirHost)

  const out = runPowerShell(`
    $ErrorActionPreference = 'Stop'
    $existing = Get-AppxPackage -Name 'Astrorder.ShareTarget' -ErrorAction SilentlyContinue
    if ($existing) {
      $existing | Remove-AppxPackage
    }
    Add-AppxPackage -Register ${psQuote(manifestWin)} -ExternalLocation ${psQuote(externalLocWin)}
    $pkg = Get-AppxPackage -Name 'Astrorder.ShareTarget' | Select-Object -First 1
    if (-not $pkg) {
      throw 'Astrorder.ShareTarget was not found after registration'
    }
    [PSCustomObject]@{
      Name = $pkg.Name
      PackageFullName = $pkg.PackageFullName
      PackageFamilyName = $pkg.PackageFamilyName
      InstallLocation = $pkg.InstallLocation
      Status = $pkg.Status
    } | ConvertTo-Json -Compress
  `)

  const pkg = JSON.parse(out)
  console.log(
    JSON.stringify(
      {
        ok: true,
        action: 'register',
        installDir: env.installDirWin,
        executable: toWindowsPath(installedExeHost),
        sha256: exeInfo.sha256,
        package: pkg,
      },
      null,
      2,
    ),
  )
}

try {
  main()
} catch (err) {
  console.error(`[register-share-target] FAILED: ${err.message}`)
  process.exit(1)
}
