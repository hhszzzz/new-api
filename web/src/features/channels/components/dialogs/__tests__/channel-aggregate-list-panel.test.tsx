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
import { fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, test, vi } from 'vitest'

import type { ChannelAggregate } from '../../../types'
import { ChannelAggregateListPanel } from '../channel-aggregate-list-panel'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const aggregates: ChannelAggregate[] = [
  {
    id: 1,
    name: 'Primary endpoint',
    base_url: 'https://primary.example',
    remark: '',
    balance_mode: 'sum',
    rpm_limit: null,
    concurrency_limit: null,
    user_rate_limits: [],
    proxy: '',
    client_policy: '',
    header_override: '',
    created_at: 1,
    updated_at: 1,
    child_count: 2,
    active_count: 1,
    auto_disabled_count: 0,
    manual_disabled_count: 0,
  },
  {
    id: 2,
    name: 'Secondary endpoint',
    base_url: 'https://secondary.example',
    remark: 'backup',
    balance_mode: 'sum',
    rpm_limit: null,
    concurrency_limit: null,
    user_rate_limits: [],
    proxy: '',
    client_policy: '',
    header_override: '',
    created_at: 1,
    updated_at: 1,
    child_count: 1,
    active_count: 0,
    auto_disabled_count: 0,
    manual_disabled_count: 0,
  },
]

describe('channel aggregate list panel', () => {
  test('search narrows aggregates and selecting a result keeps its identity', () => {
    const onSelect = vi.fn()
    function Harness() {
      const [searchKeyword, setSearchKeyword] = useState('')
      return (
        <ChannelAggregateListPanel
          aggregates={aggregates}
          selectedId={null}
          searchKeyword={searchKeyword}
          onSearchKeywordChange={setSearchKeyword}
          loading={false}
          failed={false}
          fetching={false}
          canEdit
          onRetry={vi.fn()}
          onCreate={vi.fn()}
          onSelect={onSelect}
          onFilter={vi.fn()}
          onDelete={vi.fn()}
        />
      )
    }
    render(
      <Harness />
    )

    const search = screen.getByPlaceholderText('Search aggregate name or URL...')
    fireEvent.change(search, { target: { value: 'secondary' } })
    expect(screen.getByText('Secondary endpoint')).toBeInTheDocument()
    expect(screen.queryByText('Primary endpoint')).not.toBeInTheDocument()
    fireEvent.click(screen.getByText('Secondary endpoint'))
    expect(onSelect).toHaveBeenCalledWith(aggregates[1])
  })
})
