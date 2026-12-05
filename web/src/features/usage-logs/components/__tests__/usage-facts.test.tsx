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
import { render, screen, within } from '@testing-library/react'
import i18next from 'i18next'
import { afterEach, beforeAll, describe, expect, test } from 'vitest'

import type { UsageLog } from '../../data/schema'
import type { LogOtherData } from '../../types'
import { DetailsDialog } from '../dialogs/details-dialog'

const i18nKeys = {
  'Log Details': 'Log Details',
  Consume: 'Consume',
  'Billing Details': 'Billing Details',
  'Billing Mode': 'Billing Mode',
  'Per-token': 'Per-token',
  'Per-token dynamic billing': 'Per-token dynamic billing',
  'Dynamic Pricing': 'Dynamic Pricing',
  'Matched Tier': 'Matched Tier',
  'Group Ratio': 'Group Ratio',
  'Total Cost': 'Total Cost',
  'Usage parameters': 'Usage parameters',
  Input: 'Input',
  Output: 'Output',
  'Peak hours': 'Peak hours',
  'Idle hours': 'Idle hours',
  '{{tier}} multiplier': '{{tier}} multiplier',
}

function makeLog(other: LogOtherData): UsageLog {
  return {
    id: 1,
    user_id: 1,
    created_at: 1,
    type: 2,
    content: '',
    username: 'user',
    token_name: 'token',
    model_name: 'wan2.5-i2v-preview',
    quota: 5000,
    prompt_tokens: 0,
    completion_tokens: 0,
    use_time: 0,
    is_stream: false,
    channel: 1,
    channel_name: '',
    token_id: 1,
    group: 'default',
    ip: '',
    other: JSON.stringify(other),
    request_id: 'req-1',
    upstream_request_id: '',
  }
}

function renderDetails(
  other: LogOtherData,
  promptTokens = 0,
  canViewModelRoute = false
): QueryClient {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const freshAt = Date.now() + 60_000
  queryClient.setQueryData(['status'], {}, { updatedAt: freshAt })
  queryClient.setQueryData(
    ['pricing'],
    { data: [], vendors: [] },
    { updatedAt: freshAt }
  )

  render(
    <QueryClientProvider client={queryClient}>
      <DetailsDialog
        log={{ ...makeLog(other), prompt_tokens: promptTokens }}
        isAdminView={false}
        isRoot={false}
        canViewModelRoute={canViewModelRoute}
        open
        onOpenChange={() => undefined}
      />
    </QueryClientProvider>
  )
  return queryClient
}

function rowValue(label: string): string | null {
  const values = screen
    .getAllByText(label)
    .filter(
      (element) =>
        element.tagName === 'SPAN' &&
        element.nextElementSibling?.tagName === 'SPAN'
    )
    .map((element) => element.nextElementSibling?.textContent ?? '')
  return values.find((value) => value.startsWith('$')) ?? values[0] ?? null
}

test.each([true, false])(
  'gates recorded response models by routing permission (%s)',
  (canView) => {
    const queryClient = renderDetails(
      {
        response_model: {
          requested_model: 'requested-model',
          upstream_model: 'mapped-model',
          returned_model: 'unexpected-model',
        },
      },
      0,
      canView
    )
    if (!canView) {
      expect(
        screen.queryByText('Response model: unexpected-model')
      ).not.toBeInTheDocument()
      expect(screen.queryByText('mapped-model')).not.toBeInTheDocument()
      queryClient.clear()
      return
    }
    expect(screen.getByText('Response model: unexpected-model')).toBeVisible()
    expect(rowValue('Request Model')).toBe('requested-model')
    expect(rowValue('Upstream Model')).toBe('mapped-model')
    expect(screen.getByText('unexpected-model')).toBeVisible()
    queryClient.clear()
  }
)

test('splits OpenAI cache writes into 30-minute and 12-hour rows with their prices', () => {
  const queryClient = renderDetails(
    {
      model_ratio: 5,
      completion_ratio: 4,
      group_ratio: 1,
      cache_tokens: 2000,
      cache_ratio: 0.1,
      cache_creation_tokens: 1500,
      cache_creation_ratio: 1.25,
      cache_creation_tokens_12h: 1000,
      cache_creation_ratio_12h: 2.5,
    },
    4000
  )
  // Input shows 4000 - 2000 read - 1500 write; the cache rows keep their own
  // counts, so 500 now appears only as the 30-minute write.
  const tokenRows = within(
    screen.getByText('Token Breakdown').parentElement as HTMLElement
  )
  expect(
    tokenRows.getByText('Input Tokens').nextElementSibling
  ).toHaveTextContent('500')
  expect(
    tokenRows.getByText('Cache Write (30m)').nextElementSibling
  ).toHaveTextContent('500')
  expect(screen.getByText('1,000').previousElementSibling).toHaveTextContent(
    'Cache Write (12h)'
  )
  expect(screen.queryByText('Cache Write')).toBeNull()
  expect(screen.getByText('$12.5/M').previousElementSibling).toHaveTextContent(
    'Cache Write (30m)'
  )
  expect(screen.getByText('$25/M').previousElementSibling).toHaveTextContent(
    'Cache Write (12h)'
  )
  queryClient.clear()
})

test('keeps one cache write row and no cache prices for OpenAI logs without 12-hour writes', () => {
  const queryClient = renderDetails(
    {
      model_ratio: 5,
      completion_ratio: 4,
      group_ratio: 1,
      cache_tokens: 2000,
      cache_ratio: 0.1,
      cache_creation_tokens: 1500,
      cache_creation_ratio: 1.25,
    },
    4000
  )
  expect(rowValue('Cache Write')).toBe('1,500')
  expect(screen.queryByText('Cache Write (30m)')).toBeNull()
  expect(screen.queryByText('Cache Creation (30m)')).toBeNull()
  expect(screen.queryByText('Cache Creation')).toBeNull()
  queryClient.clear()
})

test('shows matching GPT cache duration labels in billing details and the tier table', () => {
  const queryClient = renderDetails(
    {
      billing_mode: 'tiered_expr',
      expr_b64: btoa(
        'tier("base", p * 4 + c * 20 + cr * 0.4 + cc * 5 + cc12h * 10)'
      ),
      matched_tier: 'base',
      cache_tokens: 1418,
      cache_creation_tokens: 2133,
      billing_tokens: { p: 3, c: 972, cr: 1418, cc: 2133, cc12h: 0 },
      group_ratio: 1,
    },
    3554
  )
  expect(
    screen.getByRole('columnheader', { name: 'Cache Write (30m)' })
  ).toBeVisible()
  expect(
    screen.getByRole('columnheader', { name: 'Cache Write (12h)' })
  ).toBeVisible()
  expect(screen.getByText('$5/M').previousElementSibling).toHaveTextContent(
    'Cache Write (30m)'
  )
  expect(screen.getByText('$10/M').previousElementSibling).toHaveTextContent(
    'Cache Write (12h)'
  )
  const billable = within(
    screen.getByRole('group', { name: 'Billable token breakdown' })
  )
  expect(
    billable.getByText('Cache Write (30m)').nextElementSibling
  ).toHaveTextContent('2,133')
  expect(billable.queryByText('Cache Write')).not.toBeInTheDocument()
  queryClient.clear()
})

test('shows explicitly free cache writes as zero in the tier table', () => {
  const queryClient = renderDetails(
    {
      billing_mode: 'tiered_expr',
      expr_b64: btoa('tier("base", p * 4 + c * 20 + cc * 0 + cc12h * 0)'),
      matched_tier: 'base',
      cache_creation_tokens: 100,
    },
    200
  )
  const table = within(screen.getByRole('table'))
  expect(
    table.getByRole('columnheader', { name: 'Cache Write (30m)' })
  ).toBeVisible()
  expect(
    table.getByRole('columnheader', { name: 'Cache Write (12h)' })
  ).toBeVisible()
  expect(table.getAllByRole('cell').slice(-2)).toEqual([
    expect.objectContaining({ textContent: '$0.0000' }),
    expect.objectContaining({ textContent: '$0.0000' }),
  ])
  queryClient.clear()
})

describe('usage facts billing details', () => {
  test('shows the settled image count and a per-image price', () => {
    const queryClient = renderDetails({
      billing_mode: 'tiered_expr',
      expr_b64: btoa('tier("image", fixed(0.04)) * image_count'),
      billing_unit: 'request',
      fixed_price: 0.04,
      image_count: 2,
      matched_tier: 'image',
    })
    expect(
      screen.getByText('Billable image count').parentElement
    ).toHaveTextContent('2')
    expect(screen.getAllByText(/\/image/).length).toBeGreaterThan(0)
    queryClient.clear()
  })
  const queryClients: QueryClient[] = []

  test('shows actual billable image and cache tokens while retaining the aggregate cache count', () => {
    queryClients.push(
      renderDetails(
        {
          billing_mode: 'tiered_expr',
          expr_b64: btoa(
            'tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)'
          ),
          matched_tier: 'standard',
          cache_tokens: 300,
          image_cache_tokens: 200,
          billing_tokens: { p: 300, cr: 100, img: 400, img_cr: 200, c: 100 },
        },
        1000
      )
    )
    const billable = within(
      screen.getByRole('group', { name: 'Billable token breakdown' })
    )
    expect(
      billable.getByText('Image Cache').nextElementSibling
    ).toHaveTextContent('200')
    expect(
      billable.getByText('Cache Read').nextElementSibling
    ).toHaveTextContent('100')
    expect(billable.getByText('Image In').nextElementSibling).toHaveTextContent(
      '400'
    )
    // Input Tokens shows the non-cached part of the cache-inclusive prompt:
    // 1000 prompt - 300 cache read, so it never overlaps the cache rows.
    expect(
      screen.getByText('Input Tokens').nextElementSibling
    ).toHaveTextContent('700')
    expect(
      screen
        .getAllByText('Cache Read')
        .some((label) => label.nextElementSibling?.textContent === '300')
    ).toBe(true)
  })

  test('keeps an Anthropic prompt that already excludes the cache', () => {
    queryClients.push(
      renderDetails(
        {
          // An Anthropic log reports input_tokens without its cache read.
          cache_tokens: 94592,
        },
        16492
      )
    )

    // A cache-exclusive prompt is smaller than its cache read, so it stays.
    expect(
      screen.getByText('Input Tokens').nextElementSibling
    ).toHaveTextContent('16,492')
  })

  test('aligns the response model warning inside the model grid', () => {
    queryClients.push(
      renderDetails(
        {
          response_model: {
            requested_model: 'deepseek-v4.1-flash-1017',
            upstream_model: 'deepseek/deepseek-v4.1-flash',
            returned_model: 'deepseek-v4.1-flash-dedicated',
          },
        },
        0,
        true
      )
    )

    const warning = screen.getByText(
      'Response model: deepseek-v4.1-flash-dedicated'
    )
    // The warning is a grid cell of the model rows, not a pill above them.
    expect(warning.closest('[data-slot="response-model-grid"]')).not.toBeNull()
    expect(warning.closest('[data-slot="status-badge"]')).toBeNull()
    const grid = warning.closest('[data-slot="response-model-grid"]')
    expect(
      within(grid as HTMLElement).getByText('Response Model')
    ).toBeVisible()
  })

  beforeAll(() => {
    i18next.addResourceBundle('en', 'translation', i18nKeys)
  })

  afterEach(() => {
    for (const queryClient of queryClients) {
      queryClient.clear()
    }
    queryClients.length = 0
  })

  test('renders one raw-key row per usage fact before total cost', () => {
    const expression = 'tier("720P", u("seconds") * 5)'
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        billing_mode: 'tiered_expr',
        expr_b64: Buffer.from(expression, 'utf8').toString('base64'),
        matched_tier: '720P',
        usage_facts: {
          resolution: '720P',
          seconds: 5,
        },
      })
    )

    expect(screen.getByText('Usage parameters')).toBeInTheDocument()
    expect(rowValue('resolution')).toBe('720P')
    expect(rowValue('seconds')).toBe('5')
    expect(rowValue('Billing Mode')).toBe('Per-token dynamic billing')

    const usageHeader = screen.getByText('Usage parameters')
    const totalCost = screen.getByText('Total Cost')
    expect(
      usageHeader.compareDocumentPosition(totalCost) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  test('does not render usage parameter rows when usage_facts is absent', () => {
    queryClients.push(
      renderDetails({
        group_ratio: 1,
      })
    )

    expect(screen.queryByText('Usage parameters')).toBeNull()
    expect(screen.queryByText('resolution')).toBeNull()
    expect(screen.queryByText('seconds')).toBeNull()
    expect(screen.getByText('Total Cost')).toBeInTheDocument()
  })

  test('does not render usage parameter rows when usage_facts is empty', () => {
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        usage_facts: {},
      })
    )

    expect(screen.queryByText('Usage parameters')).toBeNull()
    expect(screen.queryByText('resolution')).toBeNull()
    expect(screen.queryByText('seconds')).toBeNull()
    expect(screen.getByText('Total Cost')).toBeInTheDocument()
  })

  test('states the clock multiplier a time-priced log was billed at', () => {
    const expression =
      'hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 18 ? tier("peak", p * 6 + c * 24) : tier("off_peak", p * 3 + c * 12)'
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        billing_mode: 'tiered_expr',
        expr_b64: Buffer.from(expression, 'utf8').toString('base64'),
        matched_tier: 'peak',
      })
    )

    // Settlement stores only the matched tier's prices, so the peak markup the
    // clock added must be restated from the expression the log was billed on.
    expect(rowValue('Input')).toBe('$6/M')
    expect(rowValue('Output')).toBe('$24/M')
    expect(rowValue('Peak hours multiplier')).toBe('2x')
    expect(rowValue('Group Ratio')).toBe('1.0000x')
  })

  test('states the idle multiplier when the log was billed off peak', () => {
    const expression =
      'hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 18 ? tier("peak", p * 6 + c * 24) : tier("off_peak", p * 3 + c * 12)'
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        billing_mode: 'tiered_expr',
        expr_b64: Buffer.from(expression, 'utf8').toString('base64'),
        matched_tier: 'off_peak',
      })
    )

    // Off-peak is the standard price the schedule falls back to, so it bills
    // at the reference 1x rather than a discount against the peak window.
    expect(rowValue('Idle hours multiplier')).toBe('1x')
  })

  test('names each ratio when the branches mark up the variables differently', () => {
    const expression =
      'hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 18 ? tier("peak", p * 8 + c * 3) : tier("off_peak", p * 4 + c * 2)'
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        billing_mode: 'tiered_expr',
        expr_b64: Buffer.from(expression, 'utf8').toString('base64'),
        matched_tier: 'peak',
      })
    )

    // A single number would misstate whichever price it did not describe.
    expect(rowValue('Peak hours multiplier')).toBe('Input 2x · Output 1.5x')
  })

  test('omits the clock multiplier for a tier chain that never changes with the clock', () => {
    const expression =
      'len <= 272000 ? tier("standard", p * 10) : tier("long_context", p * 20)'
    queryClients.push(
      renderDetails({
        group_ratio: 1,
        billing_mode: 'tiered_expr',
        expr_b64: Buffer.from(expression, 'utf8').toString('base64'),
        matched_tier: 'standard',
      })
    )

    expect(rowValue('Input')).toBe('$10/M')
    expect(screen.queryByText(/multiplier/)).toBeNull()
  })
})
