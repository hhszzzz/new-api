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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { CaseEditorDialog } from '../components/case-editor-dialog'
import type { AdminCasePayload, ModelLabCase } from '../types'

const { previewGradeMock } = vi.hoisted(() => ({
  previewGradeMock: vi.fn(),
}))

vi.mock('../api', () => ({
  previewGradeModelLabCase: previewGradeMock,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
    i18n: { resolvedLanguage: 'fr', language: 'fr' },
  }),
}))

afterEach(() => {
  vi.clearAllMocks()
})

function makeCase(overrides: Partial<ModelLabCase> = {}): ModelLabCase {
  return {
    id: 1,
    case_key: 'custom_case',
    source: 'custom',
    category: 'reasoning',
    title: 'First case',
    description: '',
    system_prompt: '',
    prompt: 'Answer 42',
    renderer: 'markdown',
    evaluator_type: 'rule_match',
    evaluator_config: '{}',
    max_tokens: 2048,
    temperature: null,
    weight: 1,
    enabled: true,
    include_in_board: true,
    allow_self_test: true,
    sort_order: 0,
    created_at: 1,
    updated_at: 1,
    ...overrides,
  }
}

function renderEditor(
  editingCase: ModelLabCase | null,
  onSave: (payload: AdminCasePayload, editingId?: number) => void = () =>
    undefined
) {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false }, queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={queryClient}>
      <CaseEditorDialog
        open
        editingCase={editingCase}
        saving={false}
        onOpenChange={() => undefined}
        onSave={onSave}
      />
    </QueryClientProvider>
  )
  return { ...view, queryClient }
}

describe('CaseEditorDialog', () => {
  test('loads the newly selected case when the open editor switches records', async () => {
    const { queryClient, rerender } = renderEditor(makeCase())
    const titleInput = screen.getByLabelText('Title')
    expect(titleInput).toHaveValue('First case')

    rerender(
      <QueryClientProvider client={queryClient}>
        <CaseEditorDialog
          open
          editingCase={makeCase({ id: 2, title: 'Second case' })}
          saving={false}
          onOpenChange={() => undefined}
          onSave={() => undefined}
        />
      </QueryClientProvider>
    )

    await waitFor(() =>
      expect(screen.getByLabelText('Title')).toHaveValue('Second case')
    )
  })

  test('hides a preview after its case inputs change', async () => {
    previewGradeMock.mockResolvedValue({
      status: 'passed',
      summary: 'Preview matches',
    })
    renderEditor(null)

    fireEvent.change(
      screen.getByRole('textbox', {
        name: 'Paste a sample model response (or SVG markup) to verify how this case evaluates it.',
      }),
      { target: { value: '42' } }
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run Preview' }))
    expect(await screen.findByText('Preview matches')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Title'), {
      target: { value: 'Changed title' },
    })
    expect(screen.queryByText('Preview matches')).not.toBeInTheDocument()
  })

  test('formats preview scores with the active interface locale', async () => {
    previewGradeMock.mockResolvedValue({
      status: 'passed',
      score: 1.5,
      summary: 'Preview matches',
    })
    renderEditor(null)

    fireEvent.change(
      screen.getByRole('textbox', {
        name: 'Paste a sample model response (or SVG markup) to verify how this case evaluates it.',
      }),
      { target: { value: '42' } }
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run Preview' }))

    expect(await screen.findByText('Score: 1,5')).toBeInTheDocument()
  })

  test('preserves numeric input text while editing decimal weights', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn()
    renderEditor(makeCase(), onSave)

    const weight = screen.getByLabelText('Weight')
    await user.clear(weight)
    expect(weight).toHaveValue(null)
    await user.type(weight, '0.5')
    expect(weight).toHaveValue(0.5)

    await user.click(screen.getByRole('button', { name: 'Save Case' }))
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({ weight: 0.5 }),
      1
    )
  })

  test('does not send fractional max tokens to the integer API field', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn()
    renderEditor(makeCase(), onSave)

    const maxTokens = screen.getByLabelText('Max Tokens')
    await user.clear(maxTokens)
    await user.type(maxTokens, '64.5')
    await user.click(screen.getByRole('button', { name: 'Save Case' }))
    expect(onSave).not.toHaveBeenCalled()

    await user.clear(maxTokens)
    await user.type(maxTokens, '64')
    await user.click(screen.getByRole('button', { name: 'Save Case' }))
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({ max_tokens: 64 }),
      1
    )
  })
})
