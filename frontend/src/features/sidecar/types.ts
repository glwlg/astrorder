import type { ComponentType, LazyExoticComponent, ReactNode } from 'react'
import type { ArtifactRef } from '../../domain/artifact'
import type { Session } from '../../domain/types'

export interface ViewerContext {
  artifact: ArtifactRef
  session?: Session | null
  isActive?: boolean
  surface?: 'desktop' | 'mobile'
  toolbarAction?: ReactNode
  onSave?: (content: string) => Promise<boolean>
  onDirtyChange?: (dirty: boolean) => void
  onClose?: () => void
}

export type ArtifactViewerComponent =
  | ComponentType<ViewerContext>
  | LazyExoticComponent<ComponentType<ViewerContext>>

export interface ViewerConfigOption {
  key: string
  label: string
  description?: string
  type: 'string' | 'boolean' | 'number' | 'select'
  options?: { label: string; value: string }[]
  defaultValue: unknown
  min?: number
  max?: number
  step?: number
  visibleWhen?: { key: string; value: string | boolean }
}

export type PluginCategory =
  | 'agent'
  | 'development'
  | 'office'
  | 'workspace'
  | 'appearance'
  | 'diagram'
  | 'media'
  | 'runtime'

export interface ArtifactViewer {
  id: string
  title: string
  description?: string
  version?: string
  source?: 'builtin' | 'esm' | 'iframe'
  pluginId?: string
  category?: PluginCategory
  capabilitySlot?: string
  capabilityLabel?: string
  providerConfigKey?: string
  implementationName?: string
  badgeLabel?: string // 如 "[流程图]"、"[架构图]"、"[白板]"
  tabColor?: string // 标签页图标主色调
  icon: ComponentType<{ size?: number; className?: string }>

  /** 声明该插件支持的文件扩展名列表，如 ['.drawio', '.drawio.xml'] */
  extensions?: string[]

  /** 声明该插件支持的 MIME 类型列表，如 ['application/vnd.jgraph.mxfile'] */
  mimeTypes?: string[]

  /** 返回匹配权重，<=0 表示不支持，越高越优先（默认根据 extensions / mimeTypes 自动打分） */
  supports?: (artifact: ArtifactRef) => number

  component: ArtifactViewerComponent
  renderBadge?: (artifact: ArtifactRef, onOpen: () => void) => ReactNode
  capabilities: {
    canEdit: boolean
  }
  /** 可配置选项声明 */
  configOptions?: ViewerConfigOption[]
  /** 可选设置快捷入口（插件启用时在卡片内显示） */
  settingsAction?: { tab: string; label: string }
  /** 插件注册能力说明、文档与支持的组件清单（点击插件右上角叹号查看） */
  documentation?: {
    summary?: string
    sections?: Array<{ title: string; content: string }>
    supportedComponents?: Array<{
      name: string
      label: string
      description: string
      triggerKeys?: string[]
    }>
  }
}
