import { IconBrain } from '@tabler/icons-react'
import type { ArtifactRef } from '../../../../domain/artifact'
import type { ArtifactViewer, ViewerContext } from '../../types'
import { SidecarMemoryPanel } from '../../SidecarMemoryPanel'

export const memoryViewer: ArtifactViewer = {
  id: 'memory-viewer',
  title: '识海知识与记忆',
  description: '原生识海 L1 认知记忆与 L2 经验规范库，支持向量与关键词混合按需召回、经验沉淀与核验刷新',
  version: '0.2.0',
  category: 'workspace',
  capabilitySlot: 'knowledge-memory',
  capabilityLabel: '识海知识与记忆',
  providerConfigKey: 'provider',
  badgeLabel: '[识海]',
  tabColor: 'var(--astr-indigo, #6366f1)',
  icon: IconBrain,
  extensions: ['.noosphere.md'],
  supports: (artifact: ArtifactRef): number => {
    if (
      artifact.mediaType === 'application/x-noosphere-memory' ||
      artifact.id.startsWith('memory:noosphere') ||
      artifact.id.startsWith('memory:')
    ) {
      return 100
    }
    return 0
  },
  capabilities: { canEdit: false },
  configOptions: [
    {
      key: 'provider',
      label: '工具实现',
      description: '选择跨 Agent 知识库与长期记忆的底层实现，当前由星序原生识海（Noosphere）提供',
      type: 'select',
      options: [{ label: '识海 (Noosphere)', value: 'noosphere' }],
      defaultValue: 'noosphere',
    },
  ],
  settingsAction: { tab: 'models', label: '配置向量模型' },
  component: MemoryViewerComponent,
  documentation: {
    summary: '由星序原生识海（Noosphere）统一提供跨 Agent 的 L1 认知记忆与 L2 项目经验规范库，按需召回、零普通会话自动注入。',
    sections: [
      {
        title: '混合语义召回与 L2 经验治理',
        content: '融合向量余弦、FTS5 全文检索与星图扩散，默认按当前项目与领域返回精炼 L0 摘要与核验日期，并支持在侧边栏快速沉淀经验与刷新核验状态。',
      },
    ],
  },
}

function MemoryViewerComponent({ isActive, session }: ViewerContext) {
  if (!isActive) return null
  return <SidecarMemoryPanel session={session} />
}
