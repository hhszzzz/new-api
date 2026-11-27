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
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
    i18n: { language: 'en', resolvedLanguage: 'en' },
  }),
}))

vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

vi.mock('../channels-provider', () => ({
  useChannels: () => ({ sensitiveVisible: false }),
}))

function channelWithClientPolicy(policy?: {
  mode: string
  clients: string[]
}): Channel {
  return channelSchema.parse({
    id: 1,
    type: 1,
    key: 'test-key',
    name: 'Test channel',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    settings: policy ? JSON.stringify({ client_policy: policy }) : '{}',
  })
}

function ChannelNameCell(props: { channel: Channel }) {
  // eslint-disable-next-line react/incompatible-library -- This test exercises one static TanStack Table row without compiler memoization.
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0].getVisibleCells()
    .find((item) => item.column.id === 'name')

  return cell?.column.columnDef.cell ? (
    <>{flexRender(cell.column.columnDef.cell, cell.getContext())}</>
  ) : null
}

function renderChannelName(channel: Channel) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <ChannelNameCell channel={channel} />
    </QueryClientProvider>
  )
}

describe('channel client policy marker', () => {
  test('marks concrete channel rows with their configured policy', () => {
    renderChannelName(
      channelWithClientPolicy({ mode: 'deny', clients: ['claude_code'] })
    )

    expect(screen.getByTestId('client-policy-indicator')).toHaveAttribute(
      'data-policy-mode',
      'deny'
    )
  })

  test('leaves unrestricted channels without a marker', () => {
    renderChannelName(channelWithClientPolicy())

    expect(screen.queryByTestId('client-policy-indicator')).toBeNull()
  })

  test('does not mark collapsed channel aggregates', () => {
    const channel = channelWithClientPolicy({
      mode: 'allow',
      clients: ['codex'],
    })
    const aggregate = {
      ...channel,
      id: -2,
      name: 'Combined channels',
      key: 'aggregate:2',
      children: [channel],
      row_kind: 'channel_aggregate',
    } as unknown as Channel

    renderChannelName(aggregate)

    expect(screen.queryByTestId('client-policy-indicator')).toBeNull()
  })
})
