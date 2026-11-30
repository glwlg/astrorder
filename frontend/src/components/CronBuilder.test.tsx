import { useState } from 'react'
import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { CronBuilder } from './CronBuilder'

function ControlledCronBuilder({
  initialExpr = '40 9 * * 1-5',
  initialTz = 'Asia/Shanghai',
  referenceDate = new Date('2026-11-30T01:00:00Z'), // Mon 09:00 CST
}: {
  initialExpr?: string
  initialTz?: string
  referenceDate?: Date
}) {
  const [expr, setExpr] = useState(initialExpr)
  const [tz, setTz] = useState(initialTz)
  return (
    <MantineProvider>
      <CronBuilder
        value={expr}
        onChange={setExpr}
        timezone={tz}
        onTimezoneChange={setTz}
        showTimezoneSelect
        referenceDate={referenceDate}
      />
    </MantineProvider>
  )
}

describe('CronBuilder', () => {
  afterEach(() => {
    cleanup()
  })

  it('displays Chinese natural-language explanation and next 5 trigger previews', () => {
    render(<ControlledCronBuilder initialExpr="40 9 * * 1-5" />)

    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每个工作日 09:40')
    expect(screen.getByText('未来 5 次触发时间（Asia/Shanghai）')).toBeInTheDocument()

    const list = screen.getByTestId('cron-next-runs')
    const items = list.querySelectorAll('li')
    expect(items).toHaveLength(5)
    expect(items[0]).toHaveTextContent('2026-11-30 09:40 (周一)')
    expect(items[4]).toHaveTextContent('2026-12-04 09:40 (周五)')
  })

  it('applies quick presets and syncs interactive field editors with raw expression', () => {
    render(<ControlledCronBuilder initialExpr="40 9 * * 1-5" />)

    // Click preset: 每日盘后 17:00
    fireEvent.click(screen.getByRole('button', { name: '每日盘后 17:00' }))
    expect(screen.getByLabelText('Cron 表达式')).toHaveValue('0 17 * * *')
    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每天 17:00')

    // Click preset: 每 30 分钟
    fireEvent.click(screen.getByRole('button', { name: '每 30 分钟' }))
    expect(screen.getByLabelText('Cron 表达式')).toHaveValue('*/30 * * * *')
    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每 30 分钟一次')

    // Edit time picker directly -> syncs minute & hour fields
    fireEvent.change(screen.getByLabelText('Cron 触发时刻'), { target: { value: '14:25' } })
    expect(screen.getByLabelText('Cron 表达式')).toHaveValue('25 14 * * *')

    // Toggle specific weekdays -> Monday & Wednesday
    fireEvent.click(screen.getByRole('button', { name: '星期一' }))
    fireEvent.click(screen.getByRole('button', { name: '星期三' }))
    expect(screen.getByLabelText('Cron 表达式')).toHaveValue('25 14 * * 1,3')
    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每周一、周三 14:25')

    // Edit individual field box (day of month)
    fireEvent.change(screen.getByLabelText('日 (1-31)'), { target: { value: '15' } })
    expect(screen.getByLabelText('Cron 表达式')).toHaveValue('25 14 15 * 1,3')
  })

  it('supports manual raw expression editing, macros, timezone switch, and validation errors', () => {
    render(<ControlledCronBuilder initialExpr="0 9 * * *" />)

    const rawInput = screen.getByLabelText('Cron 表达式')

    // Enter macro @monthly
    fireEvent.change(rawInput, { target: { value: '@monthly' } })
    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每月 1 日 00:00')
    expect(screen.getByText('0 0 1 * *')).toBeInTheDocument()

    // Switch timezone to UTC
    fireEvent.change(screen.getByLabelText('时区'), { target: { value: 'UTC' } })
    expect(screen.getByText('未来 5 次触发时间（UTC）')).toBeInTheDocument()
    expect(screen.getByTestId('cron-next-runs').querySelectorAll('li')[0]).toHaveTextContent(
      '2026-12-01 00:00 (周二)',
    )

    // Invalid cron expression displays clear error alert
    fireEvent.change(rawInput, { target: { value: '75 9 * * *' } })
    expect(screen.getByRole('alert')).toHaveTextContent('分钟')
    expect(screen.queryByTestId('cron-next-runs')).not.toBeInTheDocument()
  })
})
