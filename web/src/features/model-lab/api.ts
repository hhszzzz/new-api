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
import { api } from '@/lib/api'
import { getFreshAuthHeaders } from '@/lib/auth-session'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type {
  AdminCasePayload,
  BoardResultDTO,
  EvalOutcomePreview,
  LmfpBankStatus,
  ModelLabAdminSettingsData,
  ModelLabBoardData,
  ModelLabCase,
  ModelLabProgressEvent,
  ModelLabRun,
  ModelLabSelfTestCase,
  ModelLabSetting,
  ModelLabSuite,
  SelfTestHistoryItem,
} from './types'

export async function getModelLabBoard(
  suite: ModelLabSuite
): Promise<ModelLabBoardData> {
  const res = await api.get('/api/model-lab/board', { params: { suite } })
  requireServerSuccess(res.data)
  return res.data.data as ModelLabBoardData
}

export async function getModelLabBoardRuns(
  suite: ModelLabSuite,
  limit = 20
): Promise<ModelLabRun[]> {
  const res = await api.get('/api/model-lab/board/runs', {
    params: { suite, limit },
  })
  requireServerSuccess(res.data)
  return (res.data.data as ModelLabRun[]) ?? []
}

export async function getModelLabBoardRunDetail(
  runId: string,
  suite: ModelLabSuite
): Promise<{ run: ModelLabRun; results: BoardResultDTO[] }> {
  const res = await api.get(
    `/api/model-lab/board/runs/${encodeURIComponent(runId)}`,
    { params: { suite } }
  )
  requireServerSuccess(res.data)
  return res.data.data as { run: ModelLabRun; results: BoardResultDTO[] }
}

export async function getModelLabCases(): Promise<ModelLabSelfTestCase[]> {
  const res = await api.get('/api/model-lab/cases')
  requireServerSuccess(res.data)
  return (res.data.data as ModelLabSelfTestCase[]) ?? []
}

export async function getModelLabSelfTestHistory(
  suite: ModelLabSuite,
  limit = 20,
  light = true
): Promise<SelfTestHistoryItem[]> {
  const res = await api.get('/api/model-lab/self-test/history', {
    params: { suite, limit, ...(light ? { light: 1 } : {}) },
  })
  requireServerSuccess(res.data)
  return (res.data.data as SelfTestHistoryItem[]) ?? []
}

export async function getModelLabSelfTestHistoryDetail(
  runId: string
): Promise<SelfTestHistoryItem> {
  const res = await api.get(
    `/api/model-lab/self-test/history/${encodeURIComponent(runId)}`
  )
  requireServerSuccess(res.data)
  return res.data.data as SelfTestHistoryItem
}

export async function deleteModelLabSelfTestHistory(
  runId: string
): Promise<void> {
  const res = await api.delete(
    `/api/model-lab/self-test/history/${encodeURIComponent(runId)}`
  )
  requireServerSuccess(res.data)
}

/**
 * Parse a raw SSE buffer and invoke onEvent for each complete message block.
 * Returns the remaining incomplete trailing fragment.
 */
export function parseModelLabSSEChunk(
  buffer: string,
  onEvent: (event: ModelLabProgressEvent) => void
): string {
  const normalized = buffer.replaceAll('\r\n', '\n')
  const blocks = normalized.split('\n\n')
  const remainder = blocks.pop() ?? ''

  for (const block of blocks) {
    if (!block.trim()) continue
    const dataLines: string[] = []
    for (const line of block.split('\n')) {
      if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart())
      }
    }
    if (dataLines.length === 0) continue
    try {
      const parsed = JSON.parse(dataLines.join('\n')) as ModelLabProgressEvent
      if (parsed && typeof parsed.type === 'string') {
        onEvent(parsed)
      }
    } catch {
      // Ignore malformed SSE fragment
    }
  }
  return remainder
}

export async function streamModelLabSelfTest(options: {
  suite: ModelLabSuite
  body: Record<string, unknown>
  signal?: AbortSignal
  onEvent: (event: ModelLabProgressEvent) => void
}): Promise<void> {
  const endpoint =
    options.suite === 'degradation'
      ? '/api/model-lab/self-test/degradation'
      : '/api/model-lab/self-test/fingerprint'

  const headers: Record<string, string> = {
    ...(await getFreshAuthHeaders()),
    Accept: 'text/event-stream',
    'Content-Type': 'application/json',
  }

  const baseURL = (api.defaults.baseURL ?? '').replace(/\/$/, '')
  const response = await fetch(`${baseURL}${endpoint}`, {
    method: 'POST',
    headers,
    credentials: 'include',
    body: JSON.stringify(options.body),
    signal: options.signal,
  })

  const contentType = response.headers.get('content-type') ?? ''
  if (!response.ok || !contentType.includes('text/event-stream')) {
    let payload: Record<string, unknown> | null = null
    try {
      payload = (await response.json()) as Record<string, unknown>
    } catch {
      payload = null
    }
    if (payload) {
      throw createServerError(payload, `Request failed (${response.status})`)
    }
    throw new Error(`Request failed (${response.status})`)
  }

  const reader = response.body?.getReader()
  if (!reader) {
    throw new Error('Streaming response body is unavailable')
  }

  const decoder = new TextDecoder()
  let buffer = ''
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    buffer = parseModelLabSSEChunk(buffer, options.onEvent)
  }
  if (buffer.trim()) {
    parseModelLabSSEChunk(`${buffer}\n\n`, options.onEvent)
  }
}

// --- Admin Management APIs ---

export async function getModelLabAdminSettings(): Promise<ModelLabAdminSettingsData> {
  const res = await api.get('/api/model-lab/admin/settings')
  requireServerSuccess(res.data)
  return res.data.data as ModelLabAdminSettingsData
}

export async function updateModelLabAdminSettings(
  settings: ModelLabSetting
): Promise<ModelLabAdminSettingsData> {
  const res = await api.put('/api/model-lab/admin/settings', settings)
  requireServerSuccess(res.data)
  return res.data.data as ModelLabAdminSettingsData
}

export async function listModelLabAdminCases(): Promise<ModelLabCase[]> {
  const res = await api.get('/api/model-lab/admin/cases')
  requireServerSuccess(res.data)
  return (res.data.data as ModelLabCase[]) ?? []
}

export async function createModelLabAdminCase(
  payload: AdminCasePayload
): Promise<ModelLabCase> {
  const res = await api.post('/api/model-lab/admin/cases', payload)
  requireServerSuccess(res.data)
  return res.data.data as ModelLabCase
}

export async function updateModelLabAdminCase(
  id: number,
  payload: AdminCasePayload
): Promise<ModelLabCase> {
  const res = await api.put(`/api/model-lab/admin/cases/${id}`, payload)
  requireServerSuccess(res.data)
  return res.data.data as ModelLabCase
}

export async function deleteModelLabAdminCase(id: number): Promise<void> {
  const res = await api.delete(`/api/model-lab/admin/cases/${id}`)
  requireServerSuccess(res.data)
}

export async function previewGradeModelLabCase(
  caseDraft: AdminCasePayload,
  sampleText: string
): Promise<EvalOutcomePreview> {
  const res = await api.post('/api/model-lab/admin/cases/preview-grade', {
    case: caseDraft,
    sample_text: sampleText,
  })
  requireServerSuccess(res.data)
  return res.data.data as EvalOutcomePreview
}

export async function triggerModelLabInspect(
  suite: 'all' | ModelLabSuite = 'all'
): Promise<{ task_id: string; status: string }> {
  const res = await api.post('/api/model-lab/admin/inspect', { suite })
  requireServerSuccess(res.data)
  return res.data.data as { task_id: string; status: string }
}

export async function getModelLabLMFPStatus(): Promise<LmfpBankStatus> {
  const res = await api.get('/api/model-lab/admin/lmfp/status')
  requireServerSuccess(res.data)
  return res.data.data as LmfpBankStatus
}

export async function refreshModelLabLMFPBank(): Promise<LmfpBankStatus> {
  const res = await api.post('/api/model-lab/admin/lmfp/refresh')
  requireServerSuccess(res.data)
  return res.data.data as LmfpBankStatus
}
