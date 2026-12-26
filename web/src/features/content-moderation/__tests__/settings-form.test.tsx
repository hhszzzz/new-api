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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import {
  MODERATION_BASE_URL,
  MODERATION_DEFAULT_MODEL,
  QWEN3GUARD_DEFAULT_MODEL,
  TYPESAFE_BASE_URL,
  TYPESAFE_DEFAULT_MODEL,
} from '../lib'
import { defaultPromptScopePolicies } from '../scopes'
import { PromptAuditSettings } from '../settings'
import type { PromptAuditConfig } from '../types'

const apiMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('@/lib/api', () => ({ api: apiMock }))

// The toaster is not mounted in this suite, so the toast calls are observable
// only through the module.
vi.mock('sonner', async (importOriginal) => {
  const actual = await importOriginal<typeof import('sonner')>()
  return { ...actual, toast: { error: vi.fn(), success: vi.fn() } }
})

const config: PromptAuditConfig = {
  scope_policies: defaultPromptScopePolicies(),
  word_filter_enabled: true,
  mode: 'blocking',
  output_mode: 'off',
  blocking_latest_turn_only: true,
  manual_wordlist_action: 'block',
  enabled_categories: ['violent'],
  controversial_block_categories: [],
  review_enabled: false,
  review_prompt: '',
  all_groups: true,
  groups: [],
  endpoints: [
    {
      id: 'guard-a',
      name: 'Primary',
      base_url: 'https://guard-a.example.com/v1',
      model: 'guard-a-model',
      timeout_ms: 3000,
      input_limit: 4000,
      concurrency: 4,
      enabled: true,
      has_token: true,
      purpose: 'classify',
      protocol: 'qwen3guard',
      directions: ['input', 'output'],
      block_threshold: 0,
      review_threshold: 0,
    },
    {
      id: 'guard-b',
      name: 'Secondary',
      base_url: 'https://guard-b.example.com/v1',
      model: 'guard-b-model',
      timeout_ms: 2000,
      input_limit: 8000,
      concurrency: 2,
      enabled: false,
      has_token: false,
      purpose: 'classify',
      protocol: 'qwen3guard',
      directions: ['input'],
      block_threshold: 0,
      review_threshold: 0,
    },
  ],
  total_timeout_ms: 1000,
  chunk_overlap: 64,
  chunk_concurrency: 4,
  cache_ttl_seconds: 0,
  worker_count: 1,
  max_attempts: 3,
  retention_days: 30,
  global_concurrency: 2,
  endpoint_concurrency: 2,
  output_max_bytes: 8 * 1024 * 1024,
  output_memory_bytes: 1024 * 1024,
  config_version: 'before',
}

const categories = [
  {
    id: 'violent',
    label: 'Violent content',
    label_zh: '暴力内容',
    description: 'Requests for violent content.',
  },
  {
    id: 'pii',
    label: 'Personal data',
    label_zh: '个人数据',
    description: 'Requests for personal data.',
  },
]

const clients: QueryClient[] = []

function renderSettings() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <PromptAuditSettings />
      </QueryClientProvider>
    ),
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({
      initialEntries: ['/content-moderation/settings'],
    }),
  })
  const view = render(<RouterProvider router={router} />)
  return { ...view, queryClient: client }
}

const nodeDetail = (view: ReturnType<typeof render>, id: string) =>
  view.container.querySelector(`#${id}`)

beforeEach(() => {
  vi.clearAllMocks()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  apiMock.get.mockImplementation(async (url: string) => {
    const data: Record<string, unknown> = {
      '/api/prompt-audit/config': config,
      '/api/prompt-audit/categories': categories,
      '/api/prompt-audit/wordlists': [],
      '/api/group/': [],
    }
    if (!(url in data)) throw new Error(`Unexpected API request: ${url}`)
    return { data: { success: true, data: data[url] } }
  })
  apiMock.put.mockResolvedValue({ data: { success: true } })
  apiMock.post.mockResolvedValue({ data: { success: true } })
})
afterEach(() => {
  for (const client of clients.splice(0)) client.clear()
  useAuthStore.getState().auth.setUser(null)
})

describe('prompt audit settings page', () => {
  test('renders four sections in order with the node list and advanced limits collapsed', async () => {
    const view = renderSettings()

    const enforcement = await screen.findByText('Enforcement policy')
    const models = screen.getByText('Audit models')
    const scopes = await screen.findByText('Inspection rules by source')
    const advanced = screen.getByText('Advanced parameters')

    for (const [earlier, later] of [
      [enforcement, models],
      [models, scopes],
      [scopes, advanced],
    ]) {
      expect(
        earlier.compareDocumentPosition(later) &
          Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy()
    }

    // Section ④ is collapsed: none of its eleven numeric fields are mounted.
    expect(nodeDetail(view, 'prompt-audit-total-timeout')).toBeNull()
    // Section ② starts closed too: every node shows only its summary row, so an
    // operator reads the whole list before opening the one they came for.
    expect(nodeDetail(view, 'prompt-audit-node-model-0')).toBeNull()
    expect(nodeDetail(view, 'prompt-audit-node-model-1')).toBeNull()
    expect(screen.getAllByRole('button', { name: /guard-/ })).toHaveLength(2)
  })

  // The switch writes the global sensitive-word master switch, which decides
  // whether ANY of the per-source wordlist assignments below it run, so it stays
  // next to those assignments.
  test('keeps the wordlist filtering master switch above the source pickers', async () => {
    renderSettings()
    await screen.findByText('Inspection rules by source')

    expect(
      screen.getByRole('switch', { name: 'Enable sensitive-word filtering' })
    ).toBeInTheDocument()
    expect(screen.getByLabelText('User messages')).toBeInTheDocument()
  })

  test('keeps the probe phrase list folded while probe blocking is on', async () => {
    const user = userEvent.setup()
    const view = renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(
      screen.getByRole('switch', { name: 'Block probe requests' })
    )

    // Turning the switch on does not unfold the list, which is the whole point:
    // it used to sit open and push everything below it out of view.
    const trigger = screen.getByRole('button', { name: /Probe phrases/ })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    expect(nodeDetail(view, 'prompt-audit-probe-phrases')).toBeNull()

    await user.click(trigger)
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(nodeDetail(view, 'prompt-audit-probe-phrases')).not.toBeNull()
  })

  // The backend defaults both switches to on, and the config in this suite
  // omits them: the form has to show those defaults rather than read an absent
  // value as false, or a fresh install would silently stop storing requests
  // and silently exempt administrators.
  test('shows audit-scope and full-storage switches on when the config omits them', async () => {
    renderSettings()
    await screen.findByText('Enforcement policy')

    expect(
      screen.getByRole('switch', {
        name: 'Include administrators in the audit scope',
      })
    ).toBeChecked()
    expect(
      screen.getByRole('switch', {
        name: 'Store every request even when auditing is off',
      })
    ).toBeChecked()
  })

  test('turns one of the two new switches off without moving the other', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')

    await user.click(
      screen.getByRole('switch', {
        name: 'Include administrators in the audit scope',
      })
    )

    expect(
      screen.getByRole('switch', {
        name: 'Include administrators in the audit scope',
      })
    ).not.toBeChecked()
    expect(
      screen.getByRole('switch', {
        name: 'Store every request even when auditing is off',
      })
    ).toBeChecked()
  })

  test('expanding one node collapses the other', async () => {
    const user = userEvent.setup()
    const view = renderSettings()
    await screen.findByText('Enforcement policy')

    await user.click(screen.getByRole('button', { name: /guard-b/ }))

    expect(nodeDetail(view, 'prompt-audit-node-model-1')).not.toBeNull()
    expect(nodeDetail(view, 'prompt-audit-node-model-0')).toBeNull()

    await user.click(screen.getByRole('button', { name: /guard-a/ }))

    expect(nodeDetail(view, 'prompt-audit-node-model-0')).not.toBeNull()
    expect(nodeDetail(view, 'prompt-audit-node-model-1')).toBeNull()
  })

  test('expands the advanced limits into three labelled groups of numeric fields', async () => {
    const user = userEvent.setup()
    const view = renderSettings()
    await screen.findByText('Enforcement policy')

    await user.click(
      screen.getByRole('button', { name: 'Advanced parameters' })
    )

    for (const id of [
      'prompt-audit-total-timeout',
      'prompt-audit-overlap',
      'prompt-audit-chunk-concurrency',
      'prompt-audit-cache-ttl',
      'prompt-audit-output-memory',
      'prompt-audit-output-limit',
      'prompt-audit-retention',
      'prompt-audit-workers',
      'prompt-audit-attempts',
      'prompt-audit-global-concurrency',
      'prompt-audit-node-concurrency',
    ]) {
      expect(nodeDetail(view, id), id).not.toBeNull()
    }
    expect(screen.getByText('Request timeouts and cache')).toBeVisible()
    expect(screen.getByText('Output buffering and retention')).toBeVisible()
    expect(screen.getByText('Queue workers and concurrency')).toBeVisible()
  })

  test('row controls reorder and remove nodes without toggling the row', async () => {
    const user = userEvent.setup()
    const view = renderSettings()
    await screen.findByText('Enforcement policy')
    // Open the first node: nothing is expanded until the operator asks.
    await user.click(screen.getByRole('button', { name: /guard-a/ }))
    await waitFor(() =>
      expect(nodeDetail(view, 'prompt-audit-node-model-0')).not.toBeNull()
    )

    // The expanded row stays expanded when its own controls are used; the
    // expansion follows the node, so after the swap it is the second row that
    // shows its detail, not the first.
    await user.click(
      screen.getAllByRole('button', { name: 'Move audit model down' })[0]
    )
    expect(nodeDetail(view, 'prompt-audit-node-model-1')).not.toBeNull()
    expect(nodeDetail(view, 'prompt-audit-node-model-0')).toBeNull()
    expect(screen.getByRole('button', { name: /guard-b/ })).toBeInTheDocument()
    // Row order really changed: guard-b moved to the first row, so its own
    // down/up buttons are enabled/disabled and the moved row has the opposite.
    expect(
      screen.getAllByRole('button', { name: 'Move audit model down' })[0]
    ).toBeEnabled()
    expect(
      screen.getAllByRole('button', { name: 'Move audit model up' })[0]
    ).toBeDisabled()
    expect(
      screen.getAllByRole('button', { name: 'Move audit model down' })[1]
    ).toBeDisabled()
    expect(
      screen.getAllByRole('button', { name: 'Move audit model up' })[1]
    ).toBeEnabled()

    // Removing row 0 drops guard-b, so the moved row is the only one left and
    // it adopts index 0 with the expansion still following it.
    await user.click(
      screen.getAllByRole('button', { name: 'Remove audit model' })[0]
    )
    await waitFor(() =>
      expect(
        screen.getAllByRole('button', { name: 'Remove audit model' })
      ).toHaveLength(1)
    )
    expect(screen.getByRole('button', { name: /guard-a/ })).toBeInTheDocument()
    expect(nodeDetail(view, 'prompt-audit-node-model-0')).not.toBeNull()
  })

  test('adding a node opens it and keeps the write-only token hidden until toggled', async () => {
    const user = userEvent.setup()
    const view = renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(screen.getByRole('button', { name: /guard-a/ }))

    expect(
      await screen.findByRole('button', { name: 'Test saved audit model' })
    ).toBeEnabled()
    expect(
      screen.getByRole('button', { name: 'Clear saved token' })
    ).toBeInTheDocument()

    const token = screen.getByLabelText('API token')
    expect(token).toHaveAttribute('type', 'password')
    // Every expanded node contributes one identically labelled toggle, so the
    // lookup has to accept a list.
    await user.click(
      screen.getAllByRole('button', { name: 'Show password' })[0]
    )
    expect(screen.getByLabelText('API token')).toHaveAttribute('type', 'text')

    await user.click(screen.getByRole('button', { name: 'Add audit model' }))
    await waitFor(() =>
      expect(
        screen.getAllByRole('button', { name: 'Remove audit model' })
      ).toHaveLength(3)
    )
    expect(nodeDetail(view, 'prompt-audit-node-model-2')).not.toBeNull()
    expect(nodeDetail(view, 'prompt-audit-node-model-0')).toBeNull()
    expect(
      await screen.findByRole('button', { name: 'Save before testing' })
    ).toBeDisabled()
  })

  // The three multi-value pickers used to be hand-rolled checkbox grids; they
  // now share the chips picker used for wordlist assignment. Guard the round
  // trip, since a broken chip control silently drops audit directions.
  test('audit directions render as removable chips and toggle through the dropdown', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')

    const chipLabels = () => {
      const chips = screen
        .getByLabelText('Audit directions')
        .closest('[data-slot="combobox-chips"]') as HTMLElement
      return [...chips.querySelectorAll('[data-slot="combobox-chip"]')].map(
        (chip) => chip.textContent
      )
    }

    // Opening the first node reveals its directions, which start as both.
    await user.click(screen.getByRole('button', { name: /guard-a/ }))
    expect(chipLabels()).toEqual(['Request input', 'Generated output'])

    // Picking an already-selected option deselects it.
    await user.click(screen.getByLabelText('Audit directions'))
    await user.click(screen.getByRole('option', { name: 'Request input' }))

    expect(chipLabels()).toEqual(['Generated output'])

    // Backspace on the empty input drops the remaining chip through the same
    // onValueChange path the chip's own remove button uses.
    await user.keyboard('{Backspace}')

    expect(chipLabels()).toEqual([])
    expect(screen.getByPlaceholderText('No directions selected')).toBeVisible()
  })

  // Every failure kind but two used to collapse into the same generic
  // sentence, so a rejected token, a redirecting base URL, and a model that
  // ignores assistant messages looked identical without the network tab.
  test('stores the whole request only through the switch, never a typed zero', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(
      screen.getByRole('button', { name: 'Advanced parameters' })
    )
    // The limit is shown as a number while a limit is in force.
    expect(
      screen.getByLabelText('Stored characters per content block')
    ).toBeInTheDocument()

    await user.click(
      screen.getByRole('switch', {
        name: 'Store all request content and model replies',
      })
    )
    // Unlimited hides the number, so no input can report 0 by being emptied.
    expect(
      screen.queryByLabelText('Stored characters per content block')
    ).not.toBeInTheDocument()

    await user.click(
      screen.getByRole('switch', {
        name: 'Store all request content and model replies',
      })
    )
    expect(
      screen.getByLabelText('Stored characters per content block')
    ).toHaveValue(65536)
  })

  test('saves the unlimited retention limit as the zero the backend reads', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(
      screen.getByRole('button', { name: 'Advanced parameters' })
    )
    await user.click(
      screen.getByRole('switch', {
        name: 'Store all request content and model replies',
      })
    )

    await user.click(await screen.findByRole('button', { name: /^Save/ }))

    await waitFor(() => {
      const put = apiMock.put.mock.calls.at(-1)
      expect(put?.[0]).toBe('/api/prompt-audit/config')
      expect(put?.[1]).toMatchObject({ full_prompt_max_runes: 0 })
    })
  })

  test('saves the PostgreSQL metadata retention period', async () => {
    const user = userEvent.setup()
    apiMock.get.mockImplementation(async (url: string) => {
      const data: Record<string, unknown> = {
        '/api/prompt-audit/config': {
          ...config,
          retention_days: 7,
        },
        '/api/prompt-audit/categories': categories,
        '/api/prompt-audit/wordlists': [],
        '/api/group/': [],
      }
      if (!(url in data)) throw new Error(`Unexpected API request: ${url}`)
      return { data: { success: true, data: data[url] } }
    })

    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(
      screen.getByRole('button', { name: 'Advanced parameters' })
    )
    const retention = screen.getByLabelText('Audit metadata retention (days)')
    expect(retention).toHaveAttribute('min', '0')
    expect(retention).toHaveAttribute('max', '3650')
    await user.clear(retention)
    await user.type(retention, '1')
    await user.click(await screen.findByRole('button', { name: /^Save/ }))

    await waitFor(() => {
      const put = apiMock.put.mock.calls.at(-1)
      expect(put?.[1]).toMatchObject({ retention_days: 1 })
    })
  })

  test('saves every corpus collection setting together', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(
      screen.getByRole('button', { name: 'Advanced parameters' })
    )
    await screen.findByText('Training corpus collection')

    await user.clear(screen.getByLabelText('Corpus directory'))
    await user.type(
      screen.getByLabelText('Corpus directory'),
      '/data/test-corpus'
    )
    await user.click(
      screen.getByLabelText('Enable training corpus collection', {
        selector: 'span',
      })
    )
    await user.click(
      screen.getByLabelText('Keep multimodal media', { selector: 'span' })
    )
    for (const [label, value] of [
      ['Media limit per item (MB)', '13'],
      ['Pack size limit (MB)', '700'],
      ['Pack age limit (hours)', '8'],
      ['Local storage hard limit (GB)', '5'],
      ['Hot pack retention (hours)', '72'],
    ]) {
      const input = screen.getByLabelText(label)
      await user.clear(input)
      await user.type(input, value)
    }

    await user.click(await screen.findByRole('button', { name: /^Save/ }))

    await waitFor(() => {
      const put = apiMock.put.mock.calls.at(-1)
      expect(put?.[1]).toMatchObject({
        corpus_enabled: true,
        corpus_dir: '/data/test-corpus',
        corpus_store_media: true,
        corpus_media_max_mb: 13,
        corpus_pack_max_mb: 700,
        corpus_pack_max_hours: 8,
        corpus_max_local_gb: 5,
        corpus_hot_retention_hours: 72,
      })
    })
  })

  test('a failed model test reports the cause the backend measured', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(screen.getByRole('button', { name: /guard-a/ }))
    apiMock.post.mockResolvedValue({
      data: {
        success: false,
        message: 'prompt audit node test failed',
        data: {
          endpoint_id: 'guard-a',
          purpose: 'classify',
          latency_ms: 251,
          safety: '',
          decision: 'pass',
          error_code: 'endpoint_http_401',
          direction: 'output',
        },
      },
    })

    await user.click(
      await screen.findByRole('button', { name: 'Test saved audit model' })
    )

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'The audit model returned HTTP 401 during the Generated output check.'
      )
    )
  })
  // One control writes two server fields: the purpose and the protocol. A node
  // switched to TypeSafe has to reach the API as a TypeSafe node carrying its
  // own thresholds, with the classification-only controls following the kind.
  test('a TypeSafe node reveals its thresholds and saves both server fields', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(screen.getByRole('button', { name: /guard-a/ }))

    // A Qwen3Guard node answers with a label, so it carries no thresholds.
    expect(screen.queryByLabelText('Block threshold')).not.toBeInTheDocument()

    await user.selectOptions(
      screen.getByLabelText('Audit model purpose'),
      'typesafe'
    )

    // The values the server would apply are shown, rather than the zero the
    // protocol reads as "use the default"; a model the operator typed is theirs
    // to keep.
    expect(screen.getByLabelText('Block threshold')).toHaveValue(0.7)
    expect(screen.getByLabelText('Review threshold')).toHaveValue(0.35)
    expect(screen.getByLabelText('Model')).toHaveValue('guard-a-model')

    await user.click(await screen.findByRole('button', { name: /^Save/ }))

    await waitFor(() => {
      const put = apiMock.put.mock.calls.at(-1)
      const body = put?.[1] as { endpoints: Record<string, unknown>[] }
      expect(body.endpoints[0]).toMatchObject({
        id: 'guard-a',
        protocol: 'typesafe',
        purpose: 'classify',
        block_threshold: 0.7,
        review_threshold: 0.35,
      })
    })
  })

  test('choosing the TypeSafe kind fills the address and model that protocol needs', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(screen.getByRole('button', { name: 'Add audit model' }))
    await screen.findByLabelText('Audit model purpose')

    // A new node starts as the Qwen3Guard the field has always assumed.
    expect(screen.getByLabelText('Model')).toHaveValue(QWEN3GUARD_DEFAULT_MODEL)
    expect(screen.getByLabelText('Base URL')).toHaveValue('')

    await user.selectOptions(
      screen.getByLabelText('Audit model purpose'),
      'typesafe'
    )

    // Both blanks belong to the form: a default model and an address nobody has
    // typed yet. A saved token is still cleared, because the destination moved.
    expect(screen.getByLabelText('Model')).toHaveValue(TYPESAFE_DEFAULT_MODEL)
    expect(screen.getByLabelText('Base URL')).toHaveValue(TYPESAFE_BASE_URL)
    expect(screen.getByLabelText('Input limit (characters)')).toHaveValue(4000)
  })

  // The review kind is a text reviewer, not a classifier, so the controls that
  // only mean something to a classifier have to leave with it.
  test('choosing the review kind drops the classification-only controls', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')
    await user.click(screen.getByRole('button', { name: /guard-a/ }))
    await user.selectOptions(
      screen.getByLabelText('Audit model purpose'),
      'typesafe'
    )
    expect(screen.getByLabelText('Audit directions')).toBeInTheDocument()

    await user.selectOptions(
      screen.getByLabelText('Audit model purpose'),
      'review'
    )

    expect(screen.queryByLabelText('Audit directions')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Block threshold')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Review threshold')).not.toBeInTheDocument()
  })

  test('choosing OpenAI Moderation fills defaults and saves attachment and image switches', async () => {
    const user = userEvent.setup()
    renderSettings()
    await screen.findByText('Enforcement policy')

    await user.click(screen.getByRole('button', { name: 'Add audit model' }))
    await screen.findByLabelText('Audit model purpose')

    await user.selectOptions(
      screen.getByLabelText('Audit model purpose'),
      'moderation'
    )

    expect(screen.getByLabelText('Model')).toHaveValue(MODERATION_DEFAULT_MODEL)
    expect(screen.getByLabelText('Base URL')).toHaveValue(MODERATION_BASE_URL)
    expect(screen.getByLabelText('Block threshold')).toHaveValue(0)
    expect(screen.getByLabelText('Review threshold')).toHaveValue(0)

    await user.click(
      screen.getByRole('switch', {
        name: 'Inspect document attachments (PDF / DOCX / text)',
      })
    )
    await user.click(
      screen.getByRole('switch', { name: 'Inspect image attachments' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Save settings' })
    )

    await waitFor(() => {
      const put = apiMock.put.mock.calls.at(-1)
      const body = put?.[1] as {
        inspect_attachments: boolean
        inspect_images: boolean
        endpoints: Record<string, unknown>[]
      }
      expect(body.inspect_attachments).toBe(false)
      expect(body.inspect_images).toBe(false)
      expect(body.endpoints.at(-1)).toMatchObject({
        protocol: 'moderation',
        purpose: 'classify',
        base_url: MODERATION_BASE_URL,
        model: MODERATION_DEFAULT_MODEL,
        block_threshold: 0,
        review_threshold: 0,
      })
    })
  })
})
