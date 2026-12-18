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

import type { ModelStatusModel } from '@/features/performance-metrics/status-types'

import type { PricingModel } from '../../types'
import { ModelDetailsPerformance } from '../model-details-performance'

vi.mock('@tanstack/react-query', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-query')>()),
  useQuery: () => ({
    data: undefined,
    isError: false,
    isPending: false,
    isSuccess: false,
  }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      key.replaceAll(/{{(\w+)}}/g, (_match, name: string) =>
        String(values?.[name] ?? '')
      ),
    i18n: { language: 'en', resolvedLanguage: 'en' },
  }),
}))

vi.mock('@visactor/react-vchart', () => ({
  VChart: (props: {
    spec: { tooltip: { mark: { content: { key: string }[] } } }
  }) => (
    <div data-testid='uptime-tooltip-fields'>
      {props.spec.tooltip.mark.content.map((item) => item.key).join(', ')}
    </div>
  ),
}))

vi.mock('@/lib/use-chart-theme', () => ({
  useChartTheme: () => ({ resolvedTheme: 'light', themeReady: true }),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: { auth: { user: null } }) => unknown) =>
    select({ auth: { user: null } }),
}))

vi.mock('@/components/group-badge', () => ({
  GroupBadge: (props: { group?: string | null }) => <span>{props.group}</span>,
}))

const model: PricingModel = {
  id: 1,
  model_name: 'gpt-example',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 1,
  enable_groups: ['default'],
}

const generatedAt = 1_700_000_000

const status: ModelStatusModel = {
  model_name: model.model_name,
  vendor: 'OpenAI',
  icon: '',
  request_count: 20,
  success_count: 18,
  success_rate: 90,
  avg_ttft_ms: null,
  avg_latency_ms: null,
  avg_tps: null,
  cache_hit_rate: null,
  status: 'degraded',
  timeline: [
    {
      ts: generatedAt - 60 * 60,
      status: 'failed',
      request_count: 3,
      success_count: 0,
      success_rate: 0,
      avg_ttft_ms: null,
      avg_latency_ms: null,
      avg_tps: null,
      cache_hit_rate: null,
    },
    {
      ts: generatedAt,
      status: 'degraded',
      request_count: 5,
      success_count: 4,
      success_rate: 80,
      avg_ttft_ms: null,
      avg_latency_ms: null,
      avg_tps: null,
      cache_hit_rate: null,
    },
  ],
}

afterEach(() => {
  cleanup()
})

test('reports affected hours and only supported uptime tooltip facts', () => {
  render(
    <ModelDetailsPerformance
      model={model}
      status={status}
      generatedAt={generatedAt}
      selectedGroup='default'
    />
  )

  expect(
    screen.getByText('2 affected hours in the last 24 hours')
  ).toBeInTheDocument()
  expect(screen.getByText('2 affected hours')).toBeInTheDocument()

  const tooltipFields = screen.getByTestId('uptime-tooltip-fields')
  expect(tooltipFields).toHaveTextContent('Uptime')
  expect(tooltipFields).not.toHaveTextContent('Incidents')
  expect(tooltipFields).not.toHaveTextContent('Outage')
})
