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
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider } from '../channels-provider'

function ExampleChannelCell(props: { channel: Channel; column: string }) {
  // eslint-disable-next-line react/incompatible-library -- This test renders one static table row without compiler memoization.
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0]?.getAllCells()
    .find((item) => item.column.id === props.column)

  return cell ? flexRender(cell.column.columnDef.cell, cell.getContext()) : null
}

function ExampleFilteredStatusRows(props: {
  channels: Channel[]
  statusFilter: 'enabled' | 'disabled'
}) {
  // eslint-disable-next-line react/incompatible-library -- This table verifies client-side status filter behavior.
  const table = useReactTable({
    data: props.channels,
    columns: useChannelsColumns({ enableSelection: false }),
    state: {
      columnFilters: [{ id: 'status', value: [props.statusFilter] }],
    },
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
  })

  return table
    .getFilteredRowModel()
    .rows.map((row) => <div key={row.id}>{row.original.name}</div>)
}

test('keeps the long string inside the status tooltip is wrapped when show', async () => {
  const reason = '114514'.repeat(40)
  const channelItem = channelSchema.parse({
    id: 1,
    type: 1,
    key: 'test-key',
    name: 'Test-Channel-Item',
    status: 3,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    other_info: JSON.stringify({ status_reason: reason }),
  })
  const queryClient = new QueryClient()
  const user = userEvent.setup()

  render(
    <QueryClientProvider client={queryClient}>
      <ChannelsProvider>
        <ExampleChannelCell channel={channelItem} column='status' />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await user.hover(screen.getByText('Auto Disabled'))

  expect(await screen.findByText(reason, { exact: false })).toHaveClass(
    'wrap-anywhere'
  )
})

test('shows quota cooldown scope and recovery time in the status tooltip', async () => {
  const channelItem = channelSchema.parse({
    id: 2,
    type: 1,
    key: 'test-key',
    name: 'Quota-Cooldown-Channel',
    status: 1,
    effective_status: 'quota_cooldown',
    disable_reasons: [
      {
        source: 'quota_cooldown',
        scope: 'model',
        model: 'provider-model',
        until: 1_797_480_000,
        reason: 'Upstream quota exhausted',
      },
    ],
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
  const user = userEvent.setup()

  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ExampleChannelCell channel={channelItem} column='status' />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await user.hover(screen.getByText('Quota Cooldown'))
  expect(await screen.findByText(/provider-model/)).toBeInTheDocument()
  expect(screen.getByText(/Upstream quota exhausted/)).toBeInTheDocument()
  expect(screen.getByText(/Next status change:/)).toBeInTheDocument()
})

test('filters fully cooled channels as disabled and partial cooldowns as enabled', () => {
  const channels = [
    { name: 'Enabled-Channel', effective_status: 'enabled' },
    { name: 'Quota-Cooldown-Channel', effective_status: 'quota_cooldown' },
    {
      name: 'Partial-Cooldown-Channel',
      effective_status: 'partial_quota_cooldown',
    },
  ].map((item, index) =>
    channelSchema.parse({
      id: index + 10,
      type: 1,
      key: `filter-key-${index}`,
      name: item.name,
      status: 1,
      effective_status: item.effective_status,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
    })
  )
  const providers = (statusFilter: 'enabled' | 'disabled') => (
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ExampleFilteredStatusRows
          channels={channels}
          statusFilter={statusFilter}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const { rerender } = render(providers('disabled'))

  expect(screen.getByText('Quota-Cooldown-Channel')).toBeInTheDocument()
  expect(screen.queryByText('Enabled-Channel')).not.toBeInTheDocument()
  expect(screen.queryByText('Partial-Cooldown-Channel')).not.toBeInTheDocument()

  rerender(providers('enabled'))
  expect(screen.getByText('Enabled-Channel')).toBeInTheDocument()
  expect(screen.getByText('Partial-Cooldown-Channel')).toBeInTheDocument()
  expect(screen.queryByText('Quota-Cooldown-Channel')).not.toBeInTheDocument()
})

test('the name cell warns about overrides even when their values are hidden', () => {
  const channel = channelSchema.parse({
    id: 2,
    type: 1,
    key: '',
    name: 'Restricted',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    setting: 'null',
    param_override: null,
    has_param_override: true,
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ExampleChannelCell channel={channel} column='name' />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  expect(
    screen.getByLabelText('Override request parameters')
  ).toBeInTheDocument()
})
