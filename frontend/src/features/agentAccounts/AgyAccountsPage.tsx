import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ActionIcon, Alert, Button, Loader, NativeSelect, Table } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQuery } from '@tanstack/react-query'
import { IconDeviceFloppy, IconPlus, IconRefresh, IconSettings, IconSwitchHorizontal, IconTrash } from '@tabler/icons-react'
import { AGY_QUOTA_PAUSED_MESSAGE, accountPlatformMeta, type AccountPlatform } from './agyAccountsApi'
import { AgyAccountDialog, type AccountPrompt } from './AgyAccountDialog'
import { AgyAccountImportDialog } from './AgyAccountImportDialog'
import { AgyQuotaTiles } from './AgyQuotaTiles'
import { agyStamp } from './agyQuotaFormat'
import { AccountRefreshSettings } from './AccountRefreshSettings'
import { useRefreshSettings } from './accountRefresh'
import { useAccountPageRefreshTarget } from './AgyQuotaRefreshProvider'
import { metadataPolicy, platformTargetsOptions, useAgyAccountOverview } from './useAgyAccountOverview'
import { useAgyAccountMutation } from './useAgyAccountMutation'
import './AgyAccountsPage.css'

export function PlatformAccountsPage({ platform }: { platform: AccountPlatform }) {
  const meta = accountPlatformMeta(platform)
  const [params, setParams] = useSearchParams()
  const selection = params.get('environment')
  const [dialog, setDialog] = useState<{ prompt: AccountPrompt; environment: string } | null>(null)
  const [importOpen, setImportOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [settings, setSettings] = useRefreshSettings(platform)
  const targets = useQuery({ ...metadataPolicy, ...platformTargetsOptions(platform) })
  const target = selection ? targets.data?.items.find(item => item.id === selection) : targets.data?.items[0]
  const environment = target?.id ?? ''
  const { accounts, state: targetState, currentID, quotaPaused, quotaCurrentOnly, isolatedQuotaSupported, rows, quotas, refreshing, refresh, refreshLibrary } = useAgyAccountOverview(environment, platform)
  const quotaSupported = quotaPaused ? false : targetState.data?.quota_supported
  const prompt = dialog?.environment === environment ? dialog.prompt : null

  const mutation = useAgyAccountMutation(environment, platform)
  useAccountPageRefreshTarget(environment, Boolean(dialog || importOpen), platform)

  async function openAction(account?: typeof rows[number]) {
    const latest = await targetState.refetch({ cancelRefetch: false })
    if (account) {
      const active = !latest.isError && latest.data ? latest.data.current_account_id : undefined
      setDialog({ environment, prompt: { kind: 'switch', account: { ...account, current: active !== undefined ? active === account.id : account.current } } })
      return
    }
    if (latest.isError || !latest.data) return
    const active = latest.data.current_account_id
    if (active) setDialog({ environment, prompt: { kind: 'save', name: rows.find(row => row.id === active && active !== 'current')?.name ?? '' } })
    else notifications.show({ message: meta.notLoggedInHint })
  }

  return <section className="agy-accounts-page">
    <header className="agy-accounts-toolbar">
      <div><h2>{meta.label}</h2><span className="agy-account-muted">{accounts.data ? `${accounts.data.items.length} 个已保存账号${quotaCurrentOnly ? (isolatedQuotaSupported ? ' · 自动仅探测当前账号，支持手动单刷' : ' · 仅探测当前在用账号') : ''}` : '账号库'}</span></div>
      <div className="agy-accounts-tools">
        {Boolean(targets.data?.items.length) && <div className="agy-target-select">
          <label htmlFor={`${platform}-account-target`}>目标 Agent</label>
          <NativeSelect id={`${platform}-account-target`} value={environment} onChange={event => {
            mutation.reset()
            const next = new URLSearchParams(params)
            next.set('environment', event.currentTarget.value)
            setParams(next, { replace: true })
          }}
            data={[...(target ? [] : [{ value: '', label: '请选择目标 Agent', disabled: true }]),
              ...(targets.data?.items ?? []).map(({ id, name }) => ({ value: id, label: name }))]} disabled={mutation.isPending} />
        </div>}
        <Button variant="default" leftSection={<IconRefresh size={16} />} onClick={() => {
          void targets.refetch()
          if (target) {
            if (quotaCurrentOnly) void accounts.refetch()
            void refresh(quotaCurrentOnly ? 'current' : 'all', { fresh: true })
          } else {
            void accounts.refetch()
          }
        }}
          loading={refreshing} disabled={mutation.isPending || accounts.isPending}>{quotaPaused ? '刷新状态' : quotaCurrentOnly ? '刷新当前额度' : '刷新全部'}</Button>
        <Button variant="default" leftSection={<IconDeviceFloppy size={16} />} onClick={() => void openAction()}
          disabled={!target || refreshing || mutation.isPending}>保存当前账号</Button>
        <Button leftSection={<IconPlus size={16} />} onClick={() => setImportOpen(true)} disabled={mutation.isPending}>导入账号</Button>
        {!quotaPaused && <Button variant="subtle" leftSection={<IconSettings size={16} />} onClick={() => setSettingsOpen(true)}>刷新设置</Button>}
      </div>
    </header>
    {quotaPaused && <Alert color="gray" title="AGY 额度查询已暂停">{AGY_QUOTA_PAUSED_MESSAGE}</Alert>}
    {targets.isError && <Alert color="red" title="无法读取 Agent">{targets.error.message} <Button variant="subtle" size="compact-sm" onClick={() => void targets.refetch()}>重试</Button></Alert>}
    {accounts.isError && <Alert color="red" title="无法读取账号">{accounts.error.message} <Button variant="subtle" size="compact-sm" onClick={() => void accounts.refetch()}>重试</Button></Alert>}
    {targetState.isError && <Alert color="red" title="无法读取目标 Agent 的账号状态">{targetState.error.message} <Button variant="subtle" size="compact-sm" onClick={() => void targetState.refetch()}>重试</Button></Alert>}
    {mutation.isError && <Alert color="red" title="账号操作未完成">{mutation.error.message}</Alert>}
    {mutation.isPending && <Alert role="status">{
      mutation.variables?.kind === 'save'
        ? '正在保存当前账号…'
        : mutation.variables?.kind === 'delete'
          ? '正在删除账号…'
          : `正在切换账号并重新接入 ${meta.shortLabel}…`
    }</Alert>}
    {accounts.isPending && <div className="agy-account-empty" role="status"><Loader size="xs" /> 正在读取账号</div>}
    {targets.isSuccess && !target && <Alert>{targets.data.items.length ? '所选目标不可用，请重新选择目标 Agent。' : meta.targetEmptyHint}</Alert>}
    {accounts.isSuccess && !rows.length && <div className="agy-account-empty">{meta.emptyHint}</div>}
    {accounts.isSuccess && rows.length > 0 && <div className="agy-account-table-wrap" tabIndex={0} role="region" aria-label={`${meta.shortLabel} 账号额度总览`}>
      <Table className="agy-account-table" aria-label={`${meta.shortLabel} 账号额度总览`} verticalSpacing="md" horizontalSpacing="md">
        <colgroup><col className="agy-account-name-col" /><col className="agy-plan-col" /><col /><col className="agy-account-time-col" /><col className="agy-account-actions-col" /></colgroup>
        <Table.Thead><Table.Tr>
          <Table.Th scope="col">账号</Table.Th><Table.Th scope="col">订阅档位</Table.Th><Table.Th scope="col">剩余额度与重置</Table.Th>
          <Table.Th scope="col">更新于</Table.Th><Table.Th scope="col">操作</Table.Th>
        </Table.Tr></Table.Thead>
        <Table.Tbody>{rows.map((account, index) => {
          const quota = quotas[index]
          const subLabel = quota.data?.account_label || account.email
          const canRefreshRow = Boolean(target) && quotaSupported !== false && (!quotaCurrentOnly || account.current || isolatedQuotaSupported)
          return <Table.Tr key={account.id} data-current={account.current || undefined}>
            <Table.Th scope="row">
              <span className="agy-account-name">{account.name}</span>
              {subLabel && subLabel !== account.name && <span className="agy-account-sublabel">{subLabel}</span>}
              {account.current && <span className="agy-current-badge">当前使用</span>}
            </Table.Th>
            <Table.Td><span className="agy-plan" data-known={Boolean(quota.data?.plan || quota.data?.tier_id)}>{quota.data?.plan || quota.data?.tier_id || (quota.data ? '未返回' : '—')}</span></Table.Td>
            <Table.Td aria-busy={quota.isFetching}>
              {quota.error && <div className="agy-account-error" role="status"><strong>额度查询失败</strong><span>{quota.error.message}</span></div>}
              {quota.data ? <AgyQuotaTiles quota={quota.data} /> : !quota.error &&
                <span className="agy-account-muted">{quotaPaused ? '额度查询已暂停' : !target ? '请选择目标 Agent' : quotaSupported === false ? '此系统暂不支持隔离查询' : quota.isFetching ? '正在读取额度…' : quotaCurrentOnly && !account.current ? (isolatedQuotaSupported ? '未自动刷新，可点击右侧刷新' : '仅探测当前在用账号') : '尚未刷新'}</span>}
            </Table.Td>
            <Table.Td className="agy-account-timestamp">
              {quota.data ? <time dateTime={quota.data.as_of}>{agyStamp(quota.data.as_of)}</time> : '—'}
            </Table.Td>
            <Table.Td><div className="agy-row-actions">
              {canRefreshRow && <Button size="compact-sm" variant="default" leftSection={<IconRefresh size={14} />} aria-label={`刷新 ${account.name} 的额度`}
                loading={quota.isFetching} disabled={mutation.isPending || refreshing} onClick={() => void refresh({ id: account.id, manual: true }, { fresh: true })}>刷新</Button>}
              {account.id !== 'current' && target && <Button size="compact-sm" variant="light" leftSection={<IconSwitchHorizontal size={14} />}
                aria-label={account.current ? `重新应用 ${account.name}` : `切换到 ${account.name}`}
                disabled={mutation.isPending || refreshing} onClick={() => void openAction(account)}>
                {account.current ? '重新应用' : '切换'}
              </Button>}
              {meta.canDelete && account.id !== 'current' && <ActionIcon size="sm" variant="subtle" color="red"
                aria-label={`删除 ${account.name}`} disabled={mutation.isPending || refreshing}
                onClick={() => setDialog({ environment, prompt: { kind: 'delete', account } })}>
                <IconTrash size={14} />
              </ActionIcon>}
            </div></Table.Td>
          </Table.Tr>
        })}</Table.Tbody>
      </Table>
    </div>}
    {prompt && (target || prompt.kind === 'delete') && <AgyAccountDialog prompt={prompt} targetName={target?.name ?? meta.label} unsavedCurrent={currentID === 'current'} onClose={() => setDialog(null)}
      onSave={name => mutation.mutate({ kind: 'save', name })}
      onSwitch={(id, force) => mutation.mutate({ kind: 'switch', id, force })}
      onDelete={id => mutation.mutate({ kind: 'delete', id })} />}
    {importOpen && <AgyAccountImportDialog platform={platform} onClose={() => setImportOpen(false)} onImported={() => {
      void refreshLibrary()
      notifications.show({ message: `${meta.shortLabel} 账号已导入`, color: 'green' })
    }} />}
    {settingsOpen && <AccountRefreshSettings platform={meta.label} settings={settings} onChange={setSettings} onClose={() => setSettingsOpen(false)} currentOnly={quotaCurrentOnly} />}
  </section>
}

export function AgyAccountsPage() {
  return <PlatformAccountsPage platform="antigravity" />
}

export function CodexAccountsPage() {
  return <PlatformAccountsPage platform="codex" />
}

export function GrokAccountsPage() {
  return <PlatformAccountsPage platform="grok" />
}
