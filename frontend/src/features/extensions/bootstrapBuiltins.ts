import { registerBuiltinAppearancePlugins } from '../appearance/builtinAppearancePlugins'
import { registerBuiltinWorkspacePages } from './builtinWorkspacePages'

export function bootstrapBuiltinExtensions(): void {
  registerBuiltinAppearancePlugins()
  registerBuiltinWorkspacePages()
}
