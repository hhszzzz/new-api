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
import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { ModelRadar } from '../index'
import type { ModelRadarFiveTask, ModelRadarResponse } from '../types'

const queryMocks = vi.hoisted(() => ({
  useQuery: vi.fn(),
  useMutation: vi.fn(() => ({ isPending: false, mutateAsync: vi.fn() })),
  useQueryClient: vi.fn(() => ({ invalidateQueries: vi.fn() })),
}))

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: queryMocks.useQuery,
    useMutation: queryMocks.useMutation,
    useQueryClient: queryMocks.useQueryClient,
  }
})
vi.mock('axios', async (importOriginal) => {
  const actual = await importOriginal<typeof import('axios')>()
  return {
    ...actual,
    isAxiosError: (error: { response?: unknown }) => Boolean(error.response),
  }
})
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    i18n: { language: 'en', resolvedLanguage: 'en' },
    t: (key: string, values?: Record<string, string | number | null>) =>
      key.replaceAll(/\{\{(\w+)\}\}/g, (_, name: string) =>
        String(values?.[name] ?? `{{${name}}}`)
      ),
  }),
}))
vi.mock('@/components/layout', () => ({
  PublicLayout: (props: { children: ReactNode }) => props.children,
}))
vi.mock('@/components/page-transition', () => ({
  PageTransition: (props: { children: ReactNode }) => props.children,
}))
vi.mock('../hooks/use-radar-formatters', () => ({
  useRadarFormatters: () => ({
    dateTime: (value: number | null) => `time:${value}`,
    decimal: (value: number | null) => String(value),
    integer: (value: number | null) => String(value),
    runtime: (value: number | null) => String(value),
    usd: (value: number | null) => String(value),
    usdCompact: (value: number | null) => String(value),
    usdPrecise: (value: number | null) => String(value),
  }),
}))

function fiveTaskBoard(): ModelRadarFiveTask {
  return {
    round_id: 'codex-five-nailong-test',
    score_max: 150,
    verified_at: 1_799_999_000,
    test_started_at: 1_799_000_000,
    test_completed_at: 1_800_000_000,
    graded: 2,
    expected: 2,
    task_weights: {
      nailong: 90,
      combined: 24,
      pompeii: 18,
      pelican: 9,
      candy: 9,
    },
    model_names: { 'gpt-test': 'GPT Test' },
    model_order: ['gpt-test'],
    results_url: 'https://codexradar.com/data/codex-nailong-test-final.json',
    cells: [
      {
        model: 'gpt-test',
        effort: 'low',
        score: 100,
        graded_tasks: 5,
        required_tasks: 5,
        task_scores: {
          nailong: 100,
          combined: 100,
          pompeii: 100,
          pelican: 100,
          candy: 100,
        },
        cost_usd: 1,
        duration_minutes: 10,
        nailong_rubric: { scores: {} },
      },
      {
        model: 'gpt-test',
        effort: 'high',
        score: 120,
        graded_tasks: 5,
        required_tasks: 5,
        task_scores: {
          nailong: 100,
          combined: 100,
          pompeii: 100,
          pelican: 100,
          candy: 100,
        },
        cost_usd: 2,
        duration_minutes: 20,
        nailong_rubric: { scores: {} },
      },
    ],
  }
}

function response(
  stale: boolean,
  board: ModelRadarFiveTask | null
): ModelRadarResponse {
  return {
    success: true,
    message: '',
    data: {
      schema_version: 5,
      fetched_at: 1_800_001_000,
      source_updated_at: 1_799_999_000,
      stale,
      source: {
        name: 'Codex Radar',
        url: 'https://codexradar.com',
        attribution: 'Data from Codex Radar',
      },
      model_count: board ? board.model_order.length : 0,
      configuration_count: board ? board.cells.length : 0,
      five_task: board,
    },
  }
}

function queryResult(data: ModelRadarResponse | undefined) {
  return {
    data,
    error: null,
    isError: false,
    isFetched: true,
    isFetching: false,
    isLoading: false,
    refetch: vi.fn(),
  }
}

beforeEach(() => {
  queryMocks.useQuery.mockReset()
  queryMocks.useMutation.mockReset()
  queryMocks.useMutation.mockReturnValue({
    isPending: false,
    mutateAsync: vi.fn(),
  })
  queryMocks.useQueryClient.mockReset()
  queryMocks.useQueryClient.mockReturnValue({ invalidateQueries: vi.fn() })
})

describe('model radar page states', () => {
  test('shows the loading skeleton during the initial fetch', () => {
    queryMocks.useQuery.mockReturnValue({
      data: undefined,
      error: null,
      isError: false,
      isFetched: false,
      isFetching: true,
      isLoading: true,
      refetch: vi.fn(),
    })
    render(<ModelRadar />)
    expect(
      screen.getByRole('status', { name: 'Loading model radar' })
    ).toBeVisible()
  })

  test('distinguishes the first-sync 503 state from a general load failure', () => {
    queryMocks.useQuery.mockReturnValue({
      data: undefined,
      error: Object.assign(new Error('unavailable'), {
        response: { status: 503 },
      }),
      isError: true,
      isFetched: true,
      isFetching: false,
      isLoading: false,
      refetch: vi.fn(),
    })
    render(<ModelRadar />)
    expect(
      screen.getByRole('alert', {
        name: 'Model radar data is not available yet',
      })
    ).toBeVisible()
  })

  test('shows an empty state when no five-task board is available', () => {
    queryMocks.useQuery.mockReturnValue(queryResult(response(false, null)))
    render(<ModelRadar />)
    expect(
      screen.getByRole('status', { name: 'No model radar data' })
    ).toBeVisible()
    expect(screen.queryByText('Four-task history')).toBeNull()
  })

  test('renders one five-task board without counts or duplicate update labels', () => {
    queryMocks.useQuery.mockReturnValue(
      queryResult(response(false, fiveTaskBoard()))
    )
    render(<ModelRadar />)
    expect(
      screen.getByRole('region', { name: 'Five-task score' })
    ).toBeVisible()
    expect(screen.getByRole('region', { name: 'GPT Test' })).toBeVisible()
    expect(screen.getByText('Updated time:1799999000')).toBeVisible()
    expect(
      screen.getAllByText('Data from Codex Radar codexradar.com')
    ).toHaveLength(1)
    expect(
      screen.queryByText(/models,|configurations graded|Average Score|Rank #/i)
    ).toBeNull()
  })

  test('marks a stale five-task snapshot while keeping the source link', () => {
    queryMocks.useQuery.mockReturnValue(
      queryResult(response(true, fiveTaskBoard()))
    )
    render(<ModelRadar />)
    expect(screen.getByText('Stale data')).toBeVisible()
    expect(
      screen.getByText('Showing the latest valid five-task snapshot.')
    ).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'Data from Codex Radar codexradar.com' })
    ).toHaveAttribute('href', 'https://codexradar.com')
  })
})
