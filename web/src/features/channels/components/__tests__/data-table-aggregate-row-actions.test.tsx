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
import type { Row } from '@tanstack/react-table'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'

import type { ChannelAggregateRow } from '../../lib'
import { ChannelsProvider } from '../channels-provider'
import { DataTableAggregateRowActions } from '../data-table-aggregate-row-actions'

const {
  handleBatchEnableMock,
  handleBatchDisableMock,
  handleTestAggregateChannelsMock,
  handleUpdateAggregateBalanceMock,
  handleDetachAggregateChannelsMock,
  handleDeleteChannelAggregateMock,
} = vi.hoisted(() => ({
  handleBatchEnableMock: vi.fn(),
  handleBatchDisableMock: vi.fn(),
  handleTestAggregateChannelsMock: vi.fn(),
  handleUpdateAggregateBalanceMock: vi.fn(),
  handleDetachAggregateChannelsMock: vi.fn(),
  handleDeleteChannelAggregateMock: vi.fn(),
}))

vi.mock('../../lib', async () => {
  const actual = await vi.importActual<typeof import('../../lib')>('../../lib')
  return {
    ...actual,
    handleBatchEnable: handleBatchEnableMock,
    handleBatchDisable: handleBatchDisableMock,
    handleTestAggregateChannels: handleTestAggregateChannelsMock,
    handleUpdateAggregateBalance: handleUpdateAggregateBalanceMock,
    handleDetachAggregateChannels: handleDetachAggregateChannelsMock,
    handleDeleteChannelAggregate: handleDeleteChannelAggregateMock,
  }
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string | number>) =>
      Object.entries(values ?? {}).reduce(
        (result, [name, value]) => result.replace(`{{${name}}}`, String(value)),
        key
      ),
  }),
}))

function buildAggregateRow(): ChannelAggregateRow {
  return {
    id: -12,
    key: 'aggregate:12',
    name: 'Shared OpenAI',
    type: 0,
    status: 1,
    group: 'default',
    models: 'gpt-4o',
    tag: null,
    used_quota: 0,
    balance: 10,
    response_time: 100,
    priority: 10,
    weight: 5,
    test_time: 0,
    created_time: 0,
    balance_updated_time: 0,
    base_url: '',
    other: '',
    other_info: '',
    remark: '',
    inherit_aggregate_base_url: true,
    max_input_tokens: 0,
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
    schedule: {
      timezone: 'Asia/Shanghai',
      weekly_enabled: false,
      weekly_windows: {},
    },
    settings: '{}',
    aggregate_id: 12,
    aggregate_name: 'Shared OpenAI',
    aggregate_base_url: 'https://shared.example.com/v1',
    aggregate_remark: '',
    aggregate_balance_mode: 'sum',
    row_kind: 'channel_aggregate',
    active_count: 1,
    auto_disabled_count: 1,
    manual_disabled_count: 0,
    children: [
      {
        id: 101,
        type: 1,
        key: '',
        status: 1,
        name: 'Child 101',
        weight: 5,
        created_time: 0,
        test_time: 0,
        response_time: 100,
        base_url: '',
        other: '',
        balance: 5,
        balance_updated_time: 0,
        models: 'gpt-4o',
        group: 'default',
        used_quota: 0,
        priority: 10,
        other_info: '',
        remark: '',
        inherit_aggregate_base_url: true,
        max_input_tokens: 0,
        channel_info: {
          is_multi_key: false,
          multi_key_size: 0,
          multi_key_polling_index: 0,
          multi_key_mode: 'random',
        },
        schedule: {
          timezone: 'Asia/Shanghai',
          weekly_enabled: false,
          weekly_windows: {},
        },
        settings: '{}',
      },
      {
        id: 102,
        type: 1,
        key: '',
        status: 3,
        effective_status: 'auto_disabled',
        name: 'Child 102',
        weight: 5,
        created_time: 0,
        test_time: 0,
        response_time: 100,
        base_url: '',
        other: '',
        balance: 5,
        balance_updated_time: 0,
        models: 'gpt-4o',
        group: 'default',
        used_quota: 0,
        priority: 10,
        other_info: '',
        remark: '',
        inherit_aggregate_base_url: true,
        max_input_tokens: 0,
        channel_info: {
          is_multi_key: false,
          multi_key_size: 0,
          multi_key_polling_index: 0,
          multi_key_mode: 'random',
        },
        schedule: {
          timezone: 'Asia/Shanghai',
          weekly_enabled: false,
          weekly_windows: {},
        },
        settings: '{}',
      },
    ],
  }
}

describe('data table aggregate row actions', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  test('dispatches batch edit, recover auto-disabled, and delete aggregate actions', async () => {
    const user = userEvent.setup()
    const onBatchEdit = vi.fn()
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const row = { original: buildAggregateRow() } as Row<ChannelAggregateRow>

    render(
      <QueryClientProvider client={queryClient}>
        <TooltipProvider>
          <ChannelsProvider>
            <DataTableAggregateRowActions row={row} onBatchEdit={onBatchEdit} />
          </ChannelsProvider>
        </TooltipProvider>
      </QueryClientProvider>
    )

    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    await user.click(
      screen.getByRole('menuitem', { name: 'Batch Edit Children' })
    )
    expect(onBatchEdit).toHaveBeenCalledWith([101, 102])

    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    await user.click(
      screen.getByRole('menuitem', { name: 'Recover Auto-Disabled (1)' })
    )
    expect(handleBatchEnableMock).toHaveBeenCalledWith([102], expect.anything())

    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    await user.click(screen.getByRole('menuitem', { name: 'Delete Aggregate' }))
    await user.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => {
      expect(handleDeleteChannelAggregateMock).toHaveBeenCalledWith(
        12,
        expect.anything()
      )
    })
  })
})
