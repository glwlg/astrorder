import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type McpGatewayService, type McpGatewayStateResponse } from '../../api/client'
import { MCPGatewayPanel } from './MCPGatewayPanel'

function makeFixtureState(): McpGatewayStateResponse {
  const srv: McpGatewayService = {
    id: 'mcpgw_stitch_1',
    slug: 'stitch',
    display_name: 'Google Stitch',
    description: 'UI 生成 MCP',
    upstream_url: 'https://stitch.googleapis.com/mcp',
    enabled: true,
    require_auth: true,
    auto_failover: true,
    static_headers: {},
    active_account_id: 'acc_a',
    accounts: [
      {
        id: 'acc_a',
        name: '主账号',
        enabled: true,
        header_keys: ['X-Goog-Api-Key'],
        masked_headers: { 'X-Goog-Api-Key': 'AQ.A••••9f2c' },
        query_param_keys: [],
        masked_query_params: {},
        masked_preview: 'X-Goog-Api-Key: AQ.A••••9f2c',
        call_count: 12,
        error_count: 0,
        last_status: 200,
        created_at: '2026-12-15T08:00:00Z',
        updated_at: '2026-12-15T08:00:00Z',
      },
      {
        id: 'acc_b',
        name: '备用账号',
        enabled: true,
        header_keys: ['X-Goog-Api-Key'],
        masked_headers: { 'X-Goog-Api-Key': 'AQ.B••••3d1e' },
        query_param_keys: [],
        masked_query_params: {},
        masked_preview: 'X-Goog-Api-Key: AQ.B••••3d1e',
        call_count: 0,
        error_count: 0,
        created_at: '2026-12-15T08:00:00Z',
        updated_at: '2026-12-15T08:00:00Z',
      },
    ],
    gateway_token_masked: 'ao_m••••7e2f',
    total_calls: 12,
    total_errors: 0,
    last_status: 200,
    last_latency_ms: 185,
    created_at: '2026-12-15T08:00:00Z',
    updated_at: '2026-12-15T08:00:00Z',
  }
  return {
    settings: { custom_base_url: '' },
    network: {
      listen_addr: '0.0.0.0:30001',
      port: '30001',
      local_base_url: 'http://127.0.0.1:30001',
      lan_base_url: 'http://192.168.1.50:30001',
      effective_lan_base_url: 'http://192.168.1.50:30001',
      lan_accessible: true,
      lan_ips: ['192.168.1.50'],
    },
    services: [srv],
    logs: [
      {
        id: 'log_1',
        timestamp: '2026-12-15T08:50:00Z',
        service_id: 'mcpgw_stitch_1',
        service_slug: 'stitch',
        account_id: 'acc_a',
        account_name: '主账号',
        method: 'POST',
        rpc_method: 'tools/call:generate_screen_from_text',
        client_hint: '192.168.1.88',
        status_code: 200,
        latency_ms: 185,
      },
    ],
  }
}

describe('MCPGatewayPanel', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    cleanup()
  })

  it('renders managed services, hot-switches active account, probes connectivity, and dispatches to agents', async () => {
    const state = makeFixtureState()
    vi.spyOn(api, 'getMcpGatewayState').mockResolvedValue(state)
    const switchSpy = vi.spyOn(api, 'switchMcpGatewayAccount').mockResolvedValue({
      ...state.services[0],
      active_account_id: 'acc_b',
    })
    const probeSpy = vi.spyOn(api, 'probeMcpGatewayService').mockResolvedValue({
      ok: true,
      account_id: 'acc_a',
      account_name: '主账号',
      status_code: 200,
      latency_ms: 142,
      tools_count: 18,
      tools: ['create_project', 'generate_screen_from_text'],
      message: '连通正常 · 发现 18 个工具',
    })
    const dispatchSpy = vi.spyOn(api, 'dispatchMcpGatewayService').mockResolvedValue({
      ok: true,
      service_id: 'mcpgw_stitch_1',
      server_name: 'stitch',
      total_targets: 1,
      success_count: 1,
      reports: [
        {
          target_id: 'local',
          target_name: '本机',
          agent: 'antigravity',
          gateway_url: 'http://127.0.0.1:30001/mcp/stitch',
          ok: true,
          message: '已下发网关配置并校验通过',
        },
      ],
    })

    render(
      <MantineProvider>
        <MCPGatewayPanel
          targets={[
            { id: 'local', name: '本机' },
            { id: 'ssh:dev', name: 'Dev-Linux' },
          ]}
          currentTargetId="local"
          currentTargetName="本机"
          currentTargetMcps={[
            {
              target_id: 'local',
              target_name: '本机',
              agent: 'antigravity',
              name: 'stitch',
              transport: 'sse/http',
              url: 'https://stitch.googleapis.com/mcp',
              enabled: true,
            },
          ]}
        />
      </MantineProvider>,
    )

    expect(await screen.findByText('Google Stitch')).toBeInTheDocument()
    expect(screen.getByText('X-Goog-Api-Key: AQ.A••••9f2c')).toBeInTheDocument()
    expect(screen.getByText('当前生效')).toBeInTheDocument()

    // One-click hot-switch to backup account
    fireEvent.click(screen.getByRole('button', { name: '切换' }))
    await waitFor(() => {
      expect(switchSpy).toHaveBeenCalledWith('mcpgw_stitch_1', 'acc_b')
    })

    // Probe account connectivity
    const probeButtons = screen.getAllByRole('button', { name: '测试' })
    fireEvent.click(probeButtons[0])
    await waitFor(() => {
      expect(probeSpy).toHaveBeenCalledWith('mcpgw_stitch_1', 'acc_a')
    })
    expect(await screen.findByText(/连通正常 · 发现 18 个工具/)).toBeInTheDocument()

    // Open dispatch modal and dispatch to local Antigravity
    fireEvent.click(screen.getByRole('button', { name: '一键下发到 Agent' }))
    const sendBtn = await screen.findByRole('button', { name: '立即下发' })
    fireEvent.click(sendBtn)
    await waitFor(() => {
      expect(dispatchSpy).toHaveBeenCalledWith('mcpgw_stitch_1', {
        server_name: 'stitch',
        targets: [{ target_id: 'local', agent: 'antigravity' }],
      })
    })
    expect(await screen.findByText('http://127.0.0.1:30001/mcp/stitch')).toBeInTheDocument()
  })
})
