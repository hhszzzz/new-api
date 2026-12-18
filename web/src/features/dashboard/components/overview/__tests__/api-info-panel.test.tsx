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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { SystemStatus } from '@/features/auth/types'
import { useStatus } from '@/hooks/use-status'

import { ApiInfoPanel } from '../api-info-panel'

vi.mock('@/hooks/use-status', () => ({ useStatus: vi.fn() }))

const mockedUseStatus = vi.mocked(useStatus)

describe('API info panel', () => {
  beforeEach(() => {
    Object.defineProperty(Element.prototype, 'getAnimations', {
      configurable: true,
      value: () => [],
    })
    vi.stubGlobal('scrollTo', vi.fn())
    mockedUseStatus.mockReturnValue({
      status: {
        api_info_enabled: true,
        api_info: [
          {
            route: 'OpenAI',
            url: 'https://api.example.com/v1',
            description: 'OpenAI-compatible API',
            color: 'blue',
          },
        ],
      } as SystemStatus,
      loading: false,
      error: null,
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('shows configured routes and reports the latency test result', async () => {
    const user = userEvent.setup()
    const fetchMock = vi.fn().mockResolvedValue({})
    vi.stubGlobal('fetch', fetchMock)

    render(<ApiInfoPanel />)

    expect(await screen.findByText('API Info')).toBeVisible()
    expect(screen.getByText('OpenAI')).toBeVisible()
    expect(screen.getByText('OpenAI-compatible API')).toBeVisible()
    expect(screen.getByText('https://api.example.com/v1')).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Test Latency' }))

    await waitFor(() => expect(screen.getByText(/\d+ms/)).toBeVisible())
    expect(fetchMock).toHaveBeenCalledWith('https://api.example.com/v1', {
      method: 'HEAD',
      mode: 'no-cors',
      cache: 'no-cache',
    })
  })
})
