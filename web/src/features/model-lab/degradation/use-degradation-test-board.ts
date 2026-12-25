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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import { getModelLabBoard, triggerModelLabInspect } from '../api'
import {
  buildDegradationTargetRows,
  type DegradationTargetRow,
} from '../lib/timeline'
import type { ModelLabSelfTestCase } from '../types'

export type DegradationSummaryMeta = {
  healthyCount: number
  fluctuatingCount: number
  degradedCount: number
  passedChecks: number
  totalChecks: number
  overallPassRate: number | null
  avgLatencyMs: number
  windowCount: number
  lastUpdated: number
}

function formatScheduleCadencePill(
  enabled: boolean | undefined,
  minutes: number | undefined,
  t: (key: string, params?: Record<string, unknown>) => string
): string | null {
  if (!enabled || !minutes || minutes <= 0) {
    return null
  }
  if (minutes >= 60 && minutes % 60 === 0) {
    return t('Every {{count}} h', { count: minutes / 60 })
  }
  return t('Every {{count}} min', { count: minutes })
}

function formatScheduleSummaryText(
  enabled: boolean | undefined,
  minutes: number | undefined,
  t: (key: string, params?: Record<string, unknown>) => string
): string | null {
  if (!enabled || !minutes || minutes <= 0) {
    return null
  }
  if (minutes >= 60 && minutes % 60 === 0) {
    return t('Auto-tested every {{hours}}h', { hours: minutes / 60 })
  }
  return t('Auto-tested every {{minutes}} min', { minutes })
}

export function useDegradationTestBoard() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const boardQuery = useQuery({
    queryKey: ['model-lab', 'board', 'degradation'],
    queryFn: () => getModelLabBoard('degradation'),
    refetchInterval: (query) => {
      const status = query.state.data?.active_task?.status
      return status === 'running' || status === 'pending' ? 3000 : false
    },
  })

  const boardData = boardQuery.data
  const canManage = boardData?.capabilities.manage ?? false
  const activeTask = boardData?.active_task ?? null
  const isInspecting =
    activeTask?.status === 'running' || activeTask?.status === 'pending'

  const inspectMutation = useMutation({
    mutationFn: () => triggerModelLabInspect('degradation'),
    onSuccess: (data) => {
      toast.success(
        t('Inspection task queued ({{taskId}})', { taskId: data.task_id })
      )
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'board', 'degradation'],
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to trigger inspection'))
    },
  })

  const caseMap = useMemo(() => {
    const map = new Map<string, ModelLabSelfTestCase>()
    for (const item of boardData?.cases ?? []) {
      map.set(item.case_key, item)
    }
    return map
  }, [boardData?.cases])

  const targetRows = useMemo<DegradationTargetRow[]>(() => {
    if (!boardData) return []
    return buildDegradationTargetRows(boardData, caseMap)
  }, [boardData, caseMap])

  const [expanded, setExpanded] = useState<{
    targetKey: string
    runId: string
  } | null>(null)

  const summaryMeta = useMemo(() => {
    let healthyCount = 0
    let fluctuatingCount = 0
    let degradedCount = 0
    let passedChecks = 0
    let totalChecks = 0
    let latencySum = 0
    let latencyCount = 0
    for (const row of targetRows) {
      if (row.healthStatus === 'healthy') healthyCount++
      if (row.healthStatus === 'fluctuating') fluctuatingCount++
      if (row.healthStatus === 'degraded') degradedCount++
      passedChecks += row.passedChecks
      totalChecks += row.totalChecks
      if (row.avgLatencyMs > 0) {
        latencySum += row.avgLatencyMs
        latencyCount++
      }
    }
    const lastUpdated =
      boardData?.run?.finished_at || boardData?.run?.started_at || 0
    const overallPassRate =
      totalChecks > 0 ? (passedChecks / totalChecks) * 100 : null
    const avgLatencyMs =
      latencyCount > 0 ? Math.round(latencySum / latencyCount) : 0
    const windowCount = Math.max(
      boardData?.timeline_runs?.length ?? 0,
      boardData?.run ? 1 : 0
    )
    return {
      healthyCount,
      fluctuatingCount,
      degradedCount,
      passedChecks,
      totalChecks,
      overallPassRate,
      avgLatencyMs,
      windowCount,
      lastUpdated,
    }
  }, [boardData?.run, boardData?.timeline_runs?.length, targetRows])

  const cadencePill = formatScheduleCadencePill(
    boardData?.schedule?.enabled,
    boardData?.schedule?.interval_minutes,
    t
  )
  const scheduleSummary = formatScheduleSummaryText(
    boardData?.schedule?.enabled,
    boardData?.schedule?.interval_minutes,
    t
  )
  const nextRunAt =
    boardData?.schedule?.enabled && (boardData.schedule.next_run_at ?? 0) > 0
      ? boardData.schedule.next_run_at
      : 0
  const handleToggleRow = (row: DegradationTargetRow) => {
    const runId = row.latestRunId
    if (!runId) return
    setExpanded((prev) =>
      prev?.targetKey === row.targetKey
        ? null
        : { targetKey: row.targetKey, runId }
    )
  }

  const handleSelectWindow = (targetKey: string, runId: string) => {
    setExpanded({ targetKey, runId })
  }

  return {
    boardQuery,
    boardData,
    canManage,
    activeTask,
    isInspecting,
    inspectMutation,
    caseMap,
    targetRows,
    expanded,
    setExpanded,
    summaryMeta,
    cadencePill,
    scheduleSummary,
    nextRunAt,
    handleToggleRow,
    handleSelectWindow,
  }
}
