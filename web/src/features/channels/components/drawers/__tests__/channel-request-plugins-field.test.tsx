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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  listRequestPluginInstances,
  listRequestPluginOptions,
} from '@/features/task-plugins/api'
import type { RequestPluginInstance } from '@/features/task-plugins/types'

import { ChannelRequestPluginsField } from '../channel-request-plugins-field'

vi.mock('@/features/task-plugins/api', () => ({
  listRequestPluginInstances: vi.fn(),
  listRequestPluginOptions: vi.fn(),
}))

vi.mock('@/features/task-plugins/components/plugin-icon', () => ({
  PluginIcon: () => null,
}))

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('channel request processing instances', () => {
  it('disables drag, reorder and removal while the channel form is locked', async () => {
    const instance: RequestPluginInstance = {
      id: 'request-instance-1',
      name: 'Policy check',
      plugin: 'policy-check',
      enabled: true,
      global: false,
      groups: [],
      models: [],
      config: {},
    }
    vi.mocked(listRequestPluginInstances).mockResolvedValue([instance])
    vi.mocked(listRequestPluginOptions).mockResolvedValue([])
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const onChange = vi.fn()

    render(
      <QueryClientProvider client={queryClient}>
        <ChannelRequestPluginsField
          value={[instance.id]}
          onChange={onChange}
          disabled
        />
      </QueryClientProvider>
    )

    const drag = await screen.findByRole('button', {
      name: 'Drag Policy check to reorder',
    })
    expect(drag).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Move Policy check down' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Remove Policy check' })
    ).toBeDisabled()

    fireEvent.keyDown(drag, { key: 'ArrowDown' })
    expect(onChange).not.toHaveBeenCalled()
    queryClient.clear()
  })
})
