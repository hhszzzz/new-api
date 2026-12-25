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
import { afterEach, describe, expect, test, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

vi.mock('@/features/model-lab/degradation', () => ({
  DegradationTestPage: () => null,
}))
vi.mock('@/features/model-lab/fingerprint', () => ({
  FingerprintTestPage: () => null,
}))

const { ensureModelLabAccess } = await import('../index')

afterEach(() => useAuthStore.getState().auth.reset())

describe('Model Lab route access', () => {
  test('allows a user with either Model Lab capability', () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'fingerprint-user',
      role: 1,
      permissions: {
        resources: { fingerprint_test: { enabled: true } },
      },
    })

    expect(ensureModelLabAccess()).toBeUndefined()
  })

  test('redirects users without either capability to 403', () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'denied-user',
      role: 1,
      permissions: {
        resources: {
          degradation_test: { enabled: false },
          fingerprint_test: { enabled: false },
        },
      },
    })

    expect(() => ensureModelLabAccess()).toThrowError(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })

  test('keeps legacy routes guarded and redirects to their Model Lab tab', async () => {
    const { Route: degradationRoute } =
      await import('@/routes/_authenticated/degradation-test')
    const { Route: fingerprintRoute } =
      await import('@/routes/_authenticated/fingerprint-test')

    useAuthStore.getState().auth.setUser({
      id: 3,
      username: 'both-user',
      role: 1,
      permissions: {
        resources: {
          degradation_test: { enabled: true },
          fingerprint_test: { enabled: true },
        },
      },
    })

    for (const [route, tab] of [
      [degradationRoute, 'degradation'],
      [fingerprintRoute, 'fingerprint'],
    ] as const) {
      expect(() => route.options.beforeLoad?.({} as never)).toThrow(
        expect.objectContaining({
          options: expect.objectContaining({
            to: '/model-lab',
            search: { tab },
            replace: true,
          }),
        })
      )
    }
  })
})
