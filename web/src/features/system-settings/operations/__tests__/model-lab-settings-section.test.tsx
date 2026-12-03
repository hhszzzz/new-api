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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  getModelLabAdminSettings,
  listModelLabAdminCases,
  updateModelLabAdminSettings,
} from '@/features/model-lab/api'
import type {
  ModelLabAdminSettingsData,
  ModelLabSetting,
} from '@/features/model-lab/types'

import { ModelLabSettingsSection } from '../model-lab-settings-section'

vi.mock('@/features/model-lab/api', () => ({
  createModelLabAdminCase: vi.fn(),
  deleteModelLabAdminCase: vi.fn(),
  deleteModelLabSelfTestHistory: vi.fn(),
  getModelLabAdminSettings: vi.fn(),
  getModelLabCases: vi.fn().mockResolvedValue([]),
  getModelLabSelfTestHistory: vi.fn().mockResolvedValue([]),
  getModelLabSelfTestHistoryDetail: vi.fn(),
  listModelLabAdminCases: vi.fn(),
  refreshModelLabLMFPBank: vi.fn(),
  streamModelLabSelfTest: vi.fn(),
  triggerModelLabInspect: vi.fn(),
  updateModelLabAdminCase: vi.fn(),
  updateModelLabAdminSettings: vi.fn(),
}))

vi.mock('@/features/playground/api', () => ({
  getUserGroups: vi.fn().mockResolvedValue([]),
  getUserModels: vi.fn().mockResolvedValue([]),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    i18n: { language: 'en', resolvedLanguage: 'en' },
    t: (key: string) => key,
  }),
}))

const settings: ModelLabSetting = {
  degradation_enabled: false,
  fingerprint_enabled: false,
  board_visibility: 'all_authenticated',
  board_allowed_groups: [],
  self_test_visibility: 'all_authenticated',
  self_test_allowed_groups: [],
  self_test_cooldown_seconds: 0,
  self_test_max_concurrent_per_user: 1,
  self_test_daily_limit_per_user: 0,
  schedule_enabled: false,
  schedule_interval_minutes: 60,
  inspection_targets: [],
  retention_days: 30,
  judge_model: '',
  judge_group: '',
  lmfp_samples: 3,
  lmfp_strict: false,
  lmfp_bank_urls: [],
  tokenizer_probe_enabled: false,
}

const settingsData: ModelLabAdminSettingsData = {
  settings,
  bank_status: {
    loaded: false,
    built_at: '',
    cache_path: '',
    cache_exists: false,
    cache_modified_at: 0,
    cache_size_bytes: 0,
    sources: [],
    last_loaded_at: 0,
  },
  active_task: null,
}

const clients: QueryClient[] = []

function renderSection() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  clients.push(client)

  return render(
    <QueryClientProvider client={client}>
      <ModelLabSettingsSection />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getModelLabAdminSettings).mockResolvedValue(
    structuredClone(settingsData)
  )
  vi.mocked(listModelLabAdminCases).mockResolvedValue([])
})

afterEach(() => {
  for (const client of clients.splice(0)) client.clear()
})

describe('ModelLabSettingsSection', () => {
  test('shows a retry action when settings fail before a draft is loaded', async () => {
    const user = userEvent.setup()
    vi.mocked(getModelLabAdminSettings)
      .mockRejectedValueOnce(new Error('settings unavailable'))
      .mockResolvedValueOnce(structuredClone(settingsData))

    renderSection()

    await screen.findByText('Failed to load Model Lab settings')
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(
      await screen.findByRole('switch', { name: 'Enable Degradation Test' })
    ).toBeInTheDocument()
    expect(getModelLabAdminSettings).toHaveBeenCalledTimes(2)
  })

  test('shows a retry action when degradation cases fail to load', async () => {
    const user = userEvent.setup()
    vi.mocked(listModelLabAdminCases)
      .mockRejectedValueOnce(new Error('cases unavailable'))
      .mockResolvedValueOnce([])

    renderSection()

    await screen.findByText('Failed to load degradation cases')
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(
      await screen.findByText('No degradation cases found')
    ).toBeInTheDocument()
    await waitFor(() => expect(listModelLabAdminCases).toHaveBeenCalledTimes(2))
  })

  test('keeps edits made while a settings save is in flight', async () => {
    const user = userEvent.setup()
    let resolveSave: ((data: ModelLabAdminSettingsData) => void) | undefined
    vi.mocked(updateModelLabAdminSettings).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSave = resolve
        })
    )

    renderSection()
    const degradationSwitch = await screen.findByRole('switch', {
      name: 'Enable Degradation Test',
    })
    const fingerprintSwitch = screen.getByRole('switch', {
      name: 'Enable Fingerprint Detection',
    })

    await user.click(degradationSwitch)
    await user.click(
      screen.getAllByRole('button', { name: 'Save Model Lab settings' })[0]
    )
    await waitFor(() =>
      expect(updateModelLabAdminSettings).toHaveBeenCalledOnce()
    )

    await user.click(fingerprintSwitch)
    await act(async () => {
      resolveSave?.({
        ...structuredClone(settingsData),
        settings: {
          ...settings,
          degradation_enabled: true,
        },
      })
    })

    expect(degradationSwitch).toBeChecked()
    expect(fingerprintSwitch).toBeChecked()
    await waitFor(() =>
      expect(
        screen.getAllByRole('button', { name: 'Save Model Lab settings' })[0]
      ).toBeEnabled()
    )
  })

  test('turns strict mode off when fingerprint samples drop below three', async () => {
    const user = userEvent.setup()
    renderSection()

    const samples = await screen.findByRole('combobox', {
      name: 'Default Fingerprint Samples (1-3)',
    })
    const strict = screen.getByRole('switch', {
      name: 'Fingerprint Strict Mode',
    })

    await user.click(samples)
    await user.click(screen.getAllByRole('option')[1])

    expect(strict).not.toBeChecked()
    expect(strict).toHaveAttribute('aria-disabled', 'true')
  })

  test('rejects fractional integer settings before sending them to the server', async () => {
    const user = userEvent.setup()
    vi.mocked(updateModelLabAdminSettings).mockResolvedValue(
      structuredClone(settingsData)
    )
    renderSection()

    const cooldown = await screen.findByRole('spinbutton', {
      name: 'Self-Test Cooldown (seconds)',
    })
    fireEvent.change(cooldown, { target: { value: '1.5' } })
    await user.click(
      screen.getAllByRole('button', { name: 'Save Model Lab settings' })[0]
    )

    expect(updateModelLabAdminSettings).not.toHaveBeenCalled()

    fireEvent.change(cooldown, { target: { value: '2' } })
    await user.click(
      screen.getAllByRole('button', { name: 'Save Model Lab settings' })[0]
    )

    await waitFor(() =>
      expect(updateModelLabAdminSettings).toHaveBeenCalledOnce()
    )
    expect(
      vi.mocked(updateModelLabAdminSettings).mock.calls[0]?.[0]
    ).toMatchObject({
      self_test_cooldown_seconds: 2,
    })
  })

  test('saves the protocol, reasoning effort, and target visibility settings', async () => {
    const user = userEvent.setup()
    renderSection()

    await screen.findByRole('button', { name: 'Add Target' })
    await user.click(screen.getByRole('button', { name: 'Add Target' }))

    await user.click(screen.getByRole('combobox', { name: 'Endpoint Type' }))
    await user.click(
      await screen.findByRole('option', { name: 'Claude Messages' })
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Reasoning Effort' }),
      'high'
    )
    await user.type(
      screen.getByLabelText('Target Visible Groups (comma-separated)'),
      'vip, standard'
    )
    await user.click(
      screen.getAllByRole('button', { name: 'Save Model Lab settings' })[0]
    )

    await waitFor(() =>
      expect(updateModelLabAdminSettings).toHaveBeenCalledOnce()
    )
    expect(
      vi.mocked(updateModelLabAdminSettings).mock.calls[0][0]
        .inspection_targets[0]
    ).toMatchObject({
      endpoint_type: 'anthropic',
      reasoning_effort: 'high',
      visible_groups: ['vip', 'standard'],
    })
  })
})
