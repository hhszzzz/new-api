import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { getDistributionRiskConfig } from '../api'
import { DistributionRiskSettings } from '../components/distribution-risk-settings'
import { DistributionRiskSettingsSection } from '../settings-section'
import type { DistributionRiskConfig } from '../types'

vi.mock('../api', () => ({
  getDistributionRiskConfig: vi.fn(),
  updateDistributionRiskConfig: vi.fn(),
  listDistributionRiskExemptions: vi.fn().mockResolvedValue([]),
  createDistributionRiskExemption: vi.fn(),
  deleteDistributionRiskExemption: vi.fn(),
}))

vi.mock('../components/distribution-risk-navigation', () => ({
  DistributionRiskNavigation: () => null,
}))

const config: DistributionRiskConfig = {
  enabled: false,
  mode: 'disabled',
  preset: 'standard',
  short_window_minutes: 5,
  ip_prefix_threshold: 4,
  concurrent_ip_prefix_threshold: 3,
  client_family_threshold: 3,
  model_diversity_threshold: 4,
  rpm_threshold: 60,
  concurrency_threshold: 15,
  active_hours_threshold: 20,
  baseline_min_days: 3,
  baseline_min_requests: 100,
  baseline_multiplier: 3,
  alert_score: 60,
  rate_limit_score: 75,
  hold_score: 90,
  rate_limit_rpm: 10,
  rate_limit_concurrency: 2,
  rate_limit_ttl_minutes: 15,
  cascade_user_tokens: false,
}

const clients: QueryClient[] = []

afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  vi.clearAllMocks()
})

function renderSettingsPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <DistributionRiskSettingsSection />
    </QueryClientProvider>
  )
}

test('shows the shared loading state until risk settings load', async () => {
  vi.mocked(getDistributionRiskConfig).mockReturnValue(
    new Promise<DistributionRiskConfig>(() => {})
  )
  renderSettingsPage()

  expect(await screen.findByText('Loading...')).toBeVisible()
})

test('shows a retryable error when risk settings fail to load', async () => {
  const user = userEvent.setup()
  vi.mocked(getDistributionRiskConfig)
    .mockRejectedValueOnce(new Error('Temporary failure'))
    .mockResolvedValueOnce(config)
  renderSettingsPage()

  expect(await screen.findByText('Temporary failure')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Retry' }))

  expect(
    await screen.findByRole('combobox', { name: 'Running mode' })
  ).toHaveTextContent('Disabled')
})

test('risk mode and preset thresholds save the v2 config contract', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn()
  render(
    <DistributionRiskSettings
      config={config}
      isSaving={false}
      onSave={onSave}
    />
  )

  const saveButton = screen.getByRole('button', { name: 'Save settings' })
  await user.click(
    screen.getByRole('button', {
      name: 'Advanced parameters and graduated actions',
    })
  )
  const input = screen.getByRole('spinbutton', {
    name: 'Short window (minutes)',
  })
  const expectedRanges = [
    ['Short window (minutes)', 1, 60],
    ['Distinct IP prefixes', 2, 1000],
    ['Concurrent IP prefixes', 2, 1000],
    ['Client families', 2, 100],
    ['Model diversity', 2, 100],
    ['Requests per minute', 10, 100000],
    ['Concurrency', 2, 10000],
    ['Active hours', 8, 24],
    ['Minimum baseline days', 1, 30],
    ['Minimum baseline requests', 20, 1000000],
    ['Baseline multiplier', 2, 20],
    ['Alert score', 1, 98],
    ['Soft rate-limit score', 2, 99],
    ['Hold score', 3, 100],
    ['Soft rate-limit RPM', 1, 1000],
    ['Soft rate-limit concurrency', 1, 100],
    ['Soft rate-limit duration (minutes)', 1, 1440],
  ] as const
  for (const [label, min, max] of expectedRanges) {
    const field = screen.getByRole('spinbutton', { name: label })
    expect(field).toHaveAttribute('min', String(min))
    expect(field).toHaveAttribute('max', String(max))
    expect(field).toHaveAttribute('step', '1')
  }
  const presetFieldLabels = {
    short_window_minutes: 'Short window (minutes)',
    ip_prefix_threshold: 'Distinct IP prefixes',
    concurrent_ip_prefix_threshold: 'Concurrent IP prefixes',
    client_family_threshold: 'Client families',
    model_diversity_threshold: 'Model diversity',
    rpm_threshold: 'Requests per minute',
    concurrency_threshold: 'Concurrency',
    active_hours_threshold: 'Active hours',
    baseline_min_days: 'Minimum baseline days',
    baseline_min_requests: 'Minimum baseline requests',
    baseline_multiplier: 'Baseline multiplier',
    alert_score: 'Alert score',
    rate_limit_score: 'Soft rate-limit score',
    hold_score: 'Hold score',
    rate_limit_rpm: 'Soft rate-limit RPM',
    rate_limit_concurrency: 'Soft rate-limit concurrency',
    rate_limit_ttl_minutes: 'Soft rate-limit duration (minutes)',
  } as const
  const expectedPresets = {
    Relaxed: {
      short_window_minutes: 5,
      ip_prefix_threshold: 8,
      concurrent_ip_prefix_threshold: 5,
      client_family_threshold: 5,
      model_diversity_threshold: 6,
      rpm_threshold: 120,
      concurrency_threshold: 30,
      active_hours_threshold: 22,
      baseline_min_days: 3,
      baseline_min_requests: 100,
      baseline_multiplier: 4,
      alert_score: 60,
      rate_limit_score: 75,
      hold_score: 90,
      rate_limit_rpm: 10,
      rate_limit_concurrency: 2,
      rate_limit_ttl_minutes: 15,
    },
    Standard: {
      short_window_minutes: 5,
      ip_prefix_threshold: 4,
      concurrent_ip_prefix_threshold: 3,
      client_family_threshold: 3,
      model_diversity_threshold: 4,
      rpm_threshold: 60,
      concurrency_threshold: 15,
      active_hours_threshold: 20,
      baseline_min_days: 3,
      baseline_min_requests: 100,
      baseline_multiplier: 3,
      alert_score: 60,
      rate_limit_score: 75,
      hold_score: 90,
      rate_limit_rpm: 10,
      rate_limit_concurrency: 2,
      rate_limit_ttl_minutes: 15,
    },
    Strict: {
      short_window_minutes: 5,
      ip_prefix_threshold: 3,
      concurrent_ip_prefix_threshold: 2,
      client_family_threshold: 2,
      model_diversity_threshold: 3,
      rpm_threshold: 30,
      concurrency_threshold: 8,
      active_hours_threshold: 18,
      baseline_min_days: 3,
      baseline_min_requests: 100,
      baseline_multiplier: 2,
      alert_score: 60,
      rate_limit_score: 75,
      hold_score: 90,
      rate_limit_rpm: 10,
      rate_limit_concurrency: 2,
      rate_limit_ttl_minutes: 15,
    },
  } as const
  for (const [preset, expectedValues] of Object.entries(expectedPresets)) {
    await user.click(screen.getByRole('combobox', { name: 'Preset' }))
    await user.click(screen.getByRole('option', { name: preset }))
    for (const [key, value] of Object.entries(expectedValues)) {
      const fieldLabel =
        presetFieldLabels[key as keyof typeof presetFieldLabels]
      expect(screen.getByRole('spinbutton', { name: fieldLabel })).toHaveValue(
        value
      )
    }
  }
  await user.click(screen.getByRole('combobox', { name: 'Preset' }))
  await user.click(screen.getByRole('option', { name: 'Relaxed' }))
  expect(input).toHaveValue(5)
  expect(
    screen.getByRole('spinbutton', { name: 'Distinct IP prefixes' })
  ).toHaveValue(8)
  expect(
    screen.getByRole('spinbutton', { name: 'Soft rate-limit RPM' })
  ).toHaveValue(10)

  fireEvent.change(input, { target: { value: '0' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(saveButton).toBeDisabled()
  expect(onSave).not.toHaveBeenCalled()

  fireEvent.change(input, { target: { value: '5.5' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(saveButton).toBeDisabled()

  fireEvent.change(input, { target: { value: '5' } })
  expect(input).toHaveAttribute('aria-invalid', 'false')
  expect(saveButton).toBeEnabled()
  const baselineMultiplier = screen.getByRole('spinbutton', {
    name: 'Baseline multiplier',
  })
  fireEvent.change(baselineMultiplier, { target: { value: '4.5' } })
  expect(baselineMultiplier).toHaveAttribute('aria-invalid', 'true')
  fireEvent.change(baselineMultiplier, { target: { value: '4' } })
  const holdScore = screen.getByRole('spinbutton', { name: 'Hold score' })
  fireEvent.change(holdScore, { target: { value: '70' } })
  expect(
    screen.getByText(
      'Score thresholds must satisfy alert < rate limit < hold, with values from 1 to 100.'
    )
  ).toBeVisible()
  expect(saveButton).toBeDisabled()
  fireEvent.change(holdScore, { target: { value: '90' } })
  expect(saveButton).toBeEnabled()
  await user.click(screen.getByRole('combobox', { name: 'Running mode' }))
  await user.click(screen.getByRole('option', { name: 'Enforce' }))
  await user.click(screen.getByRole('button', { name: 'Save settings' }))
  expect(onSave).toHaveBeenCalledWith(
    expect.objectContaining({
      enabled: true,
      mode: 'enforce',
      preset: 'custom',
      short_window_minutes: 5,
      ip_prefix_threshold: 8,
      cascade_user_tokens: false,
    })
  )
})
