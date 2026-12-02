import { useMemo, useState } from 'react'
import {
  IconCheck,
  IconExternalLink,
  IconKey,
  IconLock,
  IconPlus,
  IconShieldCheck,
  IconTrash,
} from '@tabler/icons-react'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  api,
  type BotSecretBinding,
  type BotSummary,
  type SecretView,
} from '../../api/client'

interface BotSecretBindingsSectionProps {
  bot: BotSummary
  active?: boolean
  onUpdated: () => void
}

function defaultEnvNameForField(alias: string, fieldKey: string, fieldEnvName?: string): string {
  if (fieldEnvName?.trim()) return fieldEnvName.trim()
  return `${alias}_${fieldKey}`.replace(/[^a-zA-Z0-9_]/g, '_').toUpperCase()
}

function openSecretsSettings() {
  window.dispatchEvent(
    new CustomEvent('astrorder:open-settings', {
      detail: { tab: 'secrets' },
    }),
  )
}

export function BotSecretBindingsSection({ bot, active = true, onUpdated }: BotSecretBindingsSectionProps) {
  const queryClient = useQueryClient()
  const secretsQuery = useQuery({
    queryKey: ['astrorder', 'secrets'],
    queryFn: () => api.listSecrets(),
    enabled: active,
  })

  const allSecrets = useMemo(() => secretsQuery.data?.items || [], [secretsQuery.data?.items])
  const allProviders = useMemo(() => secretsQuery.data?.providers || [], [secretsQuery.data?.providers])
  const secretMap = useMemo(() => {
    const map = new Map<string, SecretView>()
    for (const s of allSecrets) map.set(s.id, s)
    return map
  }, [allSecrets])
  const providerMap = useMemo(() => {
    const map = new Map<string, (typeof allProviders)[number]>()
    for (const p of allProviders) map.set(p.id, p)
    return map
  }, [allProviders])

  const bindings = useMemo(() => bot.secret_bindings || [], [bot.secret_bindings])
  const unboundSecrets = useMemo(() => {
    const boundIds = new Set(bindings.map((b) => b.secret_id))
    return allSecrets.filter((s) => !boundIds.has(s.id))
  }, [allSecrets, bindings])

  const [selectedSecretId, setSelectedSecretId] = useState('')
  const [newAlias, setNewAlias] = useState('')
  const [newAllowEnvExec, setNewAllowEnvExec] = useState(false)
  const [saving, setSaving] = useState(false)

  const persistBindings = async (next: BotSecretBinding[], successMsg: string) => {
    setSaving(true)
    try {
      await api.updateBot(bot.id, { secret_bindings: next })
      onUpdated()
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'secrets'] })
      notifications.show({ color: 'teal', message: successMsg })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '更新密钥引用失败',
      })
    } finally {
      setSaving(false)
    }
  }

  const handleBind = async () => {
    const targetId = selectedSecretId || unboundSecrets[0]?.id || ''
    if (!targetId) return
    const sec = secretMap.get(targetId)
    const alias = (newAlias.trim() || sec?.slug || targetId).toLowerCase().replace(/[^a-z0-9_-]+/g, '_')
    if (bindings.some((b) => b.alias.toLowerCase() === alias)) {
      notifications.show({ color: 'orange', message: `引用别名「${alias}」已存在，请换一个别名` })
      return
    }
    const next: BotSecretBinding[] = [
      ...bindings,
      {
        secret_id: targetId,
        alias,
        allow_env_exec: newAllowEnvExec,
      },
    ]
    await persistBindings(next, `已授权密钥「${sec?.name || alias}」给当前专才 Bot`)
    setSelectedSecretId('')
    setNewAlias('')
    setNewAllowEnvExec(false)
  }

  const handleToggleEnvExec = async (binding: BotSecretBinding, allowEnvExec: boolean) => {
    const next = bindings.map((item) =>
      item.secret_id === binding.secret_id ? { ...item, allow_env_exec: allowEnvExec } : item,
    )
    await persistBindings(
      next,
      allowEnvExec
        ? `已为「${binding.alias}」开启 L2 受控子进程环境变量注入`
        : `已将「${binding.alias}」切回 L1 零明文代理模式`,
    )
  }

  const handleEnvMapChange = async (binding: BotSecretBinding, fieldKey: string, envName: string) => {
    const clean = envName.trim().toUpperCase().replace(/[^A-Z0-9_]/g, '_')
    const nextEnvMap = { ...(binding.env_map || {}) }
    if (clean) {
      nextEnvMap[fieldKey] = clean
    } else {
      delete nextEnvMap[fieldKey]
    }
    const next = bindings.map((item) =>
      item.secret_id === binding.secret_id
        ? { ...item, env_map: Object.keys(nextEnvMap).length > 0 ? nextEnvMap : undefined }
        : item,
    )
    await persistBindings(next, `已更新「${binding.alias}」的环境变量映射`)
  }

  const handleRemove = async (binding: BotSecretBinding) => {
    const next = bindings.filter((item) => item.secret_id !== binding.secret_id)
    await persistBindings(next, `已取消「${binding.alias}」的密钥授权，相关临时代理令牌立即失效`)
  }

  const effectiveSelectedId = selectedSecretId || unboundSecrets[0]?.id || ''
  const selectedSecretObj = effectiveSelectedId ? secretMap.get(effectiveSelectedId) : undefined

  return (
    <section className="bot-settings-section" aria-label="密钥引用与安全授权">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 12, flexWrap: 'wrap' }}>
        <div>
          <h3 className="bot-settings-heading" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <IconKey size={16} aria-hidden="true" />
            <span>密钥引用（安全授权）</span>
          </h3>
          <p className="bot-settings-sub">
            将密钥库中加密托管的凭证按需授权给此专才 Bot。默认采用 <strong>L1 零明文代理 / 令牌代换</strong>，Agent 永远接触不到真实密钥；仅当官方 SDK 需本地签名或强依赖 ENV 时，可按需开启 L2 受控子进程注入。
          </p>
        </div>
        <button type="button" className="bot-link-btn" onClick={openSecretsSettings}>
          <IconExternalLink size={13} aria-hidden="true" />
          <span>前往密钥管理</span>
        </button>
      </div>

      {bindings.length > 0 && (
        <ul className="bot-secret-list">
          {bindings.map((binding) => {
            const sec = secretMap.get(binding.secret_id)
            const linkedProvider = sec?.provider_id ? providerMap.get(sec.provider_id) : undefined
            const hasTokenRule = Boolean(sec?.token_exchange?.url)
            const sampleHost = sec?.allowed_hosts?.[0] || 'api.example.com'
            const sampleKey = sec?.fields?.[0]?.key || 'api_key'
            const pluginUsage = linkedProvider?.usage_examples?.replaceAll('{{alias}}', binding.alias)
            return (
              <li key={binding.secret_id} className="bot-secret-item">
                <div className="bot-secret-item-head">
                  <div className="bot-secret-item-title">
                    <span className="bot-secret-name">{sec?.name || binding.secret_id}</span>
                    <code className="bot-secret-alias">{binding.alias}</code>
                    <span className={`bot-secret-badge ${binding.allow_env_exec ? 'is-l2' : 'is-l1'}`}>
                      {binding.allow_env_exec ? (
                        <>
                          <IconLock size={11} aria-hidden="true" />
                          L1 零明文 + L2 子进程注入
                        </>
                      ) : (
                        <>
                          <IconShieldCheck size={11} aria-hidden="true" />
                          L1 零明文代理（推荐）
                        </>
                      )}
                    </span>
                    {sec && !sec.enabled && (
                      <span className="bot-secret-badge is-warn">密钥已停用</span>
                    )}
                    {!sec && !secretsQuery.isLoading && (
                      <span className="bot-secret-badge is-warn">密钥不存在或已删除</span>
                    )}
                  </div>
                  <button
                    type="button"
                    className="bot-btn-ghost bot-btn-sm"
                    disabled={saving}
                    aria-label={`移除密钥 ${binding.alias}`}
                    onClick={() => void handleRemove(binding)}
                  >
                    <IconTrash size={13} aria-hidden="true" />
                    <span>取消授权</span>
                  </button>
                </div>

                {sec && (
                  <div className="bot-secret-meta-line">
                    <span>
                      字段：{sec.fields.map((f) => `${f.key}${f.sensitive ? '(加密)' : ''}`).join('、')}
                    </span>
                    {sec.allowed_hosts.length > 0 && (
                      <span> · 白名单域名：{sec.allowed_hosts.join(', ')}</span>
                    )}
                  </div>
                )}

                <label className="bot-checkbox-label" style={{ marginTop: 4 }}>
                  <input
                    type="checkbox"
                    checked={Boolean(binding.allow_env_exec)}
                    disabled={saving}
                    onChange={(e) => void handleToggleEnvExec(binding, e.currentTarget.checked)}
                  />
                  <span>
                    允许 L2 受控子进程环境变量注入（仅通过 <code>astrorder-agent secrets exec</code> 注入目标脚本，不进入 Agent 自身环境，stdout/stderr 实时脱敏）
                  </span>
                </label>

                {binding.allow_env_exec && sec && sec.fields.length > 0 && (
                  <div className="bot-secret-env-grid">
                    {sec.fields.map((f) => {
                      const currentEnv =
                        binding.env_map?.[f.key] || defaultEnvNameForField(binding.alias, f.key, f.env_name)
                      return (
                        <div key={f.key} className="bot-secret-env-cell">
                          <label htmlFor={`env-${binding.secret_id}-${f.key}`} className="bot-field-hint">
                            字段 <code>{f.key}</code> → 环境变量
                          </label>
                          <input
                            id={`env-${binding.secret_id}-${f.key}`}
                            className="bot-input"
                            style={{ fontSize: 12, padding: '5px 8px' }}
                            defaultValue={currentEnv}
                            autoCorrect="off"
                            autoCapitalize="none"
                            spellCheck={false}
                            disabled={saving}
                            onBlur={(e) => {
                              if (e.currentTarget.value.trim() !== currentEnv) {
                                void handleEnvMapChange(binding, f.key, e.currentTarget.value)
                              }
                            }}
                          />
                        </div>
                      )
                    })}
                  </div>
                )}

                <details className="bot-secret-usage-details">
                  <summary>查看给 Bot / 官方 SDK 的调用方式</summary>
                  <pre className="bot-secret-usage-pre">
                    {pluginUsage
                      ? `${pluginUsage}${
                          binding.allow_env_exec
                            ? `\n\n# L2 受控子进程环境变量注入（不进 Agent 环境，实时输出脱敏）：\nastrorder-agent secrets exec --alias ${binding.alias} -- <your-sdk-command>`
                            : ''
                        }`
                      : `# 方式 1（通用零明文占位符代理，支持任意白名单 HTTPS 接口）：
astrorder-agent secrets http --alias ${binding.alias} --method POST \\
  --url https://${sampleHost}/v1/resource ${hasTokenRule ? '--auth token' : `-H "Authorization: Bearer {{secret:${sampleKey}}}"`} --body-file payload.json

# 方式 2（本地反向代理基址，适配可配 base_url 的官方 SDK）：
astrorder-agent secrets gateway-url --alias ${binding.alias}${hasTokenRule ? ' --auth token' : ''}${
                          hasTokenRule
                            ? `\n\n# 方式 3（短期令牌代换，永久密钥永不离开星序）：\nastrorder-agent secrets token --alias ${binding.alias}`
                            : ''
                        }${
                          binding.allow_env_exec
                            ? `\n\n# L2 受控子进程环境变量注入（不进 Agent 环境，实时输出脱敏）：\nastrorder-agent secrets exec --alias ${binding.alias} -- <your-sdk-command>`
                            : ''
                        }`}
                  </pre>
                </details>
              </li>
            )
          })}
        </ul>
      )}

      {allSecrets.length === 0 ? (
        <div className="bot-preset-add-card">
          <p className="bot-field-hint" style={{ margin: 0 }}>
            密钥库中暂无可引用的密钥。点击右上角「前往密钥管理」先配置好微信公众号或其他平台密钥，再回来勾选授权。
          </p>
        </div>
      ) : unboundSecrets.length > 0 ? (
        <div className="bot-preset-add-card">
          <div className="bot-field-row">
            <div className="bot-field">
              <label htmlFor="cfg-bind-secret-select" className="bot-label">
                选择要授权的密钥
              </label>
              <select
                id="cfg-bind-secret-select"
                className="bot-select"
                value={effectiveSelectedId}
                onChange={(e) => setSelectedSecretId(e.target.value)}
              >
                {unboundSecrets.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name} ({s.slug}){s.enabled ? '' : ' [已停用]'}
                  </option>
                ))}
              </select>
            </div>
            <div className="bot-field">
              <label htmlFor="cfg-bind-secret-alias" className="bot-label">
                引用别名（可选）
              </label>
              <input
                id="cfg-bind-secret-alias"
                className="bot-input"
                value={newAlias}
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                placeholder={selectedSecretObj?.slug || '例如：open_api'}
                onChange={(e) => setNewAlias(e.target.value)}
              />
            </div>
          </div>

          <label className="bot-checkbox-label">
            <input
              type="checkbox"
              checked={newAllowEnvExec}
              onChange={(e) => setNewAllowEnvExec(e.target.checked)}
            />
            <span>同时允许 L2 受控子进程环境变量注入（默认关闭，仅推荐 L1 零明文代理）</span>
          </label>

          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="bot-btn-secondary bot-btn-sm"
              disabled={saving || !effectiveSelectedId}
              onClick={() => void handleBind()}
            >
              {saving ? <IconCheck size={14} aria-hidden="true" /> : <IconPlus size={14} aria-hidden="true" />}
              <span>{saving ? '授权中…' : '授权给此 Bot'}</span>
            </button>
          </div>
        </div>
      ) : (
        <p className="bot-field-hint" style={{ margin: 0 }}>
          密钥库中的全部密钥均已授权给此 Bot；如需新增其他平台凭证，请点击右上角「前往密钥管理」。
        </p>
      )}
    </section>
  )
}
