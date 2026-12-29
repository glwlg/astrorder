const TAB_ALIASES: Record<string, string> = {
  appearance: 'general',
  desktop: 'general',
  services: 'models',
  vault: 'secrets',
  credentials: 'secrets',
  privacy: 'redaction',
  'browser-redaction': 'redaction',
  perf: 'diagnostics',
  telemetry: 'diagnostics',
  update: 'about',
  updates: 'about',
  version: 'about',
}

const VALID_SETTINGS_TABS = new Set([
  'general',
  'models',
  'secrets',
  'redaction',
  'integrations',
  'shortcuts',
  'plugins',
  'diagnostics',
  'about',
  'connections',
  'skills',
  'rtk',
  'network',
])

export function normalizeSettingsTab(tab?: string | null): string {
  const clean = (tab || '').trim()
  const mapped = TAB_ALIASES[clean] || clean
  return VALID_SETTINGS_TABS.has(mapped) ? mapped : 'general'
}
