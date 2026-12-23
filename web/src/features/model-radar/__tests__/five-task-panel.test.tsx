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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { FiveTaskPanel } from '../components/five-task-panel'
import type { ModelRadarFiveTask } from '../types'

const radarI18nState = vi.hoisted(() => ({ language: 'en' }))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    i18n: {
      language: radarI18nState.language,
      resolvedLanguage: radarI18nState.language,
    },
    t: (key: string, values?: Record<string, string | number>) =>
      key.replaceAll(/\{\{(\w+)\}\}/g, (_, name: string) =>
        String(values?.[name] ?? `{{${name}}}`)
      ),
  }),
}))
vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: (iconName: string) => <svg data-icon-key={iconName} />,
}))

beforeEach(() => {
  radarI18nState.language = 'en'
})

function fiveTaskFixture(): ModelRadarFiveTask {
  return {
    round_id: 'codex-five-nailong-test',
    score_max: 150,
    verified_at: 1_800_000_000,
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
        effort: 'persistent',
        score: 143.34,
        graded_tasks: 5,
        required_tasks: 5,
        task_scores: {
          nailong: 98.5,
          combined: 79,
          pompeii: 100,
          pelican: 97,
          candy: 100,
        },
        cost_usd: 25.9,
        duration_minutes: 123.94,
        nailong_rubric: {
          scores: { likeness: 38.5, riding: 25 },
        },
      },
      {
        model: 'gpt-test',
        effort: 'high',
        score: 135,
        graded_tasks: 5,
        required_tasks: 5,
        task_scores: {
          nailong: 90,
          combined: 85,
          pompeii: 80,
          pelican: 90,
          candy: 100,
        },
        cost_usd: 0.00123,
        duration_minutes: 20,
        nailong_rubric: { scores: {} },
      },
    ],
  }
}

describe('model radar five-task panel', () => {
  test('keeps the compact board without an extra heading or instruction row', () => {
    render(<FiveTaskPanel board={fiveTaskFixture()} />)

    expect(
      screen.getByRole('region', { name: 'Five-task score' })
    ).toBeVisible()
    expect(screen.queryByText('Five-task score')).toBeNull()
    expect(screen.queryByText('Click a score to view details')).toBeNull()
  })

  test('shows each tier score with cost and runtime', () => {
    render(<FiveTaskPanel board={fiveTaskFixture()} />)

    const row = screen.getByRole('region', { name: 'GPT Test' })
    expect(within(row).getByText('143.34')).toBeVisible()
    expect(within(row).getByText('$25.90')).toBeVisible()
    expect(within(row).getByText('$0.0012')).toBeVisible()
    const amount = within(row).getByText('$25.90')
    const runtime = within(row).getByText('124 min')
    expect(runtime).toBeVisible()
    expect(amount.parentElement).toBe(runtime.parentElement)
    expect(amount.parentElement).toHaveClass('flex-nowrap')
  })

  test('uses a narrow dollar symbol and whole-minute runtime for zhCN', () => {
    radarI18nState.language = 'zhCN'
    render(<FiveTaskPanel board={fiveTaskFixture()} />)

    const row = screen.getByRole('region', { name: 'GPT Test' })
    expect(within(row).getByText('$25.90')).toBeVisible()
    expect(within(row).getByText('$0.0012')).toBeVisible()
    expect(within(row).getByText('124 min')).toBeVisible()
    expect(within(row).queryByText(/US\$/)).toBeNull()
  })

  test('keeps the automatic effort switch and selected tier on the current board', async () => {
    const user = userEvent.setup()
    const onToggle = vi.fn()
    render(
      <FiveTaskPanel
        board={fiveTaskFixture()}
        settings={{
          auto_effort_enabled: true,
          models: { 'gpt-test': { auto_effort: true } },
        }}
        autoEffort={{
          setting: {
            policy: 'highest_iq',
            min_iq_delta: 5,
            models: { 'gpt-test': { enabled: true } },
          },
          isSaving: false,
          userModels: ['gpt-test'],
          onToggle,
        }}
      />
    )

    const toggle = screen.getByRole('switch', {
      name: 'Automatically choose the reasoning tier for GPT Test',
    })
    expect(toggle).toBeChecked()
    const selectedTier = screen.getByRole('button', {
      name: 'View details for gpt-test high',
    })
    expect(within(selectedTier).getByText('Current')).toBeVisible()

    await user.click(toggle)

    expect(onToggle).toHaveBeenCalledWith('gpt-test', false)
  })

  test('opens task scores and the Nailong score popover from a tier', async () => {
    const user = userEvent.setup()
    render(<FiveTaskPanel board={fiveTaskFixture()} />)

    await user.click(
      screen.getByRole('button', {
        name: 'View details for gpt-test persistent',
      })
    )

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Five-task total')).toBeVisible()
    expect(within(dialog).getByText('98.5')).toBeVisible()
    await user.click(
      within(dialog).getByRole('button', { name: 'View Nailong score details' })
    )
    expect(await screen.findByText('Character likeness')).toBeVisible()
    expect(screen.getByText('38.5')).toBeVisible()
    expect(
      within(dialog).getByText(/^Round codex-five-nailong-test · verified /)
    ).toBeVisible()
    expect(within(dialog).queryByRole('link')).toBeNull()
  })
})
