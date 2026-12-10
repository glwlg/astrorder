import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api, type SystemOneConfig } from '../../api/client'
import { SystemOneSettingsCard } from './JevSettingsCard'

vi.mock('@mantine/notifications', () => ({ notifications: { show: vi.fn() } }))
const official: SystemOneConfig = {
  mode: 'official', model: '', custom_url: '', custom_model: '',
  default_url: 'https://api.typesafe.ai/v1/systemone', default_model: 'jev-latest',
  configured: true, masked_key: 'official…key',
  gateway_type: 'magpie', gateway_url: 'https://gateway.test/v1', gateway_configured: true,
}
beforeEach(() => {
  vi.spyOn(api, 'getSystemOneConfig').mockResolvedValue(official)
  vi.spyOn(api, 'getSystemOneModels').mockResolvedValue({ items: [{ id: 'typesafe/jev-preview', label: 'jev-preview · TypeSafe Jev' }], gateway_type: 'magpie', gateway_url: 'https://gateway.test/v1' })
  vi.spyOn(api, 'updateSystemOneConfig').mockImplementation(async patch => ({
    ...official,
    ...patch,
    custom_url: patch.custom_url !== undefined ? patch.custom_url : official.custom_url,
    custom_model: patch.custom_model !== undefined ? patch.custom_model : official.custom_model,
    masked_key: patch.api_key === null ? '' : official.masked_key,
  }))
  vi.spyOn(api, 'testSystemOneConnection').mockResolvedValue({ ok: true, details: { component: 'MetricGrid', confidence: 0.9 } })
})
afterEach(() => { cleanup(); vi.restoreAllMocks() })
const mount = () => render(<MantineProvider><SystemOneSettingsCard /></MantineProvider>)
async function chooseGateway() {
  await waitFor(() => expect(screen.getByLabelText('通过 LLM 网关')).not.toBeDisabled())
  fireEvent.click(screen.getByLabelText('通过 LLM 网关'))
  await waitFor(() => expect(api.getSystemOneModels).toHaveBeenCalled())
  const select = screen.getByRole('combobox', { name: '决策模型' })
  await waitFor(() => expect(select).not.toBeDisabled())
  await userEvent.click(select)
  fireEvent.click(await screen.findByText('jev-preview · TypeSafe Jev · typesafe/jev-preview'))
}

it('keeps official configuration and saves a gateway mode with only the selected model', async () => {
  mount()
  await screen.findByText('official…key')
  expect(screen.getByLabelText('决策模型接口 URL')).toHaveValue('https://api.typesafe.ai/v1/systemone')
  expect(screen.getByLabelText('模型名称')).toHaveValue('jev-latest')
  expect(api.getSystemOneModels).not.toHaveBeenCalled()
  await chooseGateway()
  expect(screen.queryByLabelText('决策模型 API Key')).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
  await waitFor(() => expect(api.updateSystemOneConfig).toHaveBeenCalledWith({ mode: 'gateway', model: 'typesafe/jev-preview' }))
})

it('tests the unsaved mode and switches back without replacing the official key', async () => {
  mount()
  await chooseGateway()
  fireEvent.click(screen.getByRole('button', { name: '测试连通性' }))
  await waitFor(() => expect(api.testSystemOneConnection).toHaveBeenCalledWith({ mode: 'gateway', model: 'typesafe/jev-preview' }))
  expect(api.updateSystemOneConfig).not.toHaveBeenCalled()
  await waitFor(() => expect(screen.getByLabelText('独立决策模型')).not.toBeDisabled())
  fireEvent.click(screen.getByLabelText('独立决策模型'))
  fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
  await waitFor(() => expect(api.updateSystemOneConfig).toHaveBeenCalledWith({ mode: 'official' }))
})

it('restores a saved gateway model and clears the official key only on explicit request', async () => {
  vi.mocked(api.getSystemOneConfig).mockResolvedValue({ ...official, mode: 'gateway', model: 'typesafe/jev-preview' })
  mount()
  await waitFor(() => expect(screen.getByRole('combobox', { name: '决策模型' })).toHaveValue('jev-preview · TypeSafe Jev · typesafe/jev-preview'))
  expect(screen.queryByRole('button', { name: '清除独立 Key' })).not.toBeInTheDocument()
  fireEvent.click(screen.getByLabelText('独立决策模型'))
  fireEvent.click(screen.getByRole('button', { name: '清除独立 Key' }))
  await waitFor(() => expect(api.updateSystemOneConfig).toHaveBeenCalledWith({ mode: 'official', api_key: null }))
})

it('shows catalog failures and does not offer unrelated chat models or silently use official mode', async () => {
  vi.mocked(api.getSystemOneModels).mockRejectedValue(new Error('网关密钥无效'))
  mount()
  await waitFor(() => expect(screen.getByLabelText('通过 LLM 网关')).not.toBeDisabled())
  fireEvent.click(screen.getByLabelText('通过 LLM 网关'))
  await screen.findByText('网关密钥无效')
  expect(screen.getByRole('button', { name: '保存配置' })).toBeDisabled()
  expect(screen.getByRole('button', { name: '测试连通性' })).toBeDisabled()
  expect(api.testSystemOneConnection).not.toHaveBeenCalled()
})

it('allows configuring custom standalone URL, custom model, private no-auth endpoint, and resetting to default', async () => {
  vi.mocked(api.getSystemOneConfig).mockResolvedValue({ ...official, configured: false, masked_key: '' })
  mount()
  const urlInput = await screen.findByLabelText('决策模型接口 URL')
  const modelInput = screen.getByLabelText('模型名称')

  // Public default URL without key keeps save disabled; switching to local private URL enables no-auth save/test.
  expect(screen.getByRole('button', { name: '保存配置' })).toBeDisabled()
  fireEvent.change(urlInput, { target: { value: 'http://127.0.0.1:9000/v1/systemone' } })
  fireEvent.change(modelInput, { target: { value: 'self-hosted/decider' } })
  expect(screen.getByRole('button', { name: '保存配置' })).not.toBeDisabled()

  fireEvent.click(screen.getByRole('button', { name: '测试连通性' }))
  await waitFor(() =>
    expect(api.testSystemOneConnection).toHaveBeenCalledWith({
      mode: 'official',
      custom_url: 'http://127.0.0.1:9000/v1/systemone',
      custom_model: 'self-hosted/decider',
    }),
  )

  fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
  await waitFor(() =>
    expect(api.updateSystemOneConfig).toHaveBeenCalledWith({
      mode: 'official',
      custom_url: 'http://127.0.0.1:9000/v1/systemone',
      custom_model: 'self-hosted/decider',
    }),
  )

  // Resetting restores default official URL and model.
  fireEvent.click(screen.getByRole('button', { name: '恢复官方默认' }))
  expect(urlInput).toHaveValue('https://api.typesafe.ai/v1/systemone')
  expect(modelInput).toHaveValue('jev-latest')
})
