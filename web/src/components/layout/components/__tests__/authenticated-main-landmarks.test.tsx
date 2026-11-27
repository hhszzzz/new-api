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
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { AuthenticatedLayout } from '../authenticated-layout'
import { SectionPageLayout } from '../section-page-layout'

vi.mock('@/components/command-menu', () => ({ CommandMenu: () => null }))
vi.mock('@/components/page-transition', () => ({ AnimatedOutlet: () => null }))
vi.mock('@/context/layout-provider', () => ({
  LayoutProvider: ({ children }: { children: React.ReactNode }) => children,
}))
vi.mock('@/context/search-provider', () => ({
  SearchProvider: ({ children }: { children: React.ReactNode }) => children,
}))
vi.mock('../app-header', () => ({ AppHeader: () => null }))
vi.mock('../app-sidebar', () => ({ AppSidebar: () => null }))

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
})

test('authenticated pages expose one main landmark targeted by the skip link', () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })

  render(
    <AuthenticatedLayout>
      <SectionPageLayout>
        <SectionPageLayout.Title>Request processing</SectionPageLayout.Title>
        <SectionPageLayout.Content>Page content</SectionPageLayout.Content>
      </SectionPageLayout>
    </AuthenticatedLayout>
  )

  expect(screen.getByRole('link', { name: 'Skip to Main' })).toHaveAttribute(
    'href',
    '#content'
  )
  expect(screen.getAllByRole('main')).toHaveLength(1)
  expect(screen.getByRole('main')).toHaveAttribute('id', 'content')
  expect(screen.getByText('Page content')).toBeVisible()
})
