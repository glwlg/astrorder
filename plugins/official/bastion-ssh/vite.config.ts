import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { createAstrorderPluginConfig } from '../../../packages/astrorder-plugin-sdk/vite-preset.mjs'

const root = path.dirname(fileURLToPath(import.meta.url))

export default createAstrorderPluginConfig({
  root,
  entry: 'src/entry.tsx',
  outDir: 'dist',
  entryFileName: 'ui/entry.js',
  cssFileName: 'ui/entry.css',
  manifestFile: 'plugin.json',
})
