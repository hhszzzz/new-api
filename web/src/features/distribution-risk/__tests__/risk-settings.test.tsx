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
  short_window_minutes: 10,
  ip_prefix_threshold: 6,
  concurrent_ip_prefix_threshold: 4,
  client_family_threshold: 5,
  model_diversity_threshold: 12,
  rpm_threshold: 300,
  concurrency_threshold: 40,
  active_hours_threshold: 18,
  baseline_min_days: 5,
  baseline_min_requests: 100,
  baseline_multiplier: 5,
  alert_score: 50,
  rate_limit_score: 70,
  hold_score: 90,
  rate_limit_rpm: 120,
  rate_limit_concurrency: 20,
  rate_limit_ttl_minutes: 30,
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

  expect(await screen.findByRole('combobox', { name: 'Running mode' })).toHaveTextContent('Disabled')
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
  await user.click(screen.getByRole('button', { name: 'Advanced parameters and graduated actions' }))
  const input = screen.getByRole('spinbutton', { name: 'Short window (minutes)' })
  await user.click(screen.getByRole('combobox', { name: 'Preset' }))
  await user.click(screen.getByRole('option', { name: 'Relaxed' }))
  expect(screen.getByRole('spinbutton', { name: 'Distinct IP prefixes' })).toHaveValue(12)

  fireEvent.change(input, { target: { value: '0' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(saveButton).toBeDisabled()
  expect(onSave).not.toHaveBeenCalled()

  fireEvent.change(input, { target: { value: '5' } })
  expect(input).toHaveAttribute('aria-invalid', 'false')
  expect(saveButton).toBeEnabled()
  await user.click(screen.getByRole('combobox', { name: 'Running mode' }))
  await user.click(screen.getByRole('option', { name: 'Enforce' }))
  await user.click(screen.getByRole('button', { name: 'Save settings' }))
  expect(onSave).toHaveBeenCalledWith(expect.objectContaining({
    enabled: true,
    mode: 'enforce',
    preset: 'custom',
    short_window_minutes: 5,
    ip_prefix_threshold: 12,
    cascade_user_tokens: false,
  }))
})
