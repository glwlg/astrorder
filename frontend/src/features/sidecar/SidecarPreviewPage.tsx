import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Center, Loader, Stack, Text } from '@mantine/core'
import { IconFileAlert } from '@tabler/icons-react'
import { useLocation } from 'react-router-dom'
import type { Session } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { useExtensionStore } from '../extensions/extensionStore'
import { useIsOfficeExperience } from '../office/appProfile'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { artifactViewerRegistry, useViewerRegistryVersion } from './registry'
import { resolveArtifactFromLocalPath } from './resolver'
import { SidecarArtifactPane, saveSidecarFileContent } from './SidecarHost'
import type { SidecarTab } from './sidecarStore'

const KIND_TO_MEDIA_TYPE: Record<string, string> = {
  html: 'text/html',
  xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  pdf: 'application/pdf',
  video: 'video/mp4',
  audio: 'audio/mpeg',
}

/**
 * Standalone shell-less file preview route (`/sidecar-preview`) hosted inside
 * MyGo's Right Sidecar WebView2 for HTML, Excel, Word, PPTX, PDF, Video, Audio,
 * Draw.io, Excalidraw, and 3D/CAD artifacts without loading the full Astrorder shell.
 */
export function SidecarPreviewPage() {
  const location = useLocation()
  const viewerRegistryVersion = useViewerRegistryVersion()
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  void enabledPlugins

  const sessionsMap = useAstrorderStore((s) => s.sessions)
  const extensionHydrated = useExtensionStore((s) => s.hydrated)
  const extensionLoading = useExtensionStore((s) => s.loading)
  const extensionHydrateAttemptedRef = useRef(false)

  const params = useMemo(() => new URLSearchParams(location.search), [location.search])
  const rawPath = (params.get('path') || '').trim()
  const kind = (params.get('kind') || '').trim().toLowerCase()
  const sessionId = (params.get('session_id') || '').trim()
  const connectionId = (params.get('connection_id') || '').trim()
  const workspace = (params.get('workspace') || '').trim()
  const explicitName = (params.get('name') || '').trim()
  const explicitMediaType = (params.get('media_type') || '').trim()

  const resolvedSession = useMemo<Session>(() => {
    if (sessionId) {
      for (const s of Object.values(sessionsMap)) {
        if (s && s.id === sessionId) {
          if (!connectionId || !s.connection_id || s.connection_id === connectionId) {
            return s
          }
        }
      }
    }
    return {
      id: sessionId || 'sidecar-preview',
      agent_id: '',
      title: explicitName || rawPath.split(/[\\/]/).pop() || '文件预览',
      workspace: workspace || null,
      connection_id: connectionId || undefined,
      status: 'idle',
      updated_at: new Date().toISOString(),
    }
  }, [connectionId, explicitName, rawPath, sessionId, sessionsMap, workspace])

  const isOfficeMode = useIsOfficeExperience(resolvedSession)

  const artifact = useMemo(() => {
    if (!rawPath) return null
    const inferredMedia = explicitMediaType || KIND_TO_MEDIA_TYPE[kind]
    return resolveArtifactFromLocalPath(rawPath, resolvedSession, {
      name: explicitName || undefined,
      mediaType: inferredMedia || undefined,
    })
  }, [explicitMediaType, explicitName, kind, rawPath, resolvedSession])

  const [viewerOverrideId, setViewerOverrideId] = useState<string>('')
  const [isDirty, setIsDirty] = useState(false)

  useEffect(() => {
    setViewerOverrideId('')
    setIsDirty(false)
  }, [rawPath, kind])

  const tab = useMemo<SidecarTab | null>(() => {
    if (!artifact) return null
    const matched = artifactViewerRegistry.findViewer(artifact)
    const viewerId = viewerOverrideId || matched?.id || ''
    return {
      id: `preview:${artifact.id}`,
      type: 'artifact',
      title: artifact.name || '文件预览',
      viewerId,
      artifact,
      closable: false,
    }
  }, [artifact, viewerOverrideId, viewerRegistryVersion])

  // Only hydrate dynamic ESM viewers on demand when a file has no built-in viewer yet
  // (e.g. drawio / excalidraw / three-viewer), and at most once per mount to prevent retry loops.
  const needsEsmViewer = Boolean(tab && !tab.viewerId)
  useEffect(() => {
    if (!needsEsmViewer || extensionHydrated || extensionLoading || extensionHydrateAttemptedRef.current) {
      return
    }
    extensionHydrateAttemptedRef.current = true
    void useExtensionStore.getState().hydrate()
  }, [extensionHydrated, extensionLoading, needsEsmViewer])

  const handleSelectViewer = useCallback((_tabId: string, nextViewerId: string) => {
    setViewerOverrideId(nextViewerId)
  }, [])

  const handleDirtyChange = useCallback((_tabId: string, dirty: boolean) => {
    setIsDirty(dirty)
  }, [])

  const handleCloseTab = useCallback(() => {
    // Closable by the host MyGo Sidecar tab bar; no-op inside embedded route.
  }, [])

  if (!rawPath || !tab) {
    return (
      <Center style={{ height: '100%', minHeight: 240, padding: 24 }} data-testid="sidecar-preview-empty">
        <Stack align="center" gap={8}>
          <IconFileAlert size={28} color="var(--astr-text-dim)" />
          <Text size="sm" c="dimmed">
            未指定要预览的文件路径
          </Text>
        </Stack>
      </Center>
    )
  }

  if (needsEsmViewer && extensionLoading) {
    return (
      <Center style={{ height: '100%', minHeight: 240 }}>
        <Loader size="sm" color="violet" />
      </Center>
    )
  }

  return (
    <div
      data-testid="sidecar-preview-page"
      style={{
        display: 'flex',
        flexDirection: 'column',
        width: '100%',
        height: '100%',
        minHeight: 0,
        overflow: 'hidden',
      }}
    >
      <div style={{ flex: 1, minHeight: 0, height: '100%', overflow: 'hidden' }}>
        <SidecarArtifactPane
          ownerSessionKey={resolvedSession.id}
          tab={tab}
          session={resolvedSession}
          isActive={true}
          isDirty={isDirty}
          isOfficeMode={isOfficeMode}
          surface="desktop"
          viewerRegistryVersion={viewerRegistryVersion}
          onSelectViewer={handleSelectViewer}
          onDirtyChange={handleDirtyChange}
          onSaveContent={saveSidecarFileContent}
          onCloseTab={handleCloseTab}
        />
      </div>
    </div>
  )
}
