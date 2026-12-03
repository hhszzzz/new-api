/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import type { ChannelAggregateRow } from '../../lib/channel-utils'
import type { Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string | number>) =>
      Object.entries(values ?? {}).reduce(
        (result, [name, value]) => result.replace(`{{${name}}}`, String(value)),
        key
      ),
    i18n: { language: 'en', resolvedLanguage: 'en' },
  }),
}))

vi.mock('@/lib/lobe-icon', () => ({ getLobeIcon: () => null }))

vi.mock('../channels-provider', () => ({
  useChannels: () => ({ sensitiveVisible: true }),
}))

function channelAggregate(autoDisabledCount: number): ChannelAggregateRow {
  const children = Array.from({ length: 3 }, (_, index) => ({
    id: index + 1,
    name: `Channel ${index + 1}`,
    key: `key-${index + 1}`,
    type: 1,
    status: index === 0 ? 3 : 1,
    settings: '{}',
  })) as Channel[]

  return {
    ...children[0],
    id: -8,
    name: 'Shared pool',
    key: 'aggregate:8',
    aggregate_id: 8,
    aggregate_name: 'Shared pool',
    children,
    active_count: 2,
    auto_disabled_count: autoDisabledCount,
    manual_disabled_count: 0,
    row_kind: 'channel_aggregate',
  } as ChannelAggregateRow
}

function AggregateCells(props: { channel: ChannelAggregateRow }) {
  // eslint-disable-next-line react/incompatible-library -- this table only renders two static cells for their visible behavior.
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const row = table.getRowModel().rows[0]
  const cells = ['name', 'type'].map((columnId) => {
    const cell = row.getAllCells().find((item) => item.column.id === columnId)
    return cell ? (
      <div data-testid={`${columnId}-cell`} key={columnId}>
        {flexRender(cell.column.columnDef.cell, cell.getContext())}
      </div>
    ) : null
  })

  return <div>{cells}</div>
}

function renderAggregate(channel: ChannelAggregateRow) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <AggregateCells channel={channel} />
    </QueryClientProvider>
  )
}

test('shows the child count beside the aggregate type in a neutral color', () => {
  renderAggregate(channelAggregate(1))

  const typeCell = within(screen.getByTestId('type-cell'))
  const nameCell = within(screen.getByTestId('name-cell'))
  const typeBadge = typeCell
    .getByText('Channel Aggregate')
    .closest('[data-slot="status-badge"]')

  expect(typeCell.getByText('3 channels')).toBeInTheDocument()
  expect(typeBadge).toHaveClass('text-muted-foreground')
  expect(nameCell.queryByText('3 channels')).toBeNull()
  expect(nameCell.queryByText('1 auto-disabled')).toBeNull()
})

test('shows the auto-disabled count on hover instead of in the row', async () => {
  const user = userEvent.setup()
  renderAggregate(channelAggregate(1))

  expect(screen.queryByText('1 auto-disabled')).toBeNull()
  await user.hover(screen.getByText('3 channels'))

  expect(await screen.findByText('1 auto-disabled')).toBeVisible()
})

test('does not show an auto-disabled tooltip when no children are auto-disabled', async () => {
  const user = userEvent.setup()
  renderAggregate(channelAggregate(0))

  await user.hover(screen.getByText('3 channels'))

  expect(screen.queryByRole('tooltip')).toBeNull()
})
