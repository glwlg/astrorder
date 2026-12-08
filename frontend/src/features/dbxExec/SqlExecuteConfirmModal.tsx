import { useMemo, useState } from 'react'
import { Alert, Badge, Button, Group, Modal, Select, Stack, Text } from '@mantine/core'
import {
  IconAlertTriangle,
  IconChevronDown,
  IconChevronRight,
  IconCode,
  IconDatabase,
  IconFileCode,
  IconPlayerPlay,
  IconShieldLock,
} from '@tabler/icons-react'
import type { DbxSqlClassification, ProjectDatabaseTarget } from '../../api/client'
import { highlightCodeLines } from '../../components/markdownHighlight'
import { classifySql } from './sqlSafety'
import { formatTargetLabel } from './projectDbStore'

export interface SqlConfirmRequest {
  sql: string
  sourceKind: 'snippet' | 'file'
  sourceName: string
  sourcePath?: string
  target: ProjectDatabaseTarget
  classification?: DbxSqlClassification
}

export interface SqlBatchConfirmStep {
  order: number
  runKey: string
  label: string
  sourceKind: 'snippet' | 'file'
  sourcePath?: string
  sql: string
  classification: DbxSqlClassification
}

export interface SqlBatchConfirmRequest {
  target: ProjectDatabaseTarget
  steps: SqlBatchConfirmStep[]
}

function BatchStepSqlPreview({ sql }: { sql: string }) {
  const highlightedLines = useMemo(() => {
    const displaySql = sql.replace(/\r\n/g, '\n').replace(/\n$/, '')
    return highlightCodeLines(displaySql, 'sql', { maxChars: 32_000, maxLines: 500 })
  }, [sql])

  return (
    <div className="sql-batch-step-preview" data-testid="sql-batch-step-preview">
      <pre className="sql-confirm-code-pre">
        <code className="sql-confirm-code">
          {highlightedLines.map((lineNodes, idx) => (
            <span className="sql-confirm-line" key={idx}>
              <span className="sql-confirm-line-no" aria-hidden="true">
                {idx + 1}
              </span>
              <span className="sql-confirm-line-code">
                {lineNodes.length > 0 ? lineNodes : ' '}
                {idx < highlightedLines.length - 1 ? '\n' : ''}
              </span>
            </span>
          ))}
        </code>
      </pre>
    </div>
  )
}

export function SqlBatchConfirmModal({
  request,
  targets,
  executing,
  onChangeTarget,
  onCancel,
  onConfirm,
}: {
  request: SqlBatchConfirmRequest | null
  targets: ProjectDatabaseTarget[]
  executing?: boolean
  onChangeTarget: (targetId: string) => void
  onCancel: () => void
  onConfirm: () => void
}) {
  const [expandedOverrides, setExpandedOverrides] = useState<Record<string, boolean>>({})

  if (!request || request.steps.length === 0) return null

  const isProd = request.target.is_prod
  const writeSteps = request.steps.filter((s) => !s.classification.read_only_allowed)
  const readOnlyCount = request.steps.length - writeSteps.length
  const hasDestructive = request.steps.some((s) => s.classification.risk_level === 'destructive')
  const defaultExpandWrites = writeSteps.length <= 4

  const targetOptions = targets.map((t) => ({
    value: t.id,
    label: `${formatTargetLabel(t)}${t.is_prod ? ' [PROD]' : ''}`,
  }))

  const isStepExpanded = (step: SqlBatchConfirmStep) => {
    if (expandedOverrides[step.runKey] !== undefined) {
      return expandedOverrides[step.runKey]
    }
    return defaultExpandWrites && !step.classification.read_only_allowed
  }

  const expandedCount = request.steps.reduce((acc, step) => acc + (isStepExpanded(step) ? 1 : 0), 0)
  const allExpanded = expandedCount === request.steps.length

  const toggleStep = (runKey: string, current: boolean) => {
    setExpandedOverrides((prev) => ({ ...prev, [runKey]: !current }))
  }

  const toggleAllSteps = () => {
    const nextExpanded = !allExpanded
    const nextOverrides: Record<string, boolean> = {}
    for (const step of request.steps) {
      nextOverrides[step.runKey] = nextExpanded
    }
    setExpandedOverrides(nextOverrides)
  }

  const writeSummaryText =
    writeSteps.length <= 4
      ? `本次流水线包含 ${writeSteps.length} 个写入/DDL 步骤：${writeSteps.map((s) => `${s.order}. ${s.label}`).join('、')}`
      : `本次流水线包含 ${writeSteps.length} 个写入/DDL 步骤（含 #${writeSteps[0].order} ${writeSteps[0].label}、#${writeSteps[1].order} ${writeSteps[1].label} 等），请展开下方步骤核对完整 SQL。`

  return (
    <Modal
      opened
      onClose={() => {
        if (!executing) onCancel()
      }}
      title={
        <Group gap="xs">
          <IconShieldLock
            size={18}
            style={{ color: isProd || hasDestructive ? 'var(--astr-red)' : 'var(--astr-yellow)' }}
          />
          <Text fw={650} size="sm">
            确认按序执行 SQL 清单（{request.steps.length} 步）
          </Text>
          {isProd && (
            <Badge size="xs" color="red" variant="filled">
              PROD
            </Badge>
          )}
        </Group>
      }
      centered
      size="min(960px, 92vw)"
      classNames={{
        content: 'sql-confirm-modal-content sql-batch-confirm-modal-content',
        body: 'sql-batch-confirm-modal-body',
      }}
    >
      <div className="sql-batch-confirm-stack">
        {isProd && (
          <div className="sql-confirm-prod-banner" role="alert">
            <IconAlertTriangle size={16} style={{ flexShrink: 0 }} />
            <span>
              生产环境保护：当前目标标记为 PROD，以下 {request.steps.length} 步 SQL
              将按顺序依次在生产库执行，任一步骤失败会立即中止后续步骤。
            </span>
          </div>
        )}

        <Group justify="space-between" align="flex-end" wrap="wrap" gap="xs">
          {targetOptions.length > 1 ? (
            <Select
              label="目标数据库"
              size="xs"
              data={targetOptions}
              value={request.target.id}
              onChange={(val) => {
                if (val) onChangeTarget(val)
              }}
              style={{ flex: 1, minWidth: 240 }}
              comboboxProps={{ withinPortal: true, zIndex: 4100 }}
            />
          ) : (
            <Stack gap={2} style={{ flex: 1 }}>
              <Text size="xs" c="dimmed">
                目标数据库
              </Text>
              <Group gap={6}>
                <IconDatabase size={14} style={{ color: isProd ? 'var(--astr-red)' : 'var(--astr-indigo)' }} />
                <Text size="xs" fw={650}>
                  {request.target.connection_name}
                  {request.target.database ? ` / ${request.target.database}` : ''}
                  {request.target.schema ? ` · ${request.target.schema}` : ''}
                </Text>
                {isProd && (
                  <Badge size="xs" color="red" variant="light">
                    PROD
                  </Badge>
                )}
              </Group>
            </Stack>
          )}

          <Group gap={6}>
            {writeSteps.length > 0 && (
              <Badge size="sm" variant="light" color={hasDestructive ? 'red' : 'orange'}>
                写/DDL {writeSteps.length} 步
              </Badge>
            )}
            {readOnlyCount > 0 && (
              <Badge size="sm" variant="light" color="teal">
                只读 {readOnlyCount} 步
              </Badge>
            )}
            <Badge size="sm" variant="outline" color="gray">
              遇错立即中止
            </Badge>
          </Group>
        </Group>

        {writeSteps.length > 0 && (
          <Alert
            color={hasDestructive || isProd ? 'red' : 'orange'}
            variant="light"
            py={6}
            px="sm"
            icon={<IconAlertTriangle size={15} />}
          >
            <Text size="xs">{writeSummaryText}</Text>
          </Alert>
        )}

        <div className="sql-batch-step-toolbar">
          <Text size="xs" c="dimmed">
            点击步骤展开核对完整 SQL（已展开 {expandedCount} / {request.steps.length}）
          </Text>
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            color="gray"
            aria-expanded={allExpanded}
            onClick={toggleAllSteps}
          >
            {allExpanded ? '全部收起' : '全部展开'}
          </Button>
        </div>

        <div className="sql-batch-step-list" role="list" aria-label="待按序执行的 SQL 步骤">
          {request.steps.map((step) => {
            const isDestructive = step.classification.risk_level === 'destructive'
            const isWrite = !step.classification.read_only_allowed
            const expanded = isStepExpanded(step)
            const toneClass = isDestructive ? ' is-destructive' : isWrite ? ' is-write' : ' is-readonly'
            return (
              <div
                key={step.runKey}
                className={`sql-batch-step-item${toneClass}${expanded ? ' is-expanded' : ''}`}
                role="listitem"
              >
                <button
                  type="button"
                  className="sql-batch-step-header"
                  onClick={() => toggleStep(step.runKey, expanded)}
                  aria-expanded={expanded}
                >
                  <span className="sql-batch-step-left">
                    {expanded ? <IconChevronDown size={13} style={{ flexShrink: 0 }} /> : <IconChevronRight size={13} style={{ flexShrink: 0 }} />}
                    <span className="sql-batch-step-order">#{step.order}</span>
                    {step.sourceKind === 'file' ? (
                      <IconFileCode size={13} style={{ flexShrink: 0, color: 'var(--astr-muted)' }} />
                    ) : (
                      <IconCode size={13} style={{ flexShrink: 0, color: 'var(--astr-muted)' }} />
                    )}
                    <span className="sql-batch-step-label" title={step.sourcePath || step.label}>
                      {step.label}
                    </span>
                  </span>
                  <span className="sql-batch-step-badges">
                    <Badge
                      size="xs"
                      variant="light"
                      color={isDestructive ? 'red' : isWrite ? 'orange' : 'teal'}
                    >
                      {isDestructive ? '高危 DDL' : isWrite ? '写/DDL' : '只读'}
                    </Badge>
                    <Badge size="xs" variant="outline" color="gray">
                      {step.classification.statement_count} 条
                    </Badge>
                  </span>
                </button>
                {expanded && step.classification.warnings && step.classification.warnings.length > 0 && (
                  <div className="sql-batch-step-warning">{step.classification.warnings.join('；')}</div>
                )}
                {expanded && <BatchStepSqlPreview sql={step.sql} />}
              </div>
            )
          })}
        </div>

        <Group justify="flex-end" gap="xs" mt={4}>
          <Button size="xs" variant="subtle" color="gray" data-autofocus disabled={executing} onClick={onCancel}>
            取消
          </Button>
          <Button
            size="xs"
            color={isProd || hasDestructive ? 'red' : 'indigo'}
            leftSection={<IconPlayerPlay size={14} />}
            loading={executing}
            onClick={onConfirm}
          >
            {isProd
              ? `确认在 PROD 按序执行 (${request.steps.length} 步)`
              : `确认按序执行 (${request.steps.length} 步)`}
          </Button>
        </Group>
      </div>
    </Modal>
  )
}

export function SqlExecuteConfirmModal({
  request,
  targets,
  executing,
  onChangeTarget,
  onOpenInDbx,
  onCancel,
  onConfirm,
}: {
  request: SqlConfirmRequest | null
  targets: ProjectDatabaseTarget[]
  executing?: boolean
  onChangeTarget: (targetId: string) => void
  onOpenInDbx?: () => void
  onCancel: () => void
  onConfirm: () => void
}) {
  const classification = useMemo(
    () => (request ? request.classification || classifySql(request.sql) : null),
    [request],
  )
  const highlightedLines = useMemo(() => {
    if (!request) return []
    const displaySql = request.sql.replace(/\r\n/g, '\n').replace(/\n$/, '')
    return highlightCodeLines(displaySql, 'sql', { maxChars: 64_000, maxLines: 1500 })
  }, [request])

  if (!request || !classification) return null

  const isProd = request.target.is_prod
  const isDestructive = classification.risk_level === 'destructive'
  const isWrite = classification.risk_level === 'write'
  const riskBadge = isDestructive
    ? { color: 'red', label: '高危 DDL / 无条件变更' }
    : isWrite
      ? { color: 'orange', label: classification.statement_count > 1 ? `多语句脚本 (${classification.statement_count} 条)` : '写入 / 变更语句' }
      : { color: 'yellow', label: '生产环境只读查询' }

  const targetOptions = targets.map((t) => ({
    value: t.id,
    label: `${formatTargetLabel(t)}${t.is_prod ? ' [PROD]' : ''}`,
  }))

  return (
    <Modal
      opened
      onClose={() => {
        if (!executing) onCancel()
      }}
      title={
        <Group gap="xs">
          <IconShieldLock size={18} style={{ color: isProd || isDestructive ? 'var(--astr-red)' : 'var(--astr-yellow)' }} />
          <Text fw={650} size="sm">
            确认执行 SQL
          </Text>
          {isProd && (
            <Badge size="xs" color="red" variant="filled">
              PROD
            </Badge>
          )}
        </Group>
      }
      centered
      size="min(960px, 92vw)"
      classNames={{ content: 'sql-confirm-modal-content' }}
    >
      <Stack gap="sm">
        {isProd && (
          <div className="sql-confirm-prod-banner" role="alert">
            <IconAlertTriangle size={16} style={{ flexShrink: 0 }} />
            <span>生产环境保护：当前目标标记为 PROD，请仔细核对库名与完整 SQL 后再执行。</span>
          </div>
        )}

        <Group justify="space-between" align="flex-end" wrap="wrap" gap="xs">
          {targetOptions.length > 1 ? (
            <Select
              label="目标数据库"
              size="xs"
              data={targetOptions}
              value={request.target.id}
              onChange={(val) => {
                if (val) onChangeTarget(val)
              }}
              style={{ flex: 1, minWidth: 240 }}
              comboboxProps={{ withinPortal: true, zIndex: 4100 }}
            />
          ) : (
            <Stack gap={2} style={{ flex: 1 }}>
              <Text size="xs" c="dimmed">
                目标数据库
              </Text>
              <Group gap={6}>
                <IconDatabase size={14} style={{ color: isProd ? 'var(--astr-red)' : 'var(--astr-indigo)' }} />
                <Text size="xs" fw={650}>
                  {request.target.connection_name}
                  {request.target.database ? ` / ${request.target.database}` : ''}
                  {request.target.schema ? ` · ${request.target.schema}` : ''}
                </Text>
                {isProd && (
                  <Badge size="xs" color="red" variant="light">
                    PROD
                  </Badge>
                )}
              </Group>
            </Stack>
          )}

          <Group gap={6}>
            <Badge size="sm" variant="light" color={riskBadge.color}>
              {riskBadge.label}
            </Badge>
            <Badge size="sm" variant="outline" color="gray">
              {classification.statement_count} 条语句
            </Badge>
          </Group>
        </Group>

        {classification.warnings && classification.warnings.length > 0 && (
          <Alert
            color={isDestructive || isProd ? 'red' : 'orange'}
            variant="light"
            py={6}
            px="sm"
            icon={<IconAlertTriangle size={15} />}
          >
            <Text size="xs">{classification.warnings.join('；')}</Text>
          </Alert>
        )}

        <Stack gap={6}>
          <Group justify="space-between" align="center" wrap="nowrap" gap="sm">
            <Group gap={6} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
              <IconFileCode size={14} style={{ color: 'var(--astr-muted)', flexShrink: 0 }} />
              <Text
                size="xs"
                c="dimmed"
                fw={550}
                className="sql-confirm-file-path"
                title={request.sourceKind === 'file' ? (request.sourcePath || request.sourceName) : undefined}
              >
                {request.sourceKind === 'file' ? `SQL 文件：${request.sourcePath || request.sourceName}` : 'SQL 内容预览'}
              </Text>
            </Group>
            <Text size="xs" c="dimmed" style={{ flexShrink: 0, fontVariantNumeric: 'tabular-nums' }}>
              {highlightedLines.length} 行
            </Text>
          </Group>
          <div className="sql-confirm-preview" role="region" aria-label="SQL 内容预览">
            <pre className="sql-confirm-code-pre">
              <code className="sql-confirm-code">
                {highlightedLines.map((lineNodes, idx) => (
                  <span className="sql-confirm-line" key={idx}>
                    <span className="sql-confirm-line-no" aria-hidden="true">
                      {idx + 1}
                    </span>
                    <span className="sql-confirm-line-code">
                      {lineNodes.length > 0 ? lineNodes : ' '}
                      {idx < highlightedLines.length - 1 ? '\n' : ''}
                    </span>
                  </span>
                ))}
              </code>
            </pre>
          </div>
        </Stack>

        <Group justify="space-between" mt={4}>
          <div>
            {onOpenInDbx && (
              <Button
                size="xs"
                variant="subtle"
                color="gray"
                leftSection={<IconDatabase size={14} />}
                disabled={executing}
                onClick={() => {
                  onCancel()
                  onOpenInDbx()
                }}
              >
                改在 DBX 打开
              </Button>
            )}
          </div>
          <Group gap="xs">
            <Button size="xs" variant="subtle" color="gray" data-autofocus disabled={executing} onClick={onCancel}>
              取消
            </Button>
            <Button
              size="xs"
              color={isProd || isDestructive ? 'red' : 'indigo'}
              leftSection={<IconPlayerPlay size={14} />}
              loading={executing}
              onClick={onConfirm}
            >
              {isProd ? '确认在 PROD 执行' : '确认执行'}
            </Button>
          </Group>
        </Group>
      </Stack>
    </Modal>
  )
}
