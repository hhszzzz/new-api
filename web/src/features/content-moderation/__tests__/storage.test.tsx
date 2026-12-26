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
import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, test, vi } from 'vitest'

import { PromptAuditStorage } from '../storage'
import type { PromptAuditStorageStats } from '../types'

const { getPromptAuditStorageMock } = vi.hoisted(() => ({
  getPromptAuditStorageMock: vi.fn(),
}))

vi.mock('../api', () => ({
  getPromptAuditStorage: getPromptAuditStorageMock,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string | number>) =>
      Object.entries(values || {}).reduce(
        (result, [name, value]) => result.replace(`{{${name}}}`, String(value)),
        key
      ),
    i18n: { resolvedLanguage: 'en', language: 'en' },
  }),
  I18nextProvider: ({ children }: { children: ReactNode }) => children,
}))

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => children,
  useLocation: () => ({ pathname: '/content-moderation/storage' }),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (selector: (state: unknown) => unknown) =>
    selector({ auth: { user: null } }),
}))

vi.mock('@/components/layout', () => {
  const Layout = ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  )
  Layout.Title = ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  )
  Layout.Actions = ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  )
  Layout.Content = ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  )
  return { SectionPageLayout: Layout }
})

vi.mock('../components/prompt-audit-navigation', () => ({
  PromptAuditNavigation: () => null,
}))

const STATS: PromptAuditStorageStats = {
  table_count: 1,
  partition_count: 14,
  retention_days: 30,
  estimated_bytes: 12 * 1024 ** 2,
  audit_rows: 42,
  flagged_body_bytes: 64,
  legacy_cas_rows: 0,
  policy_version_count: 1,
  corpus_buffer_bytes: 64 * 1024 ** 2,
  corpus_hot_bytes: 256 * 1024 ** 2,
  corpus_max_local_bytes: 3 * 1024 ** 3,
  pending_corpus_packs: 2,
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <PromptAuditStorage />
    </QueryClientProvider>
  )
}

describe('prompt audit storage overview', () => {
  test('shows metadata and real corpus storage counters', async () => {
    getPromptAuditStorageMock.mockResolvedValue(STATS)

    renderPage()

    expect(await screen.findByText('PostgreSQL audit metadata')).toBeVisible()
    expect(screen.getByText('14')).toBeVisible()
    expect(screen.getByText('64 MiB')).toBeVisible()
    expect(screen.getByText('256 MiB')).toBeVisible()
    expect(screen.getByText('3 GiB')).toBeVisible()
    expect(screen.getByText('2')).toBeVisible()
  })
})
