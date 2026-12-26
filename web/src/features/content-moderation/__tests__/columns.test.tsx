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
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, renderHook, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { usePromptAuditColumns } from '../components/prompt-audit-columns'
import type { PromptAuditEvent } from '../types'

const i18nState = vi.hoisted(() => ({
  language: 'en',
  translations: {} as Record<string, string>,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string | number>) =>
      Object.entries(values || {}).reduce(
        (result, [name, value]) => result.replace(`{{${name}}}`, String(value)),
        i18nState.translations[key] ?? key
      ),
    i18n: {
      language: i18nState.language,
      resolvedLanguage: i18nState.language,
    },
  }),
}))

afterEach(() => {
  i18nState.language = 'en'
  i18nState.translations = {}
})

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
  full_prompt_available: false,
  full_prompt_truncated: false,
  redacted_preview: 'redacted-preview',
  safety: 'Safe',
  refusal: '',
  decision: 'pass',
  action: 'allow',
  would_action: 'pass',
  categories: [],
  unknown_categories: [],
  endpoint_id: 'endpoint-1789917593592',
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
}

function renderCell(
  columnID: string,
  event: PromptAuditEvent = EVENT,
  onOpen = vi.fn()
): HTMLElement {
  function Harness() {
    const columns = usePromptAuditColumns({ canDelete: false, onOpen })
    // eslint-disable-next-line react/incompatible-library -- a single static row is rendered without memoizing the table.
    const table = useReactTable({
      data: [event],
      columns,
      getCoreRowModel: getCoreRowModel(),
    })
    const cell = table
      .getRowModel()
      .rows[0].getVisibleCells()
      .find((item) => item.column.id === columnID)
    if (!cell?.column.columnDef.cell) return null
    return (
      <div data-testid='cell'>
        {flexRender(cell.column.columnDef.cell, cell.getContext())}
      </div>
    )
  }

  render(<Harness />)
  return screen.getByTestId('cell')
}

function resultBadges(cell: HTMLElement): (string | null)[] {
  const row = cell.firstElementChild?.firstElementChild
  if (!row) return []
  return [...row.children].map((child) => child.textContent)
}

function lines(cell: HTMLElement): (string | null)[] {
  const stack = cell.firstElementChild
  if (!stack) return []
  return [...stack.children].map((line) => line.textContent)
}

test('shows username, account group, and key as one identity', () => {
  const cell = renderCell('identity')

  expect(lines(cell)).toEqual([
    'audit-user',
    'Group: default',
    'Key: production',
  ])
})

test('falls back to the user ID when the username is missing', () => {
  expect(lines(renderCell('identity', { ...EVENT, username: '' }))[0]).toBe(
    '#9'
  )
})

test('shows model, protocol, and audit model while keeping node IDs private', () => {
  const cell = renderCell('request')

  expect(lines(cell)).toEqual([
    'gpt-test',
    'Protocol: OpenAI Responses',
    'Audit model: qwen3guard-gen-0.6b',
  ])
  expect(cell.textContent).not.toContain('endpoint-1789917593592')
  expect(cell.textContent).not.toContain('not_applicable')
})

test('omits the audit model for a record stored without inspection', () => {
  const cell = renderCell('request', {
    ...EVENT,
    status: 'stored',
    inspection_type: 'stored',
    endpoint_model: '',
  })

  expect(lines(cell)).toEqual(['gpt-test', 'Protocol: OpenAI Responses'])
})

test('renders the event timestamp without an extra relationship range', () => {
  const cell = renderCell('created_at')

  expect(cell.textContent).toMatch(/^[0-9-]+ [0-9:]+$/)
  expect(cell.textContent).not.toContain('#17')
})

test('shows only the redacted preview in the prompt column', () => {
  const cell = renderCell('prompt', {
    ...EVENT,
    full_prompt_available: true,
  })

  expect(cell.textContent).toBe('redacted-preview')
})

test('labels a completed row by its verdict and detector', () => {
  const cell = renderCell('result', {
    ...EVENT,
    status: 'done',
    decision: 'block',
  })

  expect(resultBadges(cell)).toEqual(['block', 'Model audit', 'Request input'])
})

test('shows an in-progress status when the row has no verdict', () => {
  const cell = renderCell('result', {
    ...EVENT,
    status: 'processing',
    decision: '',
  })

  expect(resultBadges(cell)).toContain('processing')
})

test('keeps a request without a verdict or status readable', () => {
  const cell = renderCell('result', {
    ...EVENT,
    status: '' as PromptAuditEvent['status'],
    decision: '',
  })

  expect(resultBadges(cell)).toContain('pending')
})

test('names the detector and generated-output direction', () => {
  const cell = renderCell('result', {
    ...EVENT,
    inspection_type: 'wordlist',
    direction: 'output',
  })

  expect(resultBadges(cell)).toEqual([
    'pass',
    'Sensitive word source',
    'Generated output',
  ])
})

test('opens the detail sheet for the event ID in the row', async () => {
  const onOpen = vi.fn()
  const cell = renderCell('actions', EVENT, onOpen)

  await userEvent.click(
    within(cell).getByRole('button', { name: 'View details' })
  )

  expect(onOpen).toHaveBeenCalledWith(17)
})

test('keeps client address and user agent in the secondary column', () => {
  const cell = renderCell('client')

  expect(lines(cell)).toEqual(['192.0.2.1', 'claude-code/2.0.30'])
})

test('keeps the client column hideable and off compact cards', () => {
  const { result } = renderHook(() =>
    usePromptAuditColumns({ canDelete: false, onOpen: vi.fn() })
  )
  const column = result.current.find((item) => item.id === 'client')
  const meta = column?.meta as
    | { label?: string; mobileHidden?: boolean }
    | undefined

  expect(column?.enableHiding).not.toBe(false)
  expect(meta).toMatchObject({ label: 'Client', mobileHidden: true })
})
