import { MantineProvider } from '@mantine/core'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  api,
  type BrowserRedactionConfig,
  type BrowserRedactionStatsResponse,
} from '../../api/client'
import { BrowserRedactionPage } from './BrowserRedactionPage'

vi.mock('../../api/client', async () => {
  const actual = await vi.importActual<typeof import('../../api/client')>('../../api/client')
  return {
    ...actual,
    api: {
      ...actual.api,
      getBrowserRedactionConfig: vi.fn(),
      saveBrowserRedactionConfig: vi.fn(),
      getBrowserRedactionStats: vi.fn(),
      testBrowserRedaction: vi.fn(),
      clearBrowserRedactionEvents: vi.fn(),
    },
  }
})

const fixtureConfig: BrowserRedactionConfig = {
  enabled: true,
  scope: 'model_only',
  render_mode: 'label',
  show_banner: true,
  builtin_rules: {
    password_inputs: true,
    secrets_and_tokens: true,
    vault_secrets: true,
    phone: true,
    id_card: true,
    bank_card: true,
    email: true,
    private_ip: false,
  },
  custom_terms: [
    {
      id: 'term_1',
      pattern: '星海科技有限公司',
      category: 'company',
      label: '公司全称',
      is_regex: false,
      case_sensitive: false,
      enabled: true,
    },
  ],
  site_rules: [],
}

const fixtureStats: BrowserRedactionStatsResponse = {
  days: 7,
  enabled: true,
  scope: 'model_only',
  render_mode: 'label',
  total_redacted: 128,
  unique_values: 14,
  total_checked: 36,
  hit_requests: 29,
  screenshot_hits: 96,
  text_hits: 32,
  protected_domains: 2,
  daily_series: [
    { date: '2026-12-19', label: '12月19日', redacted: 10, checked: 4 },
    { date: '2026-12-20', label: '12月20日', redacted: 18, checked: 6 },
    { date: '2026-12-21', label: '12月21日', redacted: 12, checked: 3 },
    { date: '2026-12-22', label: '12月22日', redacted: 22, checked: 7 },
    { date: '2026-12-23', label: '12月23日', redacted: 15, checked: 4 },
    { date: '2026-12-24', label: '12月24日', redacted: 20, checked: 6 },
    { date: '2026-12-25', label: '今天', redacted: 31, checked: 6 },
  ],
  flow_sources: [
    { id: 'Antigravity', label: 'Antigravity', hits: 88, checked: 24, hit_requests: 20 },
    { id: 'Codex', label: 'Codex', hits: 40, checked: 12, hit_requests: 9 },
  ],
  flow_targets: [
    { id: 'browser.screenshot', label: '浏览器截图', hits: 96, checked: 25, hit_requests: 21 },
    { id: 'browser.snapshot', label: '页面快照', hits: 32, checked: 11, hit_requests: 8 },
  ],
  flow_edges: [
    { source: 'Antigravity', target: 'browser.screenshot', hits: 64 },
  ],
  agent_cards: [
    { id: 'Antigravity', label: 'Antigravity', kind: 'agent', checked: 24, hit_requests: 20, total_hits: 88 },
  ],
  domain_cards: [
    { id: 'oa.corp.local', label: 'oa.corp.local', kind: 'domain', checked: 18, hit_requests: 16, total_hits: 72 },
  ],
  category_counts: { all: 128, custom: 90, secret: 8, pii: 26, selector: 4 },
  agents: ['Antigravity', 'Codex'],
  domains: ['oa.corp.local', 'erp.corp.local'],
  events: [
    {
      id: 'red_1',
      created_at: '2026-12-25T07:56:00Z',
      created_at_ms: Date.now() - 60_000,
      agent_id: 'local-agy',
      agent_name: 'Antigravity',
      session_key: 'local-agy::s1',
      channel: 'browser.screenshot',
      kind: 'screenshot',
      url: 'https://oa.corp.local/workflow/123',
      domain: 'oa.corp.local',
      title: 'OA 审批单',
      hit_count: 14,
      unique_values: 3,
      categories: { 公司数据: 12, 手机号: 2 },
      items: [
        {
          placeholder: '[REDACTED:CORP#1]',
          category: 'company',
          category_group: 'custom',
          category_label: '公司数据',
          rule_name: '公司全称',
          value_hash: 'abc123',
          value_preview: '星海***司',
          count: 12,
        },
      ],
    },
  ],
  value_groups: [
    {
      placeholder: '[REDACTED:CORP#1]',
      value_hash: 'abc123',
      value_preview: '星海***司',
      category: 'company',
      category_group: 'custom',
      category_label: '公司数据',
      rule_name: '公司全称',
      total_hits: 90,
      request_count: 18,
      domains: ['oa.corp.local'],
      last_seen_at: '2026-12-25T07:56:00Z',
    },
  ],
}

describe('BrowserRedactionPage (Magpie-style redaction stats & company wordbook)', () => {
  beforeEach(() => {
    vi.mocked(api.getBrowserRedactionConfig).mockResolvedValue(fixtureConfig)
    vi.mocked(api.getBrowserRedactionStats).mockResolvedValue(fixtureStats)
    vi.mocked(api.saveBrowserRedactionConfig).mockImplementation(async (cfg) => cfg)
    vi.mocked(api.testBrowserRedaction).mockResolvedValue({
      redacted_text: '客户：[REDACTED:CORP#1]，联系 [REDACTED:PHONE#1]',
      summary: {
        enabled: true,
        redacted: true,
        count: 2,
        unique_values: 2,
        notice: '本浏览器截图已由星序在本机完成敏感信息文字脱敏（共替换 2 处）',
        items: [],
      },
      preview_image: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('renders Magpie-style hero stats, flow graph, request/value views, and interactive preview tester', async () => {
    const { container } = render(
      <MantineProvider>
        <BrowserRedactionPage />
      </MantineProvider>,
    )

    expect(await screen.findByText('没让模型看到的')).toBeInTheDocument()
    expect(container.querySelector('.brd-big-num')?.textContent).toBe('128')
    expect(screen.getByText('星序在这台电脑上脱敏')).toBeInTheDocument()
    expect(screen.getByText('公司数据 ×12')).toBeInTheDocument()
    expect(screen.getByText('手机号 ×2')).toBeInTheDocument()

    // Switch to 按值 view -> renders aggregated placeholder without leaking raw text
    fireEvent.click(screen.getByRole('button', { name: '按值' }))
    expect(screen.getByText('[REDACTED:CORP#1]')).toBeInTheDocument()
    expect(screen.getByText('星海***司')).toBeInTheDocument()

    // Run live replacement preview test
    fireEvent.click(screen.getByRole('button', { name: '预览替换效果' }))
    await waitFor(() => {
      expect(api.testBrowserRedaction).toHaveBeenCalledTimes(1)
    })
    expect(await screen.findByAltText('浏览器截图文字标签脱敏效果预览')).toBeInTheDocument()
    expect(screen.getByText(/已由星序在本机完成敏感信息文字脱敏/)).toBeInTheDocument()
  })

  it('adds batch company terms to 你的词 and persists updated redaction config', async () => {
    render(
      <MantineProvider>
        <BrowserRedactionPage />
      </MantineProvider>,
    )

    await screen.findByText('没让模型看到的')
    fireEvent.click(screen.getByRole('tab', { name: /规则与词库/ }))
    expect(screen.getByText('公司数据与自定义词库（「你的词」）')).toBeInTheDocument()
    expect(screen.getByText('星海科技有限公司')).toBeInTheDocument()

    const textarea = screen.getByLabelText('批量输入公司敏感词')
    fireEvent.change(textarea, { target: { value: '内部代号-Apollo\n财务总账系统' } })
    fireEvent.click(screen.getByRole('button', { name: '添加到词库' }))

    await waitFor(() => {
      expect(api.saveBrowserRedactionConfig).toHaveBeenCalledTimes(1)
    })
    const savedArg = vi.mocked(api.saveBrowserRedactionConfig).mock.calls[0][0]
    expect(savedArg.custom_terms.map((t) => t.pattern)).toContain('内部代号-Apollo')
    expect(savedArg.custom_terms.map((t) => t.pattern)).toContain('财务总账系统')
  })
})
