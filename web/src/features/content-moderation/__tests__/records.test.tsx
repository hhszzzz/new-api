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
import { type QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  getDefaultNormalizer,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'
import { useAuthStore } from '@/stores/auth-store'

import { PromptAuditRecords } from '../records'
import type { PromptAuditEvent } from '../types'

const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('@/lib/api', () => ({ api: apiMock }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

type Params = Record<string, string | number | undefined>

const EVENT: PromptAuditEvent = {
  id: 17,
  request_id: 'req-prompt-audit',
  user_id: 9,
  token_id: 3,
  token_name: 'production',
  username: 'audit-user',
  group: 'default',
  protocol: 'openai_responses',
  model: 'gpt-test',
  stage: 'responses_websocket',
  direction: 'input',
  generation_id: '',
  delivery_status: 'not_applicable',
  coverage_complete: true,
  config_version: 'config-v1',
  execution_mode: 'blocking',
  status: 'done',
  prompt_hash: 'a'.repeat(64),
  prompt_length: 21,
  segment_count: 1,
  chunk_count: 1,
  full_prompt_available: true,
  full_prompt_truncated: false,
  raw_request_body_available: true,
  redacted_preview: 'redacted-preview',
  safety: 'Safe',
  refusal: '',
  decision: 'pass',
  action: 'allow',
  would_action: 'pass',
  categories: [],
  unknown_categories: [],
  endpoint_id: 'guard-primary',
  endpoint_model: 'qwen3guard-gen-0.6b',
  review_status: '',
  review_decision: '',
  review_codes: [],
  review_reason: '',
  reviewer_endpoint_id: '',
  human_review: '',
  human_review_reason: '',
  reviewed_by: 0,
  reviewer_name: '',
  reviewed_at: 0,
  latency_ms: 8,
  attempts: 1,
  max_attempts: 4,
  next_attempt_at: 0,
  error_code: '',
  ip: '192.0.2.1',
  user_agent: 'claude-code/2.0.30',
  method: 'POST',
  request_path: '/v1/responses',
  origin: 'https://console.example.com',
  referer: 'https://console.example.com/keys',
  created_at: 1_785_000_000,
  updated_at: 1_785_000_000,
  completed_at: 1_785_000_001,
  scan_payload: JSON.stringify({
    segments: [{ role: 'user', scope: 'user', text: 'reviewed prompt' }],
  }),
}

const server = {
  events: [] as PromptAuditEvent[],
  total: 0,
  decisions: {} as Record<string, number>,
  failStats: false,
}
const clients: QueryClient[] = []

function renderRecords() {
  const client = createAppQueryClient()
  client.setDefaultOptions({
    queries: { ...client.getDefaultOptions().queries, retry: false },
  })
  clients.push(client)
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <PromptAuditRecords />
      </QueryClientProvider>
    ),
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  return { ...render(<RouterProvider router={router} />), client }
}

function listingRequests(matches: (params: Params) => boolean = () => true) {
  return apiMock.get.mock.calls.filter(
    ([url, config]) =>
      url === '/api/prompt-audit/events' && matches(config?.params ?? {})
  )
}

function statsRequests() {
  return apiMock.get.mock.calls.filter(
    ([url]) => url === '/api/prompt-audit/stats'
  )
}

async function selectRecord(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('checkbox', { name: 'Select audit record' })
  )
  await user.click(screen.getByRole('button', { name: 'Delete selected (1)' }))
}

beforeEach(() => {
  vi.clearAllMocks()
  window.localStorage.clear()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  server.events = [EVENT]
  server.total = 1
  server.decisions = {}
  server.failStats = false
  apiMock.get.mockImplementation(
    async (url: string, config?: { params?: Params }) => {
      const params = config?.params ?? {}
      if (url === '/api/prompt-audit/categories') {
        return { data: { success: true, data: [] } }
      }
      if (url === '/api/prompt-audit/stats') {
        if (server.failStats) {
          return { data: { success: false, message: 'statistics unavailable' } }
        }
        return {
          data: {
            success: true,
            data: {
              total: server.total,
              statuses: {},
              decisions: server.decisions,
              categories: {},
              unknown_categories: 0,
            },
          },
        }
      }
      if (/\/api\/prompt-audit\/events\/\d+$/.test(url)) {
        const id = Number(url.split('/').at(-1))
        const event = server.events.find((item) => item.id === id) ?? EVENT
        return { data: { success: true, data: event } }
      }
      if (url !== '/api/prompt-audit/events') {
        throw new Error(`Unexpected API request: ${url}`)
      }
      const page = Number(params.page ?? 1)
      const pageSize = Number(params.page_size ?? 20)
      const start = (page - 1) * pageSize
      return {
        data: {
          success: true,
          data: {
            items: server.events.slice(start, start + pageSize),
            total: server.total,
            page,
            page_size: pageSize,
          },
        },
      }
    }
  )
  apiMock.post.mockResolvedValue({
    data: {
      success: true,
      data: { eligible_count: 1, active_count: 0, max_id: 17 },
    },
  })
  apiMock.delete.mockImplementation(async () => {
    server.events = []
    server.total = 0
    return { data: { success: true, data: { deleted_count: 1 } } }
  })
})

afterEach(async () => {
  for (const client of clients.splice(0)) client.clear()
  useAuthStore.getState().auth.setUser(null)
  await i18next.changeLanguage('en')
  i18next.removeResourceBundle('fr', 'translation')
})

describe('prompt audit records', () => {
  test('uses the prompt logs label for the record workspace', async () => {
    renderRecords()

    expect(
      await screen.findByRole('heading', { name: 'Content moderation logs' })
    ).toBeVisible()
    expect(
      screen.getByRole('navigation', { name: 'Content moderation logs' })
    ).toBeVisible()
  })

  test('lists each request as its own row even when prompt hashes match', async () => {
    server.events = [
      EVENT,
      { ...EVENT, id: 18, redacted_preview: 'second-request' },
    ]
    server.total = 2
    renderRecords()

    const table = await screen.findByRole('table')
    expect(await within(table).findByText('redacted-preview')).toBeVisible()
    expect(within(table).getByText('second-request')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /Collapse repeated audits/ })
    ).not.toBeInTheDocument()
    expect(listingRequests().at(-1)?.[1]?.params).not.toHaveProperty(
      'collapse_repeats'
    )
    expect(listingRequests().at(-1)?.[1]?.params).not.toHaveProperty('group_id')
  })

  test('opens details for the selected individual record', async () => {
    const user = userEvent.setup()
    renderRecords()

    await user.click(
      await screen.findByRole('button', { name: 'View details' })
    )

    expect(
      await screen.findByRole('heading', {
        name: 'Content moderation log details',
      })
    ).toBeVisible()
    expect(
      apiMock.get.mock.calls.some(
        ([url, config]) =>
          url === '/api/prompt-audit/events/17' &&
          config?.params?.stage === 'metadata'
      )
    ).toBe(true)
  })

  test('keeps the header free of controls the filter bar already provides', async () => {
    renderRecords()
    await screen.findByRole('checkbox', { name: 'Select audit record' })

    expect(
      screen.queryByRole('button', { name: 'Refresh' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Delete filtered' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Delete selected/ })
    ).not.toBeInTheDocument()
  })

  test('asks the server again when the same filters are searched', async () => {
    const user = userEvent.setup()
    renderRecords()
    await screen.findByText('redacted-preview')
    const listingsBefore = listingRequests().length
    const statsBefore = statsRequests().length

    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(listingRequests().length).toBeGreaterThan(listingsBefore)
    )
    expect(statsRequests().length).toBeGreaterThan(statsBefore)
  })

  test('previews deletion by selected record IDs and deletes that scope', async () => {
    const user = userEvent.setup()
    renderRecords()

    await selectRecord(user)
    const confirm = await screen.findByRole('button', {
      name: 'Delete permanently',
    })
    await waitFor(() => expect(confirm).toBeEnabled())
    await user.click(confirm)

    await waitFor(() => expect(apiMock.delete).toHaveBeenCalledOnce())
    expect(apiMock.post).toHaveBeenCalledWith(
      '/api/prompt-audit/events/delete-preview',
      { filter: { ids: [17] } }
    )
    expect(apiMock.delete.mock.calls[0][1]).toMatchObject({
      data: {
        filter: { ids: [17] },
        expected_count: 1,
        max_id: 17,
      },
    })
    expect(
      await screen.findByText('No content moderation records found')
    ).toBeVisible()
  })

  test('advances through record pages', async () => {
    server.events = Array.from({ length: 21 }, (_, index) => ({
      ...EVENT,
      id: index + 1,
      redacted_preview: `request-${index + 1}`,
    }))
    server.total = 21
    const user = userEvent.setup()
    renderRecords()
    expect(await screen.findByText('request-1')).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Go to next page' }))

    expect(await screen.findByText('request-21')).toBeVisible()
    expect(listingRequests((params) => params.page === 2)).toHaveLength(1)
  })

  test('filters by the stored protocol value and by detector', async () => {
    const user = userEvent.setup()
    renderRecords()
    await screen.findByText('redacted-preview')

    await user.click(screen.getByRole('button', { name: 'Expand' }))
    await user.click(screen.getByRole('combobox', { name: 'Protocol' }))
    await user.click(
      await screen.findByRole('option', {
        name: 'OpenAI Responses Compaction',
      })
    )
    await user.click(screen.getByRole('combobox', { name: 'Detector' }))
    await user.click(await screen.findByRole('option', { name: 'Model audit' }))
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(
        listingRequests(
          (params) =>
            params.protocol === 'openai_responses_compaction' &&
            params.detector === 'model'
        )
      ).toHaveLength(1)
    )
    expect(statsRequests().at(-1)?.[1]).toEqual({
      params: expect.objectContaining({
        protocol: 'openai_responses_compaction',
        detector: 'model',
      }),
    })
  })

  test('filters conversation questions separately from agent steps', async () => {
    const user = userEvent.setup()
    renderRecords()
    await screen.findByText('redacted-preview')

    await user.click(screen.getByRole('button', { name: 'Expand' }))
    await user.click(screen.getByRole('combobox', { name: 'Request type' }))
    await user.click(
      await screen.findByRole('option', { name: 'User question' })
    )
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(
        listingRequests((params) => params.request_kind === 'prompt')
      ).toHaveLength(1)
    )
    expect(statsRequests().at(-1)?.[1]).toEqual({
      params: expect.objectContaining({ request_kind: 'prompt' }),
    })
  })

  test('filters all users by the calling client or agent', async () => {
    const user = userEvent.setup()
    renderRecords()
    await screen.findByText('redacted-preview')

    await user.click(screen.getByRole('button', { name: 'Expand' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Client / agent' }),
      'Codex Desktop'
    )
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(
        listingRequests((params) => params.client === 'Codex Desktop')
      ).toHaveLength(1)
    )
    expect(statsRequests().at(-1)?.[1]).toEqual({
      params: expect.objectContaining({ client: 'Codex Desktop' }),
    })
  })

  test('filters stored-without-inspection records by their status', async () => {
    const user = userEvent.setup()
    renderRecords()
    await screen.findByText('redacted-preview')

    await user.click(screen.getByRole('button', { name: 'Expand' }))
    await user.click(screen.getByRole('combobox', { name: 'Status' }))
    await user.click(
      await screen.findByRole('option', { name: 'No review needed' })
    )
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() =>
      expect(
        listingRequests((params) => params.status === 'stored')
      ).toHaveLength(1)
    )
    expect(statsRequests().at(-1)?.[1]).toEqual({
      params: expect.objectContaining({ status: 'stored' }),
    })
  })

  test('formats statistics using the interface language', async () => {
    server.decisions = { block: 1234 }
    renderRecords()
    expect(await screen.findByText('1,234')).toBeVisible()

    i18next.addResourceBundle('fr', 'translation', { Blocked: 'Bloqués' })
    await act(async () => {
      await i18next.changeLanguage('fr')
    })

    expect(
      await screen.findByText('1\u202f234', {
        normalizer: getDefaultNormalizer({ collapseWhitespace: false }),
      })
    ).toBeVisible()
  })

  test('shows and retries a statistics load failure', async () => {
    const user = userEvent.setup()
    server.failStats = true
    server.decisions = { block: 23 }
    renderRecords()
    expect(
      await screen.findByText('Failed to load content moderation statistics')
    ).toBeVisible()

    server.failStats = false
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('23')).toBeVisible()
    expect(statsRequests()).toHaveLength(2)
  })
})
