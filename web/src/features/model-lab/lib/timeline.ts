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
import { formatNumber } from '@/lib/format'

import type {
  BoardResultDTO,
  ModelLabBoardData,
  ModelLabSelfTestCase,
  ModelLabTimelinePoint,
  ModelLabTimelineRun,
} from '../types'

export const TIMELINE_WINDOW_COUNT = 48

export type DegradationSlotStatus =
  | 'passed'
  | 'failed'
  | 'inconclusive'
  | 'empty'

export type FingerprintSlotStatus =
  | 'match'
  | 'family_match'
  | 'tier_downgrade'
  | 'mismatch'
  | 'inconclusive'
  | 'empty'

export type DegradationHealthStatus =
  | 'healthy'
  | 'fluctuating'
  | 'degraded'
  | 'unknown'

export type DegradationTimelineSlot = {
  index: number
  runId: string | null
  startedAt: number
  status: DegradationSlotStatus
  score: number | null
  latencyMs: number
  passedProbes: number
  totalProbes: number
}

export type DegradationProbeTrack = {
  kind: 'logic' | 'svg'
  probeKeys: string[]
  singleCaseKey: string | null
  slots: DegradationTimelineSlot[]
  passedWindows: number
  totalWindows: number
}

export type DegradationTargetRow = {
  targetKey: string
  groupName: string
  groupLabel: string
  displayName: string
  modelName: string
  reasoningEffort?: string
  healthStatus: DegradationHealthStatus
  successRate: number | null
  passedChecks: number
  totalChecks: number
  anomalyCount: number
  avgLatencyMs: number
  latestRunId: string | null
  latestTimestamp: number
  logicTrack: DegradationProbeTrack | null
  svgTrack: DegradationProbeTrack | null
  latestResults: BoardResultDTO[]
  latestSvgResult: BoardResultDTO | null
  axisSlots: DegradationTimelineSlot[]
}

export type FingerprintTimelineSlot = {
  index: number
  runId: string | null
  startedAt: number
  status: FingerprintSlotStatus
  verdict?: string
  detectedModel?: string
  confidence: number | null
  latencyMs: number
}

export type FingerprintTargetRow = {
  targetKey: string
  groupName: string
  groupLabel: string
  displayName: string
  modelName: string
  reasoningEffort?: string
  latestResult: BoardResultDTO
  slots: FingerprintTimelineSlot[]
  consistentWindows: number
  totalWindows: number
  anomalyWindows: number
  avgLatencyMs: number
}

export function isSvgProbe(
  probeKey: string,
  caseMap: Map<string, ModelLabSelfTestCase>,
  sampleResult?: Pick<BoardResultDTO, 'artifact_type'>
): boolean {
  const info = caseMap.get(probeKey)
  if (info?.renderer === 'svg_sandbox' || info?.category === 'svg') {
    return true
  }
  if (sampleResult?.artifact_type === 'svg') {
    return true
  }
  return probeKey.toLowerCase().includes('svg')
}

function resolveRuns(board: ModelLabBoardData): ModelLabTimelineRun[] {
  const timelineRuns = board.timeline_runs ?? []
  if (timelineRuns.length > 0) {
    return timelineRuns.slice(-TIMELINE_WINDOW_COUNT)
  }
  if (board.run) {
    return [
      {
        run_id: board.run.run_id,
        status: board.run.status,
        started_at: board.run.started_at,
        finished_at: board.run.finished_at,
      },
    ]
  }
  return []
}

function resolvePoints(board: ModelLabBoardData): ModelLabTimelinePoint[] {
  const timelinePoints = board.timeline_points ?? []
  if (timelinePoints.length > 0) {
    return timelinePoints
  }
  return board.results.map((r) => ({
    run_id: r.run_id,
    target_public_id: r.target_public_id,
    display_name: r.display_name,
    model_name: r.model_name,
    group_name: r.group_name,
    probe_key: r.probe_key,
    status: r.status,
    score: r.score,
    verdict: r.verdict,
    detected_model: r.detected_model,
    confidence: r.confidence,
    latency_ms: r.latency_ms,
    created_at: r.created_at,
  }))
}

function aggregateWindowStatus(
  points: ModelLabTimelinePoint[]
): DegradationSlotStatus {
  if (points.length === 0) return 'empty'
  let hasInconclusive = false
  for (const pt of points) {
    if (pt.status === 'failed' || pt.status === 'error') {
      return 'failed'
    }
    if (pt.status !== 'passed') {
      hasInconclusive = true
    }
  }
  return hasInconclusive ? 'inconclusive' : 'passed'
}

function buildDegradationTrack(
  kind: 'logic' | 'svg',
  probeKeys: string[],
  paddedRuns: (ModelLabTimelineRun | null)[],
  pointsByRun: Map<string, ModelLabTimelinePoint[]>
): DegradationProbeTrack | null {
  if (probeKeys.length === 0) return null
  const keySet = new Set(probeKeys)
  let passedWindows = 0
  let totalWindows = 0

  const slots: DegradationTimelineSlot[] = paddedRuns.map((run, index) => {
    if (!run) {
      return {
        index,
        runId: null,
        startedAt: 0,
        status: 'empty',
        score: null,
        latencyMs: 0,
        passedProbes: 0,
        totalProbes: 0,
      }
    }
    const matching = (pointsByRun.get(run.run_id) ?? []).filter((pt) =>
      keySet.has(pt.probe_key)
    )
    if (matching.length === 0) {
      return {
        index,
        runId: run.run_id,
        startedAt: run.started_at || run.finished_at,
        status: 'empty',
        score: null,
        latencyMs: 0,
        passedProbes: 0,
        totalProbes: 0,
      }
    }
    const status = aggregateWindowStatus(matching)
    totalWindows++
    if (status === 'passed') passedWindows++

    let scoreSum = 0
    let scoreCount = 0
    let latencySum = 0
    let passedProbes = 0
    for (const pt of matching) {
      if (pt.status === 'passed') passedProbes++
      if (pt.score != null) {
        scoreSum += pt.score
        scoreCount++
      }
      latencySum += pt.latency_ms
    }

    return {
      index,
      runId: run.run_id,
      startedAt: run.started_at || run.finished_at,
      status,
      score: scoreCount > 0 ? scoreSum / scoreCount : null,
      latencyMs: Math.round(latencySum / matching.length),
      passedProbes,
      totalProbes: matching.length,
    }
  })

  return {
    kind,
    probeKeys,
    singleCaseKey: probeKeys.length === 1 ? probeKeys[0] : null,
    slots,
    passedWindows,
    totalWindows,
  }
}

export function buildDegradationTargetRows(
  board: ModelLabBoardData,
  caseMap: Map<string, ModelLabSelfTestCase>
): DegradationTargetRow[] {
  const runs = resolveRuns(board)
  const points = resolvePoints(board)

  const padCount = Math.max(0, TIMELINE_WINDOW_COUNT - runs.length)
  const paddedRuns: (ModelLabTimelineRun | null)[] = [
    ...Array.from({ length: padCount }, () => null),
    ...runs,
  ]

  const targetOrder: string[] = []
  const targetMeta = new Map<
    string,
    {
      groupName: string
      displayName: string
      modelName: string
      reasoningEffort?: string
    }
  >()
  const latestByTarget = new Map<string, BoardResultDTO[]>()
  const pointsByTargetRun = new Map<
    string,
    Map<string, ModelLabTimelinePoint[]>
  >()
  const probeKeysByTarget = new Map<string, Set<string>>()

  const registerTarget = (
    targetKey: string,
    groupName: string | undefined,
    displayName: string,
    modelName: string,
    reasoningEffort?: string
  ) => {
    const cleanGroup = groupName?.trim() ?? ''
    const existing = targetMeta.get(targetKey)
    if (!existing) {
      targetOrder.push(targetKey)
      targetMeta.set(targetKey, {
        groupName: cleanGroup,
        displayName: displayName || modelName,
        modelName,
        reasoningEffort,
      })
    } else if (!existing.groupName && cleanGroup) {
      existing.groupName = cleanGroup
    }
  }

  for (const res of board.results) {
    const targetKey = res.target_public_id || res.model_name
    registerTarget(
      targetKey,
      res.group_name,
      res.display_name,
      res.model_name,
      res.reasoning_effort
    )
    const list = latestByTarget.get(targetKey) ?? []
    list.push(res)
    latestByTarget.set(targetKey, list)

    const pset = probeKeysByTarget.get(targetKey) ?? new Set<string>()
    pset.add(res.probe_key)
    probeKeysByTarget.set(targetKey, pset)
  }

  for (const pt of points) {
    const targetKey = pt.target_public_id || pt.model_name
    registerTarget(targetKey, pt.group_name, pt.display_name, pt.model_name)

    let runMap = pointsByTargetRun.get(targetKey)
    if (!runMap) {
      runMap = new Map<string, ModelLabTimelinePoint[]>()
      pointsByTargetRun.set(targetKey, runMap)
    }
    const list = runMap.get(pt.run_id) ?? []
    list.push(pt)
    runMap.set(pt.run_id, list)

    const pset = probeKeysByTarget.get(targetKey) ?? new Set<string>()
    pset.add(pt.probe_key)
    probeKeysByTarget.set(targetKey, pset)
  }

  const latestRunId = runs.at(-1)?.run_id ?? null

  return targetOrder.map((targetKey) => {
    const meta = targetMeta.get(targetKey) ?? {
      groupName: '',
      displayName: targetKey,
      modelName: targetKey,
    }
    const latestResults = latestByTarget.get(targetKey) ?? []
    const runMap = pointsByTargetRun.get(targetKey) ?? new Map()
    const probeKeys = [
      ...(probeKeysByTarget.get(targetKey) ?? new Set<string>()),
    ]
    probeKeys.sort((a, b) => {
      const orderA = caseMap.get(a)?.sort_order ?? 999
      const orderB = caseMap.get(b)?.sort_order ?? 999
      if (orderA !== orderB) return orderA - orderB
      return a.localeCompare(b)
    })

    const resultByProbe = new Map<string, BoardResultDTO>()
    for (const r of latestResults) {
      resultByProbe.set(r.probe_key, r)
    }

    const logicKeys: string[] = []
    const svgKeys: string[] = []
    for (const key of probeKeys) {
      if (isSvgProbe(key, caseMap, resultByProbe.get(key))) {
        svgKeys.push(key)
      } else {
        logicKeys.push(key)
      }
    }

    const logicTrack = buildDegradationTrack(
      'logic',
      logicKeys,
      paddedRuns,
      runMap
    )
    const svgTrack = buildDegradationTrack('svg', svgKeys, paddedRuns, runMap)

    let totalChecks = 0
    let passedChecks = 0
    let anomalyCount = 0
    let latencySum = 0
    let latencyCount = 0
    let latestTimestamp = 0

    for (const run of runs) {
      const pts = runMap.get(run.run_id) ?? []
      for (const pt of pts) {
        totalChecks++
        if (pt.status === 'passed') passedChecks++
        if (pt.status === 'failed' || pt.status === 'error') anomalyCount++
        if (pt.latency_ms > 0) {
          latencySum += pt.latency_ms
          latencyCount++
        }
        if (pt.created_at > latestTimestamp) latestTimestamp = pt.created_at
      }
    }

    const successRate =
      totalChecks > 0 ? (passedChecks / totalChecks) * 100 : null
    const avgLatencyMs =
      latencyCount > 0 ? Math.round(latencySum / latencyCount) : 0

    const latestPoints = latestRunId ? (runMap.get(latestRunId) ?? []) : []
    const latestStatus = aggregateWindowStatus(latestPoints)

    let healthStatus: DegradationHealthStatus = 'unknown'
    if (totalChecks > 0) {
      if (
        latestStatus === 'failed' ||
        (successRate !== null && successRate < 75)
      ) {
        healthStatus = 'degraded'
      } else if (
        anomalyCount > 0 ||
        latestStatus === 'inconclusive' ||
        (successRate !== null && successRate < 95)
      ) {
        healthStatus = 'fluctuating'
      } else {
        healthStatus = 'healthy'
      }
    }

    const latestSvgResult =
      latestResults.find(
        (res) => res.artifact_type === 'svg' && Boolean(res.artifact_content)
      ) ??
      latestResults.find((res) => isSvgProbe(res.probe_key, caseMap, res)) ??
      null

    const axisSlots =
      logicTrack?.slots ??
      svgTrack?.slots ??
      paddedRuns.map((run, index) => ({
        index,
        runId: run?.run_id ?? null,
        startedAt: run ? run.started_at || run.finished_at : 0,
        status: 'empty' as const,
        score: null,
        latencyMs: 0,
        passedProbes: 0,
        totalProbes: 0,
      }))

    const groupLabel = meta.groupName || meta.displayName || meta.modelName

    return {
      targetKey,
      groupName: meta.groupName,
      groupLabel,
      displayName: meta.displayName,
      modelName: meta.modelName,
      reasoningEffort: meta.reasoningEffort,
      healthStatus,
      successRate,
      passedChecks,
      totalChecks,
      anomalyCount,
      avgLatencyMs,
      latestRunId,
      latestTimestamp: latestTimestamp || (runs.at(-1)?.started_at ?? 0),
      logicTrack,
      svgTrack,
      latestResults,
      latestSvgResult,
      axisSlots,
    }
  })
}

function mapFingerprintVerdictStatus(verdict?: string): FingerprintSlotStatus {
  if (verdict === 'match') return 'match'
  if (verdict === 'family_match') return 'family_match'
  if (verdict === 'tier_downgrade') return 'tier_downgrade'
  if (verdict === 'mismatch') return 'mismatch'
  return 'inconclusive'
}

export function buildFingerprintTargetRows(
  board: ModelLabBoardData
): FingerprintTargetRow[] {
  const runs = resolveRuns(board)
  const points = resolvePoints(board)

  const padCount = Math.max(0, TIMELINE_WINDOW_COUNT - runs.length)
  const paddedRuns: (ModelLabTimelineRun | null)[] = [
    ...Array.from({ length: padCount }, () => null),
    ...runs,
  ]

  const pointsByTargetRun = new Map<
    string,
    Map<string, ModelLabTimelinePoint>
  >()
  for (const pt of points) {
    const targetKey = pt.target_public_id || pt.model_name
    let runMap = pointsByTargetRun.get(targetKey)
    if (!runMap) {
      runMap = new Map<string, ModelLabTimelinePoint>()
      pointsByTargetRun.set(targetKey, runMap)
    }
    runMap.set(pt.run_id, pt)
  }

  return board.results.map((latestResult) => {
    const targetKey = latestResult.target_public_id || latestResult.model_name
    const runMap = pointsByTargetRun.get(targetKey) ?? new Map()

    let consistentWindows = 0
    let totalWindows = 0
    let anomalyWindows = 0
    let latencySum = 0
    let latencyCount = 0

    const slots: FingerprintTimelineSlot[] = paddedRuns.map((run, index) => {
      if (!run) {
        return {
          index,
          runId: null,
          startedAt: 0,
          status: 'empty',
          confidence: null,
          latencyMs: 0,
        }
      }
      const pt = runMap.get(run.run_id)
      if (!pt) {
        return {
          index,
          runId: run.run_id,
          startedAt: run.started_at || run.finished_at,
          status: 'empty',
          confidence: null,
          latencyMs: 0,
        }
      }
      const status = mapFingerprintVerdictStatus(pt.verdict)
      totalWindows++
      if (status === 'match' || status === 'family_match') {
        consistentWindows++
      }
      if (status === 'tier_downgrade' || status === 'mismatch') {
        anomalyWindows++
      }
      if (pt.latency_ms > 0) {
        latencySum += pt.latency_ms
        latencyCount++
      }
      return {
        index,
        runId: run.run_id,
        startedAt: run.started_at || run.finished_at,
        status,
        verdict: pt.verdict,
        detectedModel: pt.detected_model,
        confidence: pt.confidence ?? null,
        latencyMs: pt.latency_ms,
      }
    })

    const groupName = latestResult.group_name?.trim() ?? ''
    const displayName = latestResult.display_name || latestResult.model_name
    const groupLabel = groupName || displayName || latestResult.model_name

    return {
      targetKey,
      groupName,
      groupLabel,
      displayName,
      modelName: latestResult.model_name,
      reasoningEffort: latestResult.reasoning_effort,
      latestResult,
      slots,
      consistentWindows,
      totalWindows,
      anomalyWindows,
      avgLatencyMs:
        latencyCount > 0
          ? Math.round(latencySum / latencyCount)
          : latestResult.latency_ms,
    }
  })
}

export function formatCompactLatency(ms: number, locale?: string): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms >= 1000) {
    return `${formatNumber(Math.round(ms / 100) / 10, locale)}s`
  }
  return `${formatNumber(Math.round(ms), locale)}ms`
}

export function formatShortTime(unixSeconds: number, locale?: string): string {
  if (!unixSeconds || unixSeconds <= 0) return '—'
  return new Date(unixSeconds * 1000).toLocaleTimeString(locale, {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function formatShortDateTime(
  unixSeconds: number,
  locale?: string
): string {
  if (!unixSeconds || unixSeconds <= 0) return '—'
  return new Date(unixSeconds * 1000).toLocaleString(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function buildTimelineAxisLabels(
  slots: { startedAt: number; runId: string | null }[],
  locale: string | undefined,
  nowLabel: string
): { startLabel: string; midLabels: string[]; endLabel: string } {
  const populated = slots.filter((s) => s.runId && s.startedAt > 0)
  if (populated.length === 0) {
    return { startLabel: '', midLabels: [], endLabel: nowLabel }
  }
  const oldest = populated[0].startedAt
  const newest = populated.at(-1)?.startedAt ?? oldest
  const startLabel = formatShortDateTime(oldest, locale)
  const spanHours = (newest - oldest) / 3600

  if (spanHours >= 8) {
    const halfHours = Math.max(1, Math.round(spanHours / 2))
    const quarterHours = Math.max(1, Math.round(spanHours / 4))
    return {
      startLabel,
      midLabels: [`-${halfHours}h`, `-${quarterHours}h`],
      endLabel: nowLabel,
    }
  }
  if (populated.length >= 4) {
    const mid = populated[Math.floor(populated.length / 2)].startedAt
    return {
      startLabel,
      midLabels: [formatShortTime(mid, locale)],
      endLabel: nowLabel,
    }
  }
  return { startLabel, midLabels: [], endLabel: nowLabel }
}

export function extractRuleAnswerComparison(
  result: BoardResultDTO,
  caseInfo?: ModelLabSelfTestCase
): { expected: string | null; extracted: string | null } {
  const details =
    result.details && typeof result.details === 'object'
      ? (result.details as Record<string, unknown>)
      : null

  const expectedRaw =
    caseInfo?.expected_answer ||
    (typeof details?.expected === 'string' ? details.expected : '')
  let extractedRaw = ''
  if (typeof details?.extracted === 'string') {
    extractedRaw = details.extracted
  } else if (
    typeof details?.extracted_value === 'string' ||
    typeof details?.extracted_value === 'number'
  ) {
    extractedRaw = String(details.extracted_value)
  }

  return {
    expected: expectedRaw.trim() || null,
    extracted: extractedRaw.trim() || null,
  }
}
