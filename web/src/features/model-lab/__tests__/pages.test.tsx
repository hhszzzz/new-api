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
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { AdminSelfTestPanel } from '../components/admin-self-test-panel'
import { DegradationTestPage } from '../degradation'
import { FingerprintTestPage } from '../fingerprint'
import type { ModelLabBoardData, ModelLabLimits, ModelLabRun } from '../types'

const {
  getBoardMock,
  getBoardRunDetailMock,
  getCasesMock,
  getHistoryMock,
  getUserGroupsMock,
  getUserModelsMock,
} = vi.hoisted(() => ({
  getBoardMock: vi.fn(),
  getBoardRunDetailMock: vi.fn(),
  getCasesMock: vi.fn(),
  getHistoryMock: vi.fn(),
  getUserGroupsMock: vi.fn(),
  getUserModelsMock: vi.fn(),
}))

vi.mock('../api', () => ({
  getModelLabBoard: getBoardMock,
  getModelLabBoardRunDetail: getBoardRunDetailMock,
  getModelLabCases: getCasesMock,
  getModelLabSelfTestHistory: getHistoryMock,
  streamModelLabSelfTest: vi.fn(),
  triggerModelLabInspect: vi.fn(),
}))

vi.mock('@/features/playground/api', () => ({
  getUserGroups: getUserGroupsMock,
  getUserModels: getUserModelsMock,
}))

vi.mock('@tanstack/react-router', () => ({
  Link: (props: { children?: ReactNode; to?: string }) => (
    <a href={props.to ?? '#'}>{props.children}</a>
  ),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, params?: Record<string, unknown>) => {
      if (!params) return key
      return key.replaceAll(/\{\{(\w+)\}\}/g, (_, name: string) =>
        String(params[name] ?? '')
      )
    },
    i18n: { resolvedLanguage: 'en', language: 'en' },
  }),
}))

afterEach(() => {
  vi.clearAllMocks()
})

function renderWithQueryClient(ui: ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
  )
}

const DEFAULT_LIMITS: ModelLabLimits = {
  cooldown_seconds: 10,
  max_concurrent_per_user: 2,
  daily_limit_per_user: 50,
  max_self_test_cases: 5,
  lmfp_samples: 3,
  lmfp_strict: false,
  tokenizer_probe_default: true,
}

function makeRun(overrides: Partial<ModelLabRun> = {}): ModelLabRun {
  return {
    run_id: 'run_2',
    mode: 'board',
    suite: 'all',
    trigger_type: 'scheduled',
    status: 'succeeded',
    bank_built_at: '2026-11-28',
    total_targets: 1,
    completed_targets: 1,
    started_at: 1796256000,
    finished_at: 1796256020,
    ...overrides,
  }
}

describe('DegradationTestPage', () => {
  test('renders 48-window timeline board with group above pure model ID and expands inline detail on bar click', async () => {
    const board: ModelLabBoardData = {
      suite: 'degradation',
      run: makeRun(),
      schedule: {
        enabled: true,
        interval_minutes: 30,
        next_run_at: 1796257800,
      },
      cases: [
        {
          case_key: 'builtin:candy_reasoning',
          category: 'math',
          title: 'Candy Distribution Trap',
          description: 'Multi-step test',
          prompt: 'How many candies did Bob have at the very beginning?',
          renderer: 'markdown',
          expected_answer: '11',
          weight: 1,
          enabled: true,
          include_in_board: true,
          allow_self_test: true,
          sort_order: 20,
        },
        {
          case_key: 'builtin:pelican_svg',
          category: 'svg',
          title: 'Pelican Riding a Bicycle (SVG)',
          description: 'SVG test',
          renderer: 'svg_sandbox',
          weight: 1.5,
          enabled: true,
          include_in_board: true,
          allow_self_test: true,
          sort_order: 10,
        },
      ],
      results: [
        {
          id: 10,
          run_id: 'run_2',
          mode: 'board',
          suite: 'degradation',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'Claude Official',
          reasoning_effort: 'high',
          probe_key: 'builtin:candy_reasoning',
          status: 'passed',
          score: 100,
          summary: 'Exact match (11)',
          latency_ms: 1400,
          first_byte_ms: 210,
          prompt_tokens: 120,
          completion_tokens: 45,
          created_at: 1796256010,
          details: { expected: '11', extracted: '11' },
        },
        {
          id: 11,
          run_id: 'run_2',
          mode: 'board',
          suite: 'degradation',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 94,
          summary: 'Valid SVG',
          artifact_type: 'svg',
          artifact_content:
            '<svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="20"/></svg>',
          latency_ms: 2800,
          first_byte_ms: 300,
          prompt_tokens: 90,
          completion_tokens: 300,
          created_at: 1796256018,
        },
      ],
      timeline_runs: [
        {
          run_id: 'run_1',
          status: 'succeeded',
          started_at: 1796254200,
          finished_at: 1796254220,
        },
        {
          run_id: 'run_2',
          status: 'succeeded',
          started_at: 1796256000,
          finished_at: 1796256020,
        },
      ],
      timeline_points: [
        {
          run_id: 'run_1',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'Claude Official',
          probe_key: 'builtin:candy_reasoning',
          status: 'failed',
          score: 0,
          latency_ms: 1600,
          created_at: 1796254210,
        },
        {
          run_id: 'run_1',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 91,
          latency_ms: 2600,
          created_at: 1796254218,
        },
        {
          run_id: 'run_2',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'Claude Official',
          probe_key: 'builtin:candy_reasoning',
          status: 'passed',
          score: 100,
          latency_ms: 1400,
          created_at: 1796256010,
        },
        {
          run_id: 'run_2',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 94,
          latency_ms: 2800,
          created_at: 1796256018,
        },
      ],
      capabilities: { board: true, self_test: false, manage: false },
      limits: DEFAULT_LIMITS,
    }
    getBoardMock.mockResolvedValue(board)
    getBoardRunDetailMock.mockResolvedValue({
      run: makeRun({ run_id: 'run_1', started_at: 1796254200 }),
      results: [
        {
          id: 5,
          run_id: 'run_1',
          mode: 'board',
          suite: 'degradation',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'Claude Official',
          probe_key: 'builtin:candy_reasoning',
          status: 'failed',
          score: 0,
          summary: 'Expected 11, extracted 14',
          latency_ms: 1600,
          first_byte_ms: 210,
          prompt_tokens: 120,
          completion_tokens: 52,
          created_at: 1796254210,
          details: { expected: '11', extracted: '14' },
        },
      ],
    })

    const user = userEvent.setup()
    renderWithQueryClient(<DegradationTestPage />)

    expect(
      await screen.findByText('Candy Distribution Trap')
    ).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Online Self-Test' })).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Run Inspection Now' })
    ).toBeNull()
    expect(screen.queryByRole('link', { name: 'Manage Model Lab' })).toBeNull()
    expect(
      screen.getAllByText('Claude Official').length
    ).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('claude-opus-4-6')).toBeInTheDocument()
    expect(screen.queryByText('high')).toBeNull()
    expect(screen.getByText('1 models fluctuating')).toBeInTheDocument()
    expect(screen.getByText('Overall Pass Rate')).toBeInTheDocument()
    expect(screen.getByText('Fluctuating')).toBeInTheDocument()
    expect(screen.getByText('Every 30 min')).toBeInTheDocument()
    expect(screen.getByText(/Auto-tested every 30 min/)).toBeInTheDocument()
    expect(screen.getAllByText(/Next test /).length).toBeGreaterThanOrEqual(1)

    // Click historical failed bar to fetch run_1 details and expand inline panel
    const failedBar = screen.getByRole('button', {
      name: /Claude Official Candy Distribution Trap .* Failed/,
    })
    await user.click(failedBar)

    expect(
      await screen.findByText(
        'How many candies did Bob have at the very beginning?'
      )
    ).toBeInTheDocument()
    expect(screen.getByText('14')).toBeInTheDocument()
    expect(getBoardRunDetailMock).toHaveBeenCalledWith('run_1', 'degradation')

    await user.click(screen.getByRole('button', { name: 'Close' }))
    expect(
      screen.queryByText('How many candies did Bob have at the very beginning?')
    ).toBeNull()
  })

  test('renders empty state when no board results exist', async () => {
    const board: ModelLabBoardData = {
      suite: 'degradation',
      run: null,
      results: [],
      capabilities: { board: true, self_test: false, manage: false },
      limits: DEFAULT_LIMITS,
    }
    getBoardMock.mockResolvedValue(board)

    renderWithQueryClient(<DegradationTestPage />)

    expect(
      await screen.findByText('No inspection data yet')
    ).toBeInTheDocument()
  })
})

describe('FingerprintTestPage', () => {
  test('renders frameless row list without self-test tab and expands inline detail', async () => {
    const board: ModelLabBoardData = {
      suite: 'fingerprint',
      run: makeRun(),
      results: [
        {
          id: 1,
          run_id: 'run_2',
          mode: 'board',
          suite: 'fingerprint',
          target_public_id: 't1',
          display_name: 'GPT-5.2',
          model_name: 'gpt-5.2',
          group_name: 'PRO Enterprise',
          probe_key: 'lmfp:number_distribution',
          status: 'failed',
          score: 86,
          verdict: 'tier_downgrade',
          confidence: 0.86,
          detected_model: 'gpt-5-mini',
          summary: 'Matched lower tier gpt-5-mini',
          latency_ms: 1920,
          first_byte_ms: 300,
          prompt_tokens: 100,
          completion_tokens: 50,
          created_at: 1796256010,
          details: {
            prediction_name: 'GPT-5 mini',
            candidates: [
              {
                model: 'gpt-5-mini',
                display_name: 'GPT-5 mini',
                family: 'openai',
                family_name: 'OpenAI',
                probability: 0.86,
                score: 0.86,
              },
              {
                model: 'gpt-5.2',
                display_name: 'GPT-5.2',
                family: 'openai',
                family_name: 'OpenAI',
                probability: 0.11,
                score: 0.11,
              },
            ],
            tokenizer_probe: { top_family: 'o200k_base' },
          },
        },
      ],
      bank_built_at: '2026-11-28',
      capabilities: { board: true, self_test: false, manage: true },
      limits: DEFAULT_LIMITS,
    }
    getBoardMock.mockResolvedValue(board)

    const user = userEvent.setup()
    renderWithQueryClient(<FingerprintTestPage />)

    expect(
      screen.getByRole('heading', { name: 'Fingerprint Detection' })
    ).toBeInTheDocument()
    expect(await screen.findByText('Tier Downgrade')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Online Self-Test' })).toBeNull()
    expect(screen.getByText('o200k_base')).toBeInTheDocument()

    const expandButtons = screen.getAllByRole('button', {
      name: 'Expand details for PRO Enterprise',
    })
    await user.click(expandButtons[0])

    expect(await screen.findByText('Identity & Sampling')).toBeInTheDocument()
    expect(
      screen.getByText('Candidate Probability Distribution')
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Close' }))
    expect(screen.queryByText('Identity & Sampling')).toBeNull()
  })
})

describe('AdminSelfTestPanel', () => {
  test('displays localized sample rounds and disables strict mode below 3 samples', async () => {
    getCasesMock.mockResolvedValue([])
    getHistoryMock.mockResolvedValue([])
    getUserGroupsMock.mockResolvedValue([
      { value: 'default', label: 'default', ratio: 1, desc: '' },
    ])
    getUserModelsMock.mockResolvedValue([
      { value: 'gpt-5.2', label: 'gpt-5.2' },
    ])

    const user = userEvent.setup()
    renderWithQueryClient(
      <AdminSelfTestPanel
        settings={{
          degradation_enabled: true,
          fingerprint_enabled: true,
          board_visibility: 'all_authenticated',
          board_allowed_groups: [],
          self_test_visibility: 'admin_only',
          self_test_allowed_groups: [],
          self_test_cooldown_seconds: 15,
          self_test_max_concurrent_per_user: 1,
          self_test_daily_limit_per_user: 30,
          schedule_enabled: true,
          schedule_interval_minutes: 30,
          inspection_targets: [],
          retention_days: 30,
          judge_model: '',
          judge_group: '',
          lmfp_samples: 3,
          lmfp_strict: true,
          lmfp_bank_urls: [],
          tokenizer_probe_enabled: false,
        }}
      />
    )

    await user.click(
      await screen.findByRole('tab', { name: 'Fingerprint Detection' })
    )

    const samplesCombo = await screen.findByRole('combobox', {
      name: 'Sampling Rounds',
    })
    expect(samplesCombo).toHaveTextContent('3 samples')
    const strictSwitch = screen.getByRole('switch', { name: 'Strict Mode' })
    expect(strictSwitch).not.toHaveAttribute('aria-disabled', 'true')
    expect(strictSwitch).toHaveAttribute('aria-checked', 'true')

    await user.click(samplesCombo)
    await user.click(await screen.findByRole('option', { name: '1 samples' }))

    expect(samplesCombo).toHaveTextContent('1 samples')
    expect(strictSwitch).toHaveAttribute('aria-disabled', 'true')
    expect(strictSwitch).toHaveAttribute('aria-checked', 'false')
  })
})
