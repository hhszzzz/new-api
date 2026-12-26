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
import type { PromptAuditArchive, PromptAuditStorageStats } from '../types'

const {
  getPromptAuditStorageMock,
  listPromptAuditArchivesMock,
  listPromptAuditImportsMock,
} = vi.hoisted(() => ({
  getPromptAuditStorageMock: vi.fn(),
  listPromptAuditArchivesMock: vi.fn(),
  listPromptAuditImportsMock: vi.fn(),
}))

vi.mock('../api', () => ({
  getPromptAuditStorage: getPromptAuditStorageMock,
  listPromptAuditArchives: listPromptAuditArchivesMock,
  listPromptAuditImports: listPromptAuditImportsMock,
  listPromptAuditImportedEvents: vi.fn(),
  getPromptAuditImportJob: vi.fn(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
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
  shared_enabled: true,
  local_days: 7,
  archive_required: true,
  raw_bytes: 0,
  stored_bytes: 0,
  legacy_bytes: 0,
  content_blocks: 0,
  references: 0,
  new_bytes_24h: 0,
  archive_backlog: 3,
  unmigrated: 0,
  imported_bytes: 0,
  cache_limit_bytes: 0,
  cache_ttl_seconds: 0,
  stats_updated_at: 0,
}

function archive(volumes: PromptAuditArchive['volumes']): PromptAuditArchive {
  return {
    archive: {
      id: 'a'.repeat(32),
      source_id: 's',
      day: '2026-11-23',
      status: volumes ? 'verified' : 'ready',
      created_at: 0,
      verified_at: 0,
      record_count: 1,
      blob_count: 1,
      bytes: 1,
      digest: 'd'.repeat(64),
    },
    volumes,
  }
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

describe('prompt audit storage archive volumes', () => {
  test('explains that cleanup requires both age and a verified archive', async () => {
    getPromptAuditStorageMock.mockResolvedValue(STATS)
    listPromptAuditArchivesMock.mockResolvedValue([])
    listPromptAuditImportsMock.mockResolvedValue([])

    renderPage()

    expect(
      await screen.findByText(
        'Only archive-verified bodies older than the configured retention period are removed.'
      )
    ).toBeVisible()
  })

  test('renders an archive awaiting verification when its volume list is empty', async () => {
    getPromptAuditStorageMock.mockResolvedValue(STATS)
    listPromptAuditArchivesMock.mockResolvedValue([archive([])])
    listPromptAuditImportsMock.mockResolvedValue([])

    renderPage()

    expect(await screen.findByText('Awaiting verification')).toBeVisible()
  })

  test('renders the remote volumes of a verified archive', async () => {
    getPromptAuditStorageMock.mockResolvedValue(STATS)
    listPromptAuditArchivesMock.mockResolvedValue([
      archive([
        {
          name: 'audit.tar.zst.age.part-000001',
          bytes: 1,
          sha256: 'f'.repeat(64),
          remote_path: '/ccs-backup/prompt-audit/audit.tar.zst.age.part-000001',
        },
      ]),
    ])
    listPromptAuditImportsMock.mockResolvedValue([])

    renderPage()

    expect(
      await screen.findByText('audit.tar.zst.age.part-000001')
    ).toBeVisible()
  })
})
