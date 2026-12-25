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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ModelLabNavigation } from '@/features/model-lab/components/model-lab-navigation'
import { useAuthStore } from '@/stores/auth-store'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
})

describe('Model Lab navigation', () => {
  test('renders only the authorized suite tab', () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'fingerprint-user',
      role: 1,
      permissions: {
        resources: { fingerprint_test: { enabled: true } },
      },
    })

    render(
      <ModelLabNavigation activeTab='fingerprint' onTabChange={() => {}} />
    )

    expect(
      screen.getByRole('tab', { name: 'Fingerprint Detection' })
    ).toBeVisible()
    expect(
      screen.queryByRole('tab', { name: 'Degradation Test' })
    ).not.toBeInTheDocument()
  })

  test('switches between both authorized suite tabs', () => {
    const onTabChange = vi.fn()
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'model-lab-user',
      role: 1,
      permissions: {
        resources: {
          degradation_test: { enabled: true },
          fingerprint_test: { enabled: true },
        },
      },
    })

    render(
      <ModelLabNavigation activeTab='degradation' onTabChange={onTabChange} />
    )
    fireEvent.click(screen.getByRole('tab', { name: 'Fingerprint Detection' }))

    expect(onTabChange).toHaveBeenCalledWith('fingerprint')
  })
})
