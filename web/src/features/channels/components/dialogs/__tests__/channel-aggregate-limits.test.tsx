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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { ChannelAggregatesDialog } from '../channel-aggregates-dialog'

const {
  getChannelAggregatesMock,
  getChannelAggregateChannelsMock,
  updateChannelAggregateMock,
} = vi.hoisted(() => ({
  getChannelAggregatesMock: vi.fn(),
  getChannelAggregateChannelsMock: vi.fn(),
  updateChannelAggregateMock: vi.fn(),
}))

vi.mock('../../../api', () => ({
  createChannelAggregate: vi.fn(),
  deleteChannelAggregate: vi.fn(),
  detachChannelsFromAggregates: vi.fn(),
  getChannelAggregateChannels: getChannelAggregateChannelsMock,
  getChannelAggregates: getChannelAggregatesMock,
  updateChannelAggregate: updateChannelAggregateMock,
}))

vi.mock('@tanstack/react-router', () => ({
  getRouteApi: () => ({ useNavigate: () => vi.fn() }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

vi.mock('@/components/client-multi-select', () => ({
  ClientMultiSelect: () => null,
}))
vi.mock('@/components/confirm-dialog', () => ({ ConfirmDialog: () => null }))
vi.mock('@/components/json-code-editor', () => ({ JsonCodeEditor: () => null }))
vi.mock('@/components/status-badge', () => ({
  StatusBadge: (props: { label: string }) => <span>{props.label}</span>,
}))
vi.mock('@/lib/admin-permissions', () => ({
  ADMIN_PERMISSION_ACTIONS: { SENSITIVE_WRITE: 'sensitive_write' },
  ADMIN_PERMISSION_RESOURCES: { CHANNEL: 'channel' },
  hasPermission: () => true,
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (selector: (state: { auth: { user: object } }) => unknown) =>
    selector({ auth: { user: {} } }),
}))
vi.mock('../../channels-provider', () => ({
  useChannels: () => ({
    currentAggregateId: null,
    setCurrentAggregateId: vi.fn(),
    setPrefillAggregateId: vi.fn(),
    setOpen: vi.fn(),
  }),
}))

function renderDialog() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })

  render(
    <QueryClientProvider client={queryClient}>
      <ChannelAggregatesDialog open onOpenChange={vi.fn()} />
    </QueryClientProvider>
  )
}

describe('channel aggregate rate limits editor', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getChannelAggregatesMock.mockResolvedValue({
      success: true,
      data: [
        {
          id: 7,
          name: 'Shared account',
          base_url: '',
          remark: '',
          balance_mode: 'sum',
          rpm_limit: 18,
          concurrency_limit: 5,
          user_rate_limits: [{ user_id: 42, rpm_limit: 4, priority: 1 }],
          proxy: '',
          client_policy: '',
          header_override: '',
          created_at: 1,
          updated_at: 1,
          child_count: 2,
          active_count: 2,
          auto_disabled_count: 0,
          manual_disabled_count: 0,
        },
      ],
    })
    getChannelAggregateChannelsMock.mockResolvedValue({
      success: true,
      data: [],
    })
    updateChannelAggregateMock.mockResolvedValue({ success: true })
  })

  test('shows saved limits and sends null when an aggregate limit is cleared', async () => {
    const user = userEvent.setup()
    renderDialog()

    await user.click(await screen.findByText('Shared account'))
    await user.click(screen.getByRole('tab', { name: 'Rate Limits' }))

    const rpmInput = screen.getByRole('spinbutton', {
      name: 'Aggregate RPM limit',
    })
    const concurrencyInput = screen.getByRole('spinbutton', {
      name: 'Aggregate concurrency limit',
    })
    expect(rpmInput).toHaveValue(18)
    expect(concurrencyInput).toHaveValue(5)

    await user.clear(rpmInput)
    expect(rpmInput).toHaveAttribute('placeholder', 'Unlimited')
    await user.click(screen.getByRole('button', { name: 'Save aggregate' }))

    await waitFor(() => {
      expect(updateChannelAggregateMock).toHaveBeenCalledWith(7, {
        name: 'Shared account',
        base_url: '',
        remark: '',
        balance_mode: 'sum',
        rpm_limit: null,
        concurrency_limit: 5,
        user_rate_limits: [{ user_id: 42, rpm_limit: 4, priority: 1 }],
        proxy: '',
        client_policy: '',
        header_override: '',
      })
    })
  })

  test('shows the independent aggregate total copy and round-trips per-user limits', async () => {
    const user = userEvent.setup()
    renderDialog()

    await user.click(await screen.findByText('Shared account'))
    await user.click(screen.getByRole('tab', { name: 'Rate Limits' }))

    expect(
      screen.getByText(
        'The aggregate limit is the group total and is set independently of child channels. A child can also set its own limit, which applies on top of this total; leave blank for no aggregate total.'
      )
    ).toBeInTheDocument()
    expect(screen.getByDisplayValue('4')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Save aggregate' }))

    await waitFor(() => {
      expect(updateChannelAggregateMock).toHaveBeenCalledWith(
        7,
        expect.objectContaining({
          rpm_limit: 18,
          concurrency_limit: 5,
          user_rate_limits: [{ user_id: 42, rpm_limit: 4, priority: 1 }],
        })
      )
    })
  })

  test('rejects fractional aggregate limits before saving', async () => {
    const user = userEvent.setup()
    renderDialog()

    await user.click(await screen.findByText('Shared account'))
    await user.click(screen.getByRole('tab', { name: 'Rate Limits' }))
    const rpmInput = screen.getByRole('spinbutton', {
      name: 'Aggregate RPM limit',
    })
    await user.clear(rpmInput)
    await user.type(rpmInput, '1.5')
    await user.click(screen.getByRole('button', { name: 'Save aggregate' }))

    expect(updateChannelAggregateMock).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalledWith(
      'Rate limits must be whole numbers between 1 and 2147483647'
    )
  })
})
