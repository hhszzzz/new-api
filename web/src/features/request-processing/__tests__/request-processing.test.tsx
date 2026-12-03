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
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import type { TaskPluginOption } from '@/features/channels/api'
import type { RequestPluginInstance } from '@/features/task-plugins/types'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
} from '@/lib/admin-permissions'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { RequestProcessing } from '..'

vi.mock('@/lib/lobe-icon', () => ({ getLobeIcon: () => null }))

const filterPlugin: TaskPluginOption = {
  key: 'request-filter',
  name: 'Request filter',
  name_i18n: { en: 'Request filter', zh: '请求过滤' },
  icon: 'text:RF',
  models: [],
  task: false,
  provider: false,
  transform: true,
  transform_hooks: ['ingress'],
  configSchema: {
    type: 'object',
    required: ['message'],
    properties: {
      message: {
        type: 'string',
        title: { en: 'Refusal message', zh: '拒绝提示' },
        default: 'Blocked by policy',
      },
      mode: {
        type: 'string',
        title: 'Action',
        enum: ['reject', 'log'],
        enumTitles: ['Refuse', 'Log only'],
        default: 'reject',
      },
      limit: { type: 'integer', title: 'Limit', examples: [10] },
      caseSensitive: {
        type: 'boolean',
        title: 'Case sensitive',
        default: true,
      },
      categories: {
        type: 'array',
        title: 'Categories',
        items: {
          type: 'string',
          title: 'Category',
          enum: ['email', 'phone'],
          enumTitles: ['Email', 'Phone'],
        },
        default: ['email'],
      },
      keywords: {
        type: 'array',
        title: 'Keywords',
        items: { type: 'string', title: 'Keyword' },
        examples: [['secret', 'password']],
      },
      rules: {
        type: 'array',
        title: 'Rules',
        items: { type: 'object', title: 'Rule' },
        examples: [[{ id: 'r1', pattern: 'x' }]],
      },
      notes: { type: 'string', title: 'Notes', format: 'textarea' },
    },
  },
}

const taskPlugin: TaskPluginOption = {
  key: 'kling',
  name: 'Kling',
  models: ['kling-v1'],
  task: true,
  provider: false,
}

let instances: RequestPluginInstance[]
let client: QueryClient

const defaultSystemOptions = [
  {
    key: 'global.protocol_policy',
    value:
      '{"version":1,"conversion":"safe","selection":"declared","request_mode":"structured","state_scope":"bridge"}',
  },
  {
    key: 'client_policy_setting.rules',
    value: '[]',
  },
  {
    key: 'client_policy_setting.group_policies',
    value: '{}',
  },
]

const defaultPromptAuditConfig = {
  config_version: 'v-test',
  scope_policies: {},
  word_filter_enabled: false,
  mode: 'blocking',
  output_mode: 'off',
  blocking_latest_turn_only: true,
  probe_block_enabled: false,
  probe_phrases: [],
  probe_semantic_enabled: false,
  probe_semantic_threshold: 0.8,
  probe_include_admins: false,
  include_admins: true,
  record_all: true,
  expand_base64: true,
  manual_wordlist_action: 'block',
  enabled_categories: [],
  controversial_block_categories: [],
  review_enabled: false,
  review_prompt: '',
  all_groups: true,
  groups: [],
  total_timeout_ms: 5000,
  chunk_overlap: 200,
  chunk_concurrency: 4,
  cache_ttl_seconds: 600,
  worker_count: 2,
  max_attempts: 4,
  retention_days: 30,
  shared_content_enabled: false,
  global_concurrency: 8,
  endpoint_concurrency: 4,
  output_max_bytes: 8 * 1024 * 1024,
  output_memory_bytes: 1024 * 1024,
  full_prompt_max_runes: 65536,
  endpoints: [],
}

const defaultRiskConfig = {
  enabled: true,
  mode: 'shadow',
  started_at: 1_700_000_000,
  ip_floor: 5,
  user_agent_floor: 4,
  session_floor: 6,
  requests_per_minute_floor: 120,
  concurrency_floor: 10,
  min_requests: 100,
  min_active_days: 3,
}

function mockCommonGet(url: string) {
  if (url === '/api/request_plugin/instances') {
    return { data: { success: true, data: { instances } } }
  }
  if (url === '/api/task_plugin_options') {
    return { data: { success: true, data: [filterPlugin, taskPlugin] } }
  }
  if (url === '/api/group/') {
    return { data: { success: true, data: ['default', 'vip', 'svip'] } }
  }
  if (url === '/api/channel/models_enabled') {
    return {
      data: {
        success: true,
        data: ['gpt-4o', 'claude-sonnet-4-5', 'gemini-2.5-flash'],
      },
    }
  }
  if (url === '/api/option/') {
    return { data: { success: true, data: defaultSystemOptions } }
  }
  if (url === '/api/channel/protocol/catalog') {
    return {
      data: {
        success: true,
        data: {
          catalog: { protocols: [{ id: 'openai', name: 'OpenAI' }] },
          defaults: {
            version: 1,
            conversion: 'safe',
            selection: 'declared',
            request_mode: 'structured',
            state_scope: 'bridge',
          },
          global_policy: {
            version: 1,
            conversion: 'safe',
            selection: 'declared',
            request_mode: 'structured',
            state_scope: 'bridge',
          },
        },
      },
    }
  }
  if (url === '/api/prompt-audit/config') {
    return { data: { success: true, data: defaultPromptAuditConfig } }
  }
  if (url === '/api/prompt-audit/categories') {
    return { data: { success: true, data: [] } }
  }
  if (url === '/api/prompt-audit/wordlists') {
    return {
      data: {
        success: true,
        data: [
          {
            id: 'manual',
            name: 'Custom wordlist',
            enabled: true,
            auto_update: false,
            action: 'block',
            status: 'ready',
            word_count: 12,
            last_success_at: 0,
            last_error: '',
            scopes: ['user'],
            source_url: '',
            content_hash: '',
          },
        ],
      },
    }
  }
  if (url === '/api/distribution-risk/config') {
    return { data: { success: true, data: defaultRiskConfig } }
  }
  return null
}

beforeEach(() => {
  instances = [
    {
      id: 'rp_aaaa1111',
      name: 'Block secrets',
      plugin: 'request-filter',
      enabled: true,
      global: true,
      groups: [],
      models: [],
      config: { message: 'No' },
    },
    {
      id: 'rp_bbbb2222',
      name: 'VIP filter',
      plugin: 'request-filter',
      enabled: false,
      global: false,
      groups: ['vip', 'svip'],
      models: ['gpt-4o', 'claude-sonnet-4-5'],
      config: {},
    },
    {
      id: 'rp_cccc3333',
      name: 'Channel filter',
      plugin: 'request-filter',
      enabled: true,
      global: false,
      groups: [],
      models: [],
      config: {},
    },
  ]
  // jsdom cannot draw the sample image of the editor's try panel.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'root',
    role: ROLE.SUPER_ADMIN,
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function mockSave() {
  return vi.spyOn(api, 'put').mockImplementation(async (_url, body) => {
    const saved = (body as { instances: RequestPluginInstance[] }).instances
    return {
      data: {
        success: true,
        data: {
          instances: saved.map((instance) => ({
            ...instance,
            id: instance.id || 'rp_new00001',
          })),
        },
      },
    }
  })
}

function renderInstances(
  language?: ReturnType<typeof createInstance>,
  initialEntry = '/request-processing'
) {
  const root = createRootRoute({ component: () => <Outlet /> })
  const wrapPage = (page: ReactNode) =>
    language ? <I18nextProvider i18n={language}>{page}</I18nextProvider> : page
  const indexRoute = createRoute({
    getParentRoute: () => root,
    path: '/request-processing',
    component: () => wrapPage(<RequestProcessing />),
  })
  const subRoutes = (
    [
      ['/request-processing/protocols', 'protocols'],
      ['/request-processing/client-policy', 'client-policy'],
      ['/request-processing/prompt-audit', 'prompt-audit'],
      ['/request-processing/wordlists', 'wordlists'],
      ['/request-processing/risk-detection', 'risk-detection'],
    ] as const
  ).map(([path, id]) =>
    createRoute({
      getParentRoute: () => root,
      path,
      component: () => wrapPage(<RequestProcessing initialBuiltin={id} />),
    })
  )
  const router = createRouter({
    routeTree: root.addChildren([indexRoute, ...subRoutes]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const rendered = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...rendered, router }
}

async function openNewInstance() {
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })
  await user.click(
    within(picker).getByRole('button', { name: /Request filter/ })
  )
  return { user, dialog: screen.getByRole('dialog') }
}

test('the page shows its title and each instance in order with its scope and plugin', async () => {
  renderInstances()
  await screen.findByText('Block secrets')

  expect(
    screen.getByRole('heading', { name: 'Request processing' })
  ).toBeVisible()

  const rows = screen.getAllByRole('row').slice(1)
  expect(
    rows.map((row) => within(row).getAllByRole('cell')[1].textContent)
  ).toEqual([
    'Block secrets',
    'VIP filter',
    'Channel filter',
    'Protocol conversion',
    'Client Policies',
    'Prompt audit',
    'Wordlists',
    'Distribution risk',
  ])
  expect(within(rows[0]).getAllByRole('cell')[2]).toHaveTextContent(
    'Request filter'
  )
  expect(within(rows[0]).getAllByRole('cell')[3]).toHaveTextContent(
    'Before the request is read'
  )
  expect(rows[0]).toHaveTextContent('All requests')
  expect(rows[1]).toHaveTextContent('vip, svip')
  expect(rows[1]).toHaveTextContent('Models: gpt-4o, claude-sonnet-4-5')
  expect(rows[0]).not.toHaveTextContent('Models:')
  expect(rows[2]).toHaveTextContent('Channels only')
  expect(
    within(rows[1]).getByRole('switch', { name: 'Enable VIP filter' })
  ).not.toBeChecked()
})

test('keeps plugin-dependent editing disabled when plugin options fail to load', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      throw new Error('plugin options unavailable')
    }
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
  renderInstances()

  expect(await screen.findByRole('alert')).toHaveTextContent(
    'plugin options unavailable'
  )
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'Edit Block secrets' })
  ).toBeDisabled()
})

test('moving an instance down saves the whole list in the new order', async () => {
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')

  expect(
    screen.getByRole('button', { name: 'Move Block secrets up' })
  ).toBeDisabled()
  await user.click(
    screen.getByRole('button', { name: 'Move Block secrets down' })
  )

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  expect(put).toHaveBeenCalledWith(
    '/api/request_plugin/instances',
    { instances: [instances[1], instances[0], instances[2]] },
    expect.anything()
  )
  await waitFor(() =>
    expect(
      within(screen.getAllByRole('row')[1]).getAllByRole('cell')[1]
    ).toHaveTextContent('VIP filter')
  )
})

test('deleting an instance after confirmation saves the list without it', async () => {
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')

  await user.click(screen.getByRole('button', { name: 'Delete VIP filter' }))
  const confirm = await screen.findByRole('alertdialog', {
    name: 'Delete instance?',
  })
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  expect(put.mock.calls[0][1]).toEqual({
    instances: [instances[0], instances[2]],
  })
})

test('adding an instance starts from the plugin cards and can go back to them', async () => {
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })

  const card = within(picker).getByRole('button', { name: /Request filter/ })
  expect(card).toHaveTextContent('3 added')
  expect(card).toHaveTextContent('Refuses the request when it fails')
  expect(within(picker).queryByRole('button', { name: /Kling/ })).toBeNull()
  await user.click(card)
  await user.click(screen.getByRole('button', { name: 'Other plugins' }))

  expect(
    await screen.findByRole('dialog', { name: 'Add request processing' })
  ).toBeVisible()
})

test('a new instance is named after its plugin and can be renamed in its title', async () => {
  const put = mockSave()
  const { user, dialog } = await openNewInstance()

  await user.click(within(dialog).getByRole('button', { name: 'Rename' }))
  const name = within(dialog).getByRole('textbox', { name: 'Name' })
  expect(name).toHaveValue('Request filter')
  await user.clear(name)
  await user.type(name, 'Block payroll{Enter}')
  expect(within(dialog).queryByRole('textbox', { name: 'Name' })).toBeNull()
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3]).toMatchObject({
    name: 'Block payroll',
    enabled: true,
    global: true,
    groups: [],
  })
})

test('a new instance renders every config field type with the schema defaults prefilled', async () => {
  const { dialog } = await openNewInstance()

  expect(
    within(dialog).getByRole('textbox', { name: 'Refusal message' })
  ).toHaveValue('Blocked by policy')
  expect(
    within(dialog).getByRole('combobox', { name: 'Action' })
  ).toHaveTextContent('Refuse')
  const limit = within(dialog).getByRole('spinbutton', { name: 'Limit' })
  expect(limit).toHaveValue(null)
  expect(limit).toHaveAttribute('placeholder', '10')
  expect(
    within(dialog).getByRole('switch', { name: 'Case sensitive' })
  ).toBeChecked()
  expect(within(dialog).getByRole('button', { name: 'Email' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(within(dialog).getByRole('button', { name: 'Phone' })).toHaveAttribute(
    'aria-pressed',
    'false'
  )
  expect(
    within(dialog).getByRole('textbox', { name: 'Keywords' })
  ).toHaveAttribute('placeholder', 'secret\npassword')
  const rules = within(dialog).getByRole('textbox', { name: 'Rules' })
  expect(rules).toHaveValue('')
  expect(within(dialog).getByText(/"pattern": "x"/)).toBeVisible()
  expect(within(dialog).getByRole('textbox', { name: 'Notes' }).tagName).toBe(
    'TEXTAREA'
  )
})

test('scope and config values reach the saved list', async () => {
  const put = mockSave()
  const { user, dialog } = await openNewInstance()

  expect(
    within(dialog).getByText('Refuses the request when it fails')
  ).toBeVisible()
  await user.click(within(dialog).getByRole('radio', { name: /Chosen groups/ }))
  await user.click(
    within(dialog).getByRole('combobox', { name: 'Select groups' })
  )
  await user.click(await screen.findByRole('option', { name: 'vip' }))
  await user.keyboard('{Escape}')
  fireEvent.change(
    within(dialog).getByRole('textbox', { name: 'Refusal message' }),
    { target: { value: 'Custom refusal' } }
  )
  fireEvent.change(within(dialog).getByRole('spinbutton', { name: 'Limit' }), {
    target: { value: '25' },
  })
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Keywords' }), {
    target: { value: 'alpha\n\n beta ' },
  })
  fireEvent.input(within(dialog).getByRole('textbox', { name: 'Rules' }), {
    target: { value: '[{"id":"r1","pattern":"a+"}]' },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved.slice(0, 3)).toEqual(instances)
  expect(saved[3]).toEqual({
    id: '',
    name: 'Request filter',
    plugin: 'request-filter',
    enabled: true,
    global: false,
    groups: ['vip'],
    models: [],
    config: {
      message: 'Custom refusal',
      mode: 'reject',
      limit: 25,
      caseSensitive: true,
      categories: ['email'],
      keywords: ['alpha', 'beta'],
      rules: [{ id: 'r1', pattern: 'a+' }],
    },
  })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

test('chosen groups need at least one group before the instance saves', async () => {
  const put = mockSave()
  const { user, dialog } = await openNewInstance()

  await user.click(within(dialog).getByRole('radio', { name: /Chosen groups/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  expect(within(dialog).getByText('Pick at least one group')).toBeVisible()
  expect(put).not.toHaveBeenCalled()
  await user.click(
    within(dialog).getByRole('radio', { name: /Channels that add it/ })
  )
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3]).toMatchObject({ global: false, groups: [] })
})

test('an instance for chosen groups opens with those groups picked', async () => {
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('VIP filter')

  await user.click(screen.getByRole('button', { name: 'Edit VIP filter' }))
  const dialog = await screen.findByRole('dialog')

  expect(
    within(dialog).getByRole('radio', { name: /Chosen groups/ })
  ).toBeChecked()
  expect(
    within(dialog).getByRole('radio', { name: /Chosen models/ })
  ).toBeChecked()
  expect(within(dialog).getByText('gpt-4o')).toBeVisible()
  expect(within(dialog).getByText('claude-sonnet-4-5')).toBeVisible()
  expect(
    within(dialog).getByRole('switch', { name: 'Enabled' })
  ).not.toBeChecked()
  expect(
    within(dialog).queryByRole('button', { name: 'Other plugins' })
  ).toBeNull()
})

test('chosen models, picked or typed in, reach the saved instance', async () => {
  const put = mockSave()
  const { user, dialog } = await openNewInstance()

  expect(
    within(dialog).getByRole('radio', { name: /All models/ })
  ).toBeChecked()
  await user.click(within(dialog).getByRole('radio', { name: /Chosen models/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(within(dialog).getByText('Pick at least one model')).toBeVisible()
  expect(put).not.toHaveBeenCalled()

  const picker = within(dialog).getByRole('combobox', {
    name: 'Select models or add custom ones',
  })
  await user.click(picker)
  await user.click(await screen.findByRole('option', { name: 'gpt-4o' }))
  await user.type(picker, 'my-model{Enter}')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3]).toMatchObject({
    global: true,
    models: ['gpt-4o', 'my-model'],
  })
})

test('switching back to all models saves an empty model list', async () => {
  instances[1] = { ...instances[1], config: { message: 'No' } }
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('VIP filter')

  await user.click(screen.getByRole('button', { name: 'Edit VIP filter' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('radio', { name: /All models/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[1]).toMatchObject({ groups: ['vip', 'svip'], models: [] })
})

test('a config the gateway rejects keeps the editor open with its message', async () => {
  vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: false,
      message: 'Rule "r1" has an invalid regular expression',
    },
  })
  const { user, dialog } = await openNewInstance()

  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  expect(
    await within(dialog).findByText(
      'Rule "r1" has an invalid regular expression'
    )
  ).toBeVisible()
  expect(screen.getByRole('dialog')).toBeVisible()
})

test('malformed JSON in a config field is reported on that field and nothing is saved', async () => {
  const put = mockSave()
  const { user, dialog } = await openNewInstance()

  fireEvent.input(within(dialog).getByRole('textbox', { name: 'Rules' }), {
    target: { value: '[{' },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  expect(within(dialog).getByRole('alert')).toHaveTextContent('Invalid JSON')
  expect(
    within(dialog).getByRole('textbox', { name: 'Rules' })
  ).toHaveAttribute('aria-invalid', 'true')
  expect(put).not.toHaveBeenCalled()
})

test('plugin names follow the interface language when the plugin has one', async () => {
  const language = createInstance()
  await language.init({
    lng: 'zh',
    fallbackLng: 'en',
    resources: { zh: { translation: {} } },
  })
  renderInstances(language)
  await screen.findByText('Block secrets')

  expect(screen.getAllByRole('row')[1]).toHaveTextContent('请求过滤')
  expect(screen.queryByText('Request filter')).toBeNull()
})

test('an instance whose plugin is disabled or removed is marked in the list', async () => {
  instances[2] = { ...instances[2], plugin: 'removed-plugin' }
  renderInstances()
  await screen.findByText('Block secrets')

  const rows = screen.getAllByRole('row').slice(1)
  expect(await within(rows[2]).findByText('Plugin disabled')).toBeVisible()
  expect(within(rows[0]).queryByText('Plugin disabled')).toBeNull()
})

test('built-in policies appear in the unified table and picker without routing or channel health', async () => {
  const user = userEvent.setup()
  const { router } = renderInstances()
  await screen.findByText('Block secrets')

  for (const title of [
    'Protocol conversion',
    'Client Policies',
    'Prompt audit',
    'Wordlists',
    'Distribution risk',
  ]) {
    expect(screen.getByRole('button', { name: title })).toBeVisible()
  }
  expect(screen.queryByText('Sessions and retries')).toBeNull()
  expect(screen.queryByText('Channel health')).toBeNull()

  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })
  expect(within(picker).queryByText('Built-in policies')).toBeNull()
  expect(within(picker).queryByText('Sessions and retries')).toBeNull()
  expect(within(picker).queryByText('Channel health')).toBeNull()

  const protocolCard = within(picker).getByRole('button', {
    name: /Protocol conversion/,
  })
  expect(protocolCard).toHaveTextContent('Built-in')
  expect(
    within(picker).getByRole('button', { name: /Prompt audit/ })
  ).toBeVisible()
  expect(
    within(picker).getByRole('button', { name: /Distribution risk/ })
  ).toBeVisible()

  await user.click(protocolCard)
  const dialog = await screen.findByRole('dialog', {
    name: /Protocol conversion/,
  })
  expect(within(dialog).getByText('Built-in')).toBeVisible()
  expect(router.state.location.pathname).toBe('/request-processing')

  await user.click(
    within(dialog).getByRole('button', { name: 'Other plugins' })
  )
  expect(
    await screen.findByRole('dialog', { name: 'Add request processing' })
  ).toBeVisible()
})

test('scoped admin only sees permitted built-in policies and skips plugin API requests', async () => {
  const getSpy = vi.spyOn(api, 'get')
  getSpy.mockClear()
  useAuthStore.getState().auth.setUser({
    id: 9,
    username: 'prompt-manager',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        [ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT]: {
          [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
        },
      },
    },
  })
  const user = userEvent.setup()
  const { router } = renderInstances()

  expect(
    await screen.findByRole('button', { name: 'Prompt audit' })
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Wordlists' })).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Protocol conversion' })
  ).toBeNull()
  expect(screen.queryByRole('button', { name: 'Distribution risk' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Dry run' })).toBeNull()
  const requestedUrls = getSpy.mock.calls.map(([url]) => url)
  expect(requestedUrls).toEqual(
    expect.arrayContaining([
      '/api/prompt-audit/config',
      '/api/prompt-audit/wordlists',
    ])
  )
  expect(requestedUrls).not.toContain('/api/request_plugin/instances')
  expect(requestedUrls).not.toContain('/api/task_plugin_options')
  expect(requestedUrls).not.toContain('/api/option/')
  expect(requestedUrls).not.toContain('/api/distribution-risk/config')

  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })
  expect(
    within(picker).queryByRole('button', { name: /Request filter/ })
  ).toBeNull()
  await user.click(within(picker).getByRole('button', { name: /Prompt audit/ }))
  await screen.findByRole('dialog', { name: /Prompt audit/ })
  expect(router.state.location.pathname).toBe('/request-processing')
})

test('built-in policy opens in modal from table row without back button and closes on save', async () => {
  const user = userEvent.setup()
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/distribution-risk/config') {
      return {
        data: {
          success: true,
          data: {
            ...defaultRiskConfig,
            ...(body as Partial<typeof defaultRiskConfig>),
          },
        },
      }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })
  renderInstances()
  await screen.findByText('Block secrets')

  await user.click(screen.getByRole('button', { name: 'Distribution risk' }))
  const dialog = await screen.findByRole('dialog', {
    name: /Distribution risk/,
  })
  expect(
    within(dialog).queryByRole('button', { name: 'Other plugins' })
  ).toBeNull()
  const footerSwitch = await within(dialog).findByRole('switch', {
    name: 'Enable distribution risk detection',
  })
  expect(footerSwitch).toBeChecked()
  await user.click(footerSwitch)
  expect(footerSwitch).not.toBeChecked()

  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeVisible()
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith(
      '/api/distribution-risk/config',
      expect.objectContaining({ enabled: false })
    )
  )
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: /Distribution risk/ })
    ).toBeNull()
  )
})

test('direct built-in policy route opens modal and returns to index on cancel', async () => {
  const user = userEvent.setup()
  const { router } = renderInstances(undefined, '/request-processing/protocols')

  const dialog = await screen.findByRole('dialog', {
    name: /Protocol conversion/,
  })
  expect(
    within(dialog).queryByRole('button', { name: 'Other plugins' })
  ).toBeNull()
  expect(
    await within(dialog).findByRole('switch', {
      name: 'Cross-protocol conversion',
    })
  ).toBeChecked()

  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(router.state.location.pathname).toBe('/request-processing')
  )
  expect(
    screen.queryByRole('dialog', { name: /Protocol conversion/ })
  ).toBeNull()
})

test('built-in rows render switches, stage labels, accurate scopes, and toggle inline', async () => {
  const user = userEvent.setup()
  let currentPromptAuditConfig = {
    ...defaultPromptAuditConfig,
    all_groups: false,
    groups: [] as string[],
    endpoints: [
      {
        id: 'primary',
        name: 'Guard',
        base_url: 'https://guard.example.com',
        model: 'qwen3guard',
        timeout_ms: 5000,
        input_limit: 8192,
        concurrency: 2,
        enabled: true,
        has_token: true,
        purpose: 'classify',
        directions: ['input'],
      },
    ],
  }
  let currentRiskConfig = { ...defaultRiskConfig }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/prompt-audit/config') {
      return { data: { success: true, data: currentPromptAuditConfig } }
    }
    if (url === '/api/distribution-risk/config') {
      return { data: { success: true, data: currentRiskConfig } }
    }
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/option/') {
      return { data: { success: true, message: '' } }
    }
    if (url === '/api/prompt-audit/config') {
      currentPromptAuditConfig = {
        ...currentPromptAuditConfig,
        ...(body as Partial<typeof currentPromptAuditConfig>),
      }
      return { data: { success: true, data: currentPromptAuditConfig } }
    }
    if (url === '/api/distribution-risk/config') {
      currentRiskConfig = {
        ...currentRiskConfig,
        ...(body as Partial<typeof currentRiskConfig>),
      }
      return { data: { success: true, data: currentRiskConfig } }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })

  renderInstances()
  await screen.findByText('Block secrets')

  const rows = screen.getAllByRole('row').slice(1)
  const protocolsRow = rows[3]
  const clientPolicyRow = rows[4]
  const promptAuditRow = rows[5]
  const wordlistsRow = rows[6]
  const riskRow = rows[7]

  // Source column separates Built-in from execution stage in Stage column.
  expect(within(protocolsRow).getAllByRole('cell')[0]).toHaveTextContent('—')
  expect(within(protocolsRow).getAllByRole('cell')[2]).toHaveTextContent(
    'Built-in'
  )
  expect(within(protocolsRow).getAllByRole('cell')[3]).toHaveTextContent(
    'Before format conversion'
  )
  expect(within(promptAuditRow).getAllByRole('cell')[3]).toHaveTextContent(
    'Before the request is read · Reply check'
  )
  // Accurate scopes for unrestricted client policies and empty prompt audit groups.
  expect(within(clientPolicyRow).getAllByRole('cell')[4]).toHaveTextContent(
    'Unrestricted'
  )
  expect(within(promptAuditRow).getAllByRole('cell')[4]).toHaveTextContent(
    'None'
  )

  const protocolSwitch = within(protocolsRow).getByRole('switch', {
    name: 'Enable Protocol conversion',
  })
  const clientSwitch = within(clientPolicyRow).getByRole('switch', {
    name: 'Enable Client Policies',
  })
  const auditSwitch = within(promptAuditRow).getByRole('switch', {
    name: 'Enable Prompt audit',
  })
  const wordlistsSwitch = within(wordlistsRow).getByRole('switch', {
    name: 'Enable Wordlists',
  })
  const riskSwitch = within(riskRow).getByRole('switch', {
    name: 'Enable Distribution risk',
  })

  expect(protocolSwitch).toBeChecked()
  expect(clientSwitch).toBeChecked()
  expect(auditSwitch).toBeChecked()
  expect(wordlistsSwitch).not.toBeChecked()
  expect(riskSwitch).toBeChecked()

  await user.click(protocolSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/option/', {
      key: 'global.protocol_policy',
      value:
        '{"version":1,"conversion":"native_only","selection":"declared","request_mode":"structured","state_scope":"bridge"}',
    })
  )

  await user.click(clientSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/option/', {
      key: 'client_policy_setting.enabled',
      value: 'false',
    })
  )

  await user.click(auditSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/prompt-audit/config', {
      mode: 'off',
      output_mode: 'off',
    })
  )

  await user.click(wordlistsSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/prompt-audit/config', {
      word_filter_enabled: true,
    })
  )

  await user.click(riskSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/distribution-risk/config', {
      enabled: false,
    })
  )
})

test('re-enables prompt audit with its persisted modes after a page reload', async () => {
  const persistedConfig = {
    ...defaultPromptAuditConfig,
    mode: 'off',
    output_mode: 'off',
    resume_mode: 'blocking',
    resume_output_mode: 'blocking',
    endpoints: [
      {
        id: 'primary',
        name: 'Guard',
        base_url: 'https://guard.example.com',
        model: 'qwen3guard',
        timeout_ms: 5000,
        input_limit: 8192,
        concurrency: 2,
        enabled: true,
        has_token: true,
        purpose: 'classify',
        protocol: 'qwen3guard',
        directions: ['input', 'output'],
      },
    ],
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/prompt-audit/config') {
      return { data: { success: true, data: persistedConfig } }
    }
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/prompt-audit/config') {
      return {
        data: {
          success: true,
          data: { ...persistedConfig, ...(body as object) },
        },
      }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })

  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')

  const auditSwitch = screen.getByRole('switch', {
    name: 'Enable Prompt audit',
  })
  expect(auditSwitch).not.toBeChecked()
  await user.click(auditSwitch)

  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/prompt-audit/config', {
      mode: 'blocking',
      output_mode: 'blocking',
    })
  )
})

test('enabling prompt audit without an enabled audit model opens the configuration modal instead of failing', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/prompt-audit/config') {
      return {
        data: {
          success: true,
          data: {
            ...defaultPromptAuditConfig,
            mode: 'off',
            output_mode: 'off',
            endpoints: [],
          },
        },
      }
    }
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
  const putSpy = vi.spyOn(api, 'put')

  renderInstances()
  await screen.findByText('Block secrets')

  const auditSwitch = screen.getByRole('switch', {
    name: 'Enable Prompt audit',
  })
  expect(auditSwitch).not.toBeChecked()
  expect(
    within(auditSwitch.closest('tr') as HTMLElement).getByText('Recording')
  ).toBeVisible()
  await user.click(auditSwitch)

  expect(
    await screen.findByRole('dialog', { name: /Prompt audit/ })
  ).toBeVisible()
  expect(putSpy).not.toHaveBeenCalled()
})

test('prompt audit dialog keeps wordlist toggle out of scopes, opens advanced directly, and omits word_filter_enabled on save', async () => {
  const user = userEvent.setup()
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url) => {
    if (url === '/api/prompt-audit/config') {
      return {
        data: {
          success: true,
          data: {
            ...defaultPromptAuditConfig,
            mode: 'off',
            output_mode: 'off',
          },
        },
      }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })

  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Prompt audit' }))

  const dialog = await screen.findByRole('dialog', { name: /Prompt audit/ })
  const footerSwitch = await within(dialog).findByRole('switch', {
    name: 'Enable Prompt audit',
  })
  expect(footerSwitch).toBeChecked()
  await user.click(footerSwitch)
  expect(footerSwitch).not.toBeChecked()

  await user.click(
    within(dialog).getByRole('tab', { name: 'Inspection rules by source' })
  )
  expect(
    within(dialog).queryByRole('switch', { name: 'Enable wordlist filtering' })
  ).toBeNull()
  expect(
    await within(dialog).findByText(
      /Wordlist filtering is currently disabled in Wordlists/
    )
  ).toBeVisible()

  await user.click(
    within(dialog).getByRole('tab', { name: 'Advanced parameters' })
  )
  expect(
    await within(dialog).findByText('Request timeouts and cache')
  ).toBeVisible()

  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(putSpy).toHaveBeenCalled())
  const putBody = putSpy.mock.calls[0]?.[1] as Record<string, unknown>
  expect(putBody.mode).toBe('off')
  expect(putBody.output_mode).toBe('off')
  expect(putBody).not.toHaveProperty('word_filter_enabled')
  await waitFor(() =>
    expect(screen.queryByRole('dialog', { name: /Prompt audit/ })).toBeNull()
  )
})

test('settings dialog restores persisted blocking modes after loading with audit off', async () => {
  const persistedConfig = {
    ...defaultPromptAuditConfig,
    mode: 'off',
    output_mode: 'off',
    resume_mode: 'blocking',
    resume_output_mode: 'blocking',
    endpoints: [
      {
        id: 'primary',
        name: 'Guard',
        base_url: 'https://guard.example.com',
        model: 'qwen3guard',
        timeout_ms: 5000,
        input_limit: 8192,
        concurrency: 2,
        enabled: true,
        has_token: true,
        purpose: 'classify',
        protocol: 'qwen3guard',
        directions: ['input', 'output'],
      },
    ],
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/prompt-audit/config') {
      return { data: { success: true, data: persistedConfig } }
    }
    const matched = mockCommonGet(url)
    if (matched) return matched
    throw new Error(`Unexpected GET ${url}`)
  })
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/prompt-audit/config') {
      return {
        data: {
          success: true,
          data: { ...persistedConfig, ...(body as object) },
        },
      }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })

  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Prompt audit' }))

  const dialog = await screen.findByRole('dialog', { name: /Prompt audit/ })
  const auditSwitch = await within(dialog).findByRole('switch', {
    name: 'Enable Prompt audit',
  })
  expect(auditSwitch).not.toBeChecked()
  await user.click(auditSwitch)
  expect(auditSwitch).toBeChecked()
  const saveButton = within(dialog).getByRole('button', { name: 'Save' })
  await waitFor(() => expect(saveButton).toBeEnabled())
  await user.click(saveButton)

  await waitFor(() => expect(putSpy).toHaveBeenCalledOnce())
  const putBody = putSpy.mock.calls[0]?.[1] as Record<string, unknown>
  expect(putBody).toMatchObject({
    mode: 'blocking',
    output_mode: 'blocking',
    resume_mode: 'blocking',
    resume_output_mode: 'blocking',
  })
})

test('wordlists dialog places enabled switch in footer and import button beside tabs', async () => {
  const user = userEvent.setup()
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/prompt-audit/config') {
      return {
        data: {
          success: true,
          data: {
            ...defaultPromptAuditConfig,
            ...(body as Partial<typeof defaultPromptAuditConfig>),
          },
        },
      }
    }
    throw new Error(`Unexpected PUT ${url}`)
  })

  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Wordlists' }))

  const dialog = await screen.findByRole('dialog', { name: /Wordlists/ })
  const footerSwitch = await within(dialog).findByRole('switch', {
    name: 'Enable wordlist filtering',
  })
  expect(footerSwitch).not.toBeChecked()
  expect(
    within(dialog).getByRole('button', { name: 'Import wordlist' })
  ).toBeVisible()
  expect(
    within(dialog).getAllByRole('button', { name: 'Close' }).length
  ).toBeGreaterThanOrEqual(1)

  await user.click(footerSwitch)
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith('/api/prompt-audit/config', {
      word_filter_enabled: true,
    })
  )
})

test('clicking a plugin instance name opens its editor modal', async () => {
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')

  await user.click(screen.getByRole('button', { name: 'VIP filter' }))
  expect(await screen.findByRole('dialog')).toBeVisible()
})

test('hides plugin ordering copy for scoped admins without plugin management access', async () => {
  useAuthStore.getState().auth.setUser({
    id: 9,
    username: 'prompt-manager',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        [ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT]: {
          [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
        },
      },
    },
  })
  renderInstances()
  await screen.findByRole('button', { name: 'Prompt audit' })

  expect(screen.queryByText(/Instances run from top to bottom/)).toBeNull()
})
const scopedPlugin: TaskPluginOption = {
  key: 'scoped-filter',
  name: 'Scoped filter',
  icon: 'text:SF',
  models: [],
  transform: true,
  scope: { models: ['gpt-4o', 'claude-sonnet-4-5'], channelTypes: [1, 14] },
}

function mockPluginsWithScope(plugin: TaskPluginOption) {
  const get = vi.mocked(api.get)
  const original = get.getMockImplementation()
  get.mockImplementation(async (url, config) => {
    if (url === '/api/task_plugin_options') {
      return { data: { success: true, data: [filterPlugin, plugin] } }
    }
    if (!original) throw new Error(`Unexpected GET ${url}`)
    return original(url, config)
  })
}

test('a plugin with a suggested scope starts on it and saves the scope it shows', async () => {
  mockPluginsWithScope(scopedPlugin)
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })
  await user.click(
    within(picker).getByRole('button', { name: /Scoped filter/ })
  )
  const dialog = screen.getByRole('dialog')

  expect(
    within(dialog).getByRole('radio', { name: /Where the plugin suggests/ })
  ).toBeChecked()
  expect(dialog).toHaveTextContent('OpenAI')
  expect(dialog).toHaveTextContent('Anthropic')
  expect(dialog).toHaveTextContent('claude-sonnet-4-5')
  // The plugin's scope names the models; the model choice is hidden.
  expect(
    within(dialog).queryByRole('radio', { name: /Chosen models/ })
  ).toBeNull()
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3]).toMatchObject({
    plugin: 'scoped-filter',
    global: false,
    groups: [],
    models: [],
    plugin_scope: {
      models: ['gpt-4o', 'claude-sonnet-4-5'],
      channel_types: [1, 14],
    },
  })
})

test('choosing another place for a scoped plugin saves no plugin scope', async () => {
  mockPluginsWithScope(scopedPlugin)
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Block secrets')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  const picker = await screen.findByRole('dialog', {
    name: 'Add request processing',
  })
  await user.click(
    within(picker).getByRole('button', { name: /Scoped filter/ })
  )
  const dialog = screen.getByRole('dialog')
  await user.click(within(dialog).getByRole('radio', { name: /All requests/ }))
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3]).toMatchObject({ plugin: 'scoped-filter', global: true })
  expect(saved[3].plugin_scope).toBeUndefined()
})

test('a plugin that changed its scope is marked and its review saves the new scope', async () => {
  mockPluginsWithScope(scopedPlugin)
  instances.push({
    id: 'rp_dddd4444',
    name: 'Scoped',
    plugin: 'scoped-filter',
    enabled: true,
    global: false,
    groups: [],
    models: [],
    config: {},
    plugin_scope: { models: ['gpt-4o'], channel_types: [1] },
  })
  const put = mockSave()
  const user = userEvent.setup()
  renderInstances()
  await screen.findByText('Scoped')

  const rows = screen.getAllByRole('row').slice(1)
  expect(rows[3]).toHaveTextContent('Where the plugin suggests')
  expect(
    within(rows[3]).getByText('Plugin changed where it runs')
  ).toBeVisible()
  // An instance whose plugin did not change shows no mark.
  expect(within(rows[0]).queryByText('Plugin changed where it runs')).toBeNull()

  await user.click(within(rows[3]).getByRole('button', { name: /Review/ }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent(
    'The plugin changed where it runs. Saving confirms the new range.'
  )
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  const saved = (put.mock.calls[0][1] as { instances: RequestPluginInstance[] })
    .instances
  expect(saved[3].plugin_scope).toEqual({
    models: ['gpt-4o', 'claude-sonnet-4-5'],
    channel_types: [1, 14],
  })
})
