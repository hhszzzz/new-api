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
import { getDefaultTimeRange } from '@/features/usage-logs/lib/utils'
import dayjs from '@/lib/dayjs'

import type { PromptAuditDeleteFilter, PromptAuditFilters } from './types'

export const EMPTY_PROMPT_AUDIT_FILTERS: PromptAuditFilters = {
  status: '',
  decision: '',
  category: '',
  username: '',
  group: '',
  protocol: '',
  model: '',
  client: '',
  request_id: '',
  request_kind: '',
  direction: '',
  detector: '',
  start_time: '',
  end_time: '',
}

export function getDefaultPromptAuditFilters(): PromptAuditFilters {
  const { start, end } = getDefaultTimeRange()
  return {
    ...EMPTY_PROMPT_AUDIT_FILTERS,
    start_time: dayjs(start).format('YYYY-MM-DDTHH:mm'),
    end_time: dayjs(end).format('YYYY-MM-DDTHH:mm'),
  }
}

export function promptAuditFilterParams(
  filters: PromptAuditFilters
): Record<string, string | number | undefined> {
  const startTime = filters.start_time
    ? Math.floor(new Date(filters.start_time).getTime() / 1000)
    : undefined
  const endTime = filters.end_time
    ? Math.floor(new Date(filters.end_time).getTime() / 1000)
    : undefined

  return {
    status: filters.status || undefined,
    decision: filters.decision || undefined,
    category: filters.category || undefined,
    username: filters.username.trim() || undefined,
    group: filters.group.trim() || undefined,
    protocol: filters.protocol.trim() || undefined,
    model: filters.model.trim() || undefined,
    client: filters.client.trim() || undefined,
    request_id: filters.request_id.trim() || undefined,
    request_kind: filters.request_kind || undefined,
    direction: filters.direction || undefined,
    detector: filters.detector || undefined,
    start_time:
      startTime !== undefined && Number.isFinite(startTime)
        ? startTime
        : undefined,
    end_time:
      endTime !== undefined && Number.isFinite(endTime) ? endTime : undefined,
  }
}

export function promptAuditDeleteFilter(
  filters: PromptAuditFilters,
  ids: number[] = []
): PromptAuditDeleteFilter {
  if (ids.length === 0) {
    return promptAuditFilterParams(filters) as PromptAuditDeleteFilter
  }
  return { ids }
}

export function validatePromptAuditFilters(
  filters: PromptAuditFilters
): string | null {
  if (!filters.start_time || !filters.end_time) return null
  const start = new Date(filters.start_time).getTime()
  const end = new Date(filters.end_time).getTime()
  if (Number.isFinite(start) && Number.isFinite(end) && start > end) {
    return 'Start time must not be later than end time.'
  }
  return null
}
