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
import { afterEach, describe, expect, test, vi } from 'vitest'

import { SelfTestTargetBar } from '../components/self-test-target-bar'

const { getUserGroupsMock, getUserModelsMock } = vi.hoisted(() => ({
  getUserGroupsMock: vi.fn(),
  getUserModelsMock: vi.fn(),
}))

vi.mock('@/features/playground/api', () => ({
  getUserGroups: getUserGroupsMock,
  getUserModels: getUserModelsMock,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

afterEach(() => {
  vi.clearAllMocks()
})

function renderTargetBar(group: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <SelfTestTargetBar
        group={group}
        onGroupChange={() => undefined}
        model=''
        onModelChange={() => undefined}
        reasoningEffort=''
        onReasoningEffortChange={() => undefined}
      />
    </QueryClientProvider>
  )
}

describe('SelfTestTargetBar', () => {
  test('clears the previous model when the group changes', async () => {
    getUserGroupsMock.mockResolvedValue([
      { value: 'default', label: 'default', ratio: 1, desc: 'Default' },
      { value: 'premium', label: 'premium', ratio: 2, desc: 'Premium' },
    ])
    getUserModelsMock.mockResolvedValue([
      { value: 'model-a', label: 'model-a' },
    ])
    const onGroupChange = vi.fn()
    const onModelChange = vi.fn()
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={queryClient}>
        <SelfTestTargetBar
          group='default'
          onGroupChange={onGroupChange}
          model='model-a'
          onModelChange={onModelChange}
          reasoningEffort=''
          onReasoningEffortChange={() => undefined}
        />
      </QueryClientProvider>
    )

    await user.click(screen.getByRole('combobox', { name: 'Group' }))
    await user.click(await screen.findByRole('option', { name: /premium/ }))

    expect(onGroupChange).toHaveBeenCalledWith('premium')
    expect(onModelChange).toHaveBeenCalledWith('')
  })

  test('reports group-loading failures with a retry action', async () => {
    getUserGroupsMock.mockRejectedValue(new Error('network failure'))
    renderTargetBar('')

    expect(
      await screen.findByText('Failed to load playground groups')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  })

  test('replaces a group that is no longer available', async () => {
    getUserGroupsMock.mockResolvedValue([
      { value: 'default', label: 'default', ratio: 1, desc: 'Default' },
    ])
    getUserModelsMock.mockResolvedValue([])
    const onGroupChange = vi.fn()
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={queryClient}>
        <SelfTestTargetBar
          group='revoked'
          onGroupChange={onGroupChange}
          model='model-a'
          onModelChange={() => undefined}
          reasoningEffort=''
          onReasoningEffortChange={() => undefined}
        />
      </QueryClientProvider>
    )

    await waitFor(() => expect(onGroupChange).toHaveBeenCalledWith('default'))
  })

  test('does not replace a failed model lookup with free-form model entry', async () => {
    getUserGroupsMock.mockResolvedValue([
      { value: 'default', label: 'default', ratio: 1, desc: 'Default' },
    ])
    getUserModelsMock.mockRejectedValue(new Error('network failure'))
    renderTargetBar('default')

    expect(await screen.findByText('Failed to load models')).toBeInTheDocument()
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  })
})
