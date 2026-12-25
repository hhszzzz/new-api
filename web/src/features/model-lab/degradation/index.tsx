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
import { Link } from '@tanstack/react-router'
import {
  ChevronDown,
  Loader2,
  Maximize2,
  RefreshCw,
  Settings2,
  Sparkles,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import { getModelLabBoard, triggerModelLabInspect } from '../api'
import {
  BoardOverviewBanner,
  type BoardOverviewTone,
} from '../components/board-overview-banner'
import { ModelIdentityCell } from '../components/model-identity-cell'
import { ModelLabNavigation } from '../components/model-lab-navigation'
import { SvgSandboxFrame } from '../components/svg-sandbox-frame'
import {
  modelLabCaseTitle,
  modelLabProbeLabel,
  modelLabResultStatusLabel,
} from '../lib/display'
import {
  buildDegradationTargetRows,
  buildTimelineAxisLabels,
  formatCompactLatency,
  formatShortDateTime,
  formatShortTime,
  type DegradationHealthStatus,
  type DegradationProbeTrack,
  type DegradationSlotStatus,
  type DegradationTargetRow,
} from '../lib/timeline'
import type { ModelLabSelfTestCase, ModelLabTab } from '../types'
import { DegradationRowDetail } from './degradation-row-detail'

function healthBadgeStyle(status: DegradationHealthStatus): {
  box: string
  dot: string
  labelKey: string
} {
  if (status === 'healthy') {
    return {
      box: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
      dot: 'bg-emerald-500',
      labelKey: 'No Degradation',
    }
  }
  if (status === 'fluctuating') {
    return {
      box: 'bg-amber-500/10 text-amber-700 dark:text-amber-400',
      dot: 'bg-amber-500',
      labelKey: 'Fluctuating',
    }
  }
  if (status === 'degraded') {
    return {
      box: 'bg-rose-500/10 text-rose-700 dark:text-rose-400',
      dot: 'bg-rose-500',
      labelKey: 'Suspected Degradation',
    }
  }
  return {
    box: 'bg-muted/60 text-muted-foreground',
    dot: 'bg-muted-foreground/60',
    labelKey: 'Pending',
  }
}

function slotBarClass(status: DegradationSlotStatus): string {
  if (status === 'passed') {
    return 'bg-emerald-500 hover:bg-emerald-400 dark:bg-emerald-500/90 dark:hover:bg-emerald-400'
  }
  if (status === 'failed') {
    return 'bg-rose-500 hover:bg-rose-400'
  }
  if (status === 'inconclusive') {
    return 'bg-amber-500 hover:bg-amber-400'
  }
  return 'bg-muted/70'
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

function DegradationTrackStrip(props: {
  track: DegradationProbeTrack
  rowLabel: string
  caseMap: Map<string, ModelLabSelfTestCase>
  locale?: string
  selectedRunId: string | null
  onSelectRun: (runId: string) => void
}) {
  const { t } = useTranslation()
  const singleCase = props.track.singleCaseKey
    ? props.caseMap.get(props.track.singleCaseKey)
    : undefined

  let title: string
  let subtitle: string
  if (props.track.kind === 'svg') {
    title = t('SVG Artwork')
    subtitle = 'ARTWORK'
  } else if (singleCase) {
    title = modelLabCaseTitle(singleCase.title, t)
    subtitle = singleCase.expected_answer
      ? `${singleCase.category.toUpperCase()} · =${singleCase.expected_answer}`
      : singleCase.category.toUpperCase()
  } else {
    title = t('Logic Reasoning')
    subtitle = t('{{count}} probes', { count: props.track.probeKeys.length })
  }

  return (
    <div className='flex flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-3'>
      <div className='flex items-baseline justify-between gap-2 sm:block sm:w-28 sm:shrink-0'>
        <div className='min-w-0'>
          <div className='truncate text-xs font-medium' title={title}>
            {title}
          </div>
          <div className='text-muted-foreground truncate font-mono text-[10px] tracking-tight'>
            {subtitle}
          </div>
        </div>
        <div className='shrink-0 font-mono text-xs tabular-nums sm:hidden'>
          <span className='text-foreground font-semibold'>
            {props.track.passedWindows}
          </span>
          <span className='text-muted-foreground'>
            /{props.track.totalWindows}
          </span>
        </div>
      </div>

      <div className='grid min-w-0 flex-1 grid-cols-[repeat(48,minmax(0,1fr))] gap-[1.5px] sm:gap-[2px]'>
        {props.track.slots.map((slot) => {
          if (slot.status === 'empty' || !slot.runId) {
            return (
              <span
                key={slot.index}
                className='bg-muted/60 h-6 rounded-[2px]'
                aria-hidden='true'
              />
            )
          }
          const runId = slot.runId
          const isSelected = props.selectedRunId === runId
          const timeText = formatShortDateTime(slot.startedAt, props.locale)
          const statusText = modelLabResultStatusLabel(slot.status, t)
          const latencyText = formatCompactLatency(slot.latencyMs, props.locale)
          const tooltip = `${timeText} · ${statusText} (${latencyText})`
          return (
            <button
              key={slot.index}
              type='button'
              title={tooltip}
              aria-label={`${props.rowLabel} ${title} ${timeText} ${statusText}`}
              aria-pressed={isSelected}
              onClick={() => props.onSelectRun(runId)}
              className={cn(
                'focus-visible:ring-ring h-6 cursor-pointer rounded-[2px] transition-all focus-visible:ring-2 focus-visible:outline-none',
                slotBarClass(slot.status),
                isSelected &&
                  'ring-primary ring-offset-card scale-y-110 ring-2 ring-offset-1'
              )}
            />
          )
        })}
      </div>

      <div className='hidden w-11 shrink-0 text-right font-mono text-xs tabular-nums sm:block'>
        <span className='text-foreground font-semibold'>
          {props.track.passedWindows}
        </span>
        <span className='text-muted-foreground'>
          /{props.track.totalWindows}
        </span>
      </div>
    </div>
  )
}

export function DegradationTestPage(props?: {
  activeTab?: ModelLabTab
  onTabChange?: (tab: ModelLabTab) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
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
  let topTimeText: string | null = null
  if (nextRunAt > 0) {
    topTimeText = t('Next test {{time}}', {
      time: formatShortTime(nextRunAt, locale),
    })
  } else if (summaryMeta.lastUpdated > 0) {
    topTimeText = t('Last test {{time}}', {
      time: formatShortDateTime(summaryMeta.lastUpdated, locale),
    })
  }
  const overviewSubtitle = [scheduleSummary, topTimeText]
    .filter(Boolean)
    .join(' · ')

  let overviewTone: BoardOverviewTone = 'healthy'
  let overviewTitle = t('All models stable')
  if (summaryMeta.degradedCount > 0) {
    overviewTone = 'danger'
    overviewTitle = t('{{count}} models suspected degraded', {
      count: summaryMeta.degradedCount,
    })
  } else if (summaryMeta.fluctuatingCount > 0) {
    overviewTone = 'warning'
    overviewTitle = t('{{count}} models fluctuating', {
      count: summaryMeta.fluctuatingCount,
    })
  }
  const normalCount = targetRows.length - summaryMeta.degradedCount
  const alertCount =
    summaryMeta.degradedCount > 0
      ? summaryMeta.degradedCount
      : summaryMeta.fluctuatingCount
  const healthyDisplayCount =
    summaryMeta.degradedCount > 0 ? normalCount : summaryMeta.healthyCount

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

  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>{t('Degradation Test')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {canManage ? (
          <>
            <Button
              size='sm'
              variant='outline'
              disabled={inspectMutation.isPending || isInspecting}
              onClick={() => inspectMutation.mutate()}
            >
              {inspectMutation.isPending || isInspecting ? (
                <Loader2 className='mr-1.5 size-4 animate-spin' />
              ) : (
                <RefreshCw className='mr-1.5 size-4' />
              )}
              {isInspecting
                ? t('Inspecting ({{done}}/{{total}})', {
                    done: activeTask?.processed ?? 0,
                    total: activeTask?.total ?? 0,
                  })
                : t('Run Inspection Now')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              render={
                <Link
                  to='/system-settings/operations/$section'
                  params={{ section: 'model-lab' }}
                />
              }
            >
              <Settings2 className='mr-1.5 size-4' />
              {t('Manage Model Lab')}
            </Button>
          </>
        ) : null}
      </SectionPageLayout.Actions>

      <SectionPageLayout.Content>
        {props?.activeTab && props.onTabChange ? (
          <div className='mb-4'>
            <ModelLabNavigation
              activeTab={props.activeTab}
              onTabChange={props.onTabChange}
            />
          </div>
        ) : null}
        {boardQuery.isLoading ? <LoadingState /> : null}
        {boardQuery.isError ? (
          <ErrorState
            description={
              boardQuery.error instanceof Error
                ? boardQuery.error.message
                : undefined
            }
            onRetry={() => void boardQuery.refetch()}
          />
        ) : null}

        {!boardQuery.isLoading && !boardQuery.isError ? (
          <div className='space-y-4'>
            {targetRows.length > 0 ? (
              <BoardOverviewBanner
                tone={overviewTone}
                title={overviewTitle}
                subtitle={overviewSubtitle}
                metrics={[
                  {
                    key: 'models',
                    label: t('Inspected Models'),
                    value: formatNumber(targetRows.length, locale),
                    caption: t('{{count}} windows', {
                      count: summaryMeta.windowCount,
                    }),
                  },
                  {
                    key: 'health',
                    label: t('Healthy / Alerts'),
                    value: (
                      <span>
                        <span className='text-emerald-600 dark:text-emerald-400'>
                          {formatNumber(healthyDisplayCount, locale)}
                        </span>
                        <span className='text-muted-foreground mx-1 font-normal'>
                          /
                        </span>
                        <span
                          className={cn(
                            summaryMeta.degradedCount > 0 &&
                              'text-rose-600 dark:text-rose-400',
                            summaryMeta.degradedCount === 0 &&
                              summaryMeta.fluctuatingCount > 0 &&
                              'text-amber-600 dark:text-amber-400',
                            alertCount === 0 && 'text-muted-foreground'
                          )}
                        >
                          {formatNumber(alertCount, locale)}
                        </span>
                      </span>
                    ),
                    caption: t('Live status'),
                  },
                  {
                    key: 'pass-rate',
                    label: t('Overall Pass Rate'),
                    value:
                      summaryMeta.overallPassRate != null
                        ? `${formatNumber(
                            Math.round(summaryMeta.overallPassRate * 10) / 10,
                            locale
                          )}%`
                        : '—',
                    caption: t('{{count}} checks', {
                      count: summaryMeta.totalChecks,
                    }),
                  },
                  {
                    key: 'latency',
                    label: t('Avg Latency'),
                    value: formatCompactLatency(
                      summaryMeta.avgLatencyMs,
                      locale
                    ),
                    caption:
                      summaryMeta.lastUpdated > 0
                        ? t('Last test {{time}}', {
                            time: formatShortTime(
                              summaryMeta.lastUpdated,
                              locale
                            ),
                          })
                        : undefined,
                  },
                ]}
              />
            ) : null}

            {targetRows.length === 0 ? (
              <EmptyState
                bordered
                icon={Sparkles}
                title={t('No inspection data yet')}
                description={t(
                  'Configure inspection targets in Model Lab settings and trigger an inspection to populate the board.'
                )}
              />
            ) : (
              <div className='bg-card divide-y overflow-hidden rounded-xl border'>
                {targetRows.map((row) => {
                  const isExpanded = expanded?.targetKey === row.targetKey
                  const selectedRunId = isExpanded ? expanded.runId : null
                  const health = healthBadgeStyle(row.healthStatus)
                  const axis = buildTimelineAxisLabels(
                    row.axisSlots,
                    locale,
                    t('Now')
                  )
                  const svgResult = row.latestSvgResult
                  const svgCase = svgResult
                    ? caseMap.get(svgResult.probe_key)
                    : undefined
                  let svgTitle = ''
                  if (svgResult) {
                    svgTitle = svgCase
                      ? modelLabCaseTitle(svgCase.title, t)
                      : modelLabProbeLabel(
                          svgResult.probe_key,
                          svgResult.probe_label,
                          t
                        )
                  }

                  const rowTimeLabel =
                    nextRunAt > 0
                      ? t('Next test {{time}}', {
                          time: formatShortTime(nextRunAt, locale),
                        })
                      : t('Last test {{time}}', {
                          time: formatShortTime(row.latestTimestamp, locale),
                        })

                  return (
                    <article key={row.targetKey} className='transition-colors'>
                      <div className='grid gap-5 px-5 py-5 lg:grid-cols-[276px_minmax(0,1fr)_224px] lg:items-center'>
                        {/* Left column: group & model ID, status & schedule pill, 3-cell compact stats */}
                        <div className='min-w-0 space-y-2.5'>
                          <div className='flex items-start justify-between gap-2'>
                            <button
                              type='button'
                              onClick={() => handleToggleRow(row)}
                              className='focus-visible:ring-ring min-w-0 cursor-pointer rounded-md text-left focus-visible:ring-2 focus-visible:outline-none'
                            >
                              <ModelIdentityCell
                                modelName={row.modelName}
                                groupName={row.groupName}
                                displayName={row.displayName}
                                iconFramed
                              />
                            </button>
                            <Button
                              type='button'
                              size='icon'
                              variant='ghost'
                              className='text-muted-foreground size-7 shrink-0'
                              aria-label={t(
                                isExpanded
                                  ? 'Collapse details for {{model}}'
                                  : 'Expand details for {{model}}',
                                { model: row.groupLabel }
                              )}
                              aria-expanded={isExpanded}
                              onClick={() => handleToggleRow(row)}
                            >
                              <ChevronDown
                                className={cn(
                                  'size-4 transition-transform',
                                  isExpanded && 'rotate-180'
                                )}
                              />
                            </Button>
                          </div>

                          <div className='inline-flex max-w-full flex-wrap items-center divide-x overflow-hidden rounded-md border text-[11px]'>
                            <span
                              className={cn(
                                'inline-flex items-center gap-1.5 px-2 py-0.5 font-medium',
                                health.box
                              )}
                            >
                              <span
                                className={cn(
                                  'size-1.5 rounded-[2px]',
                                  health.dot
                                )}
                                aria-hidden='true'
                              />
                              {t(health.labelKey)}
                            </span>
                            {cadencePill ? (
                              <span className='text-muted-foreground px-2 py-0.5'>
                                {cadencePill}
                              </span>
                            ) : null}
                            <span className='text-muted-foreground px-2 py-0.5 tabular-nums'>
                              {rowTimeLabel}
                            </span>
                          </div>

                          <div className='bg-background/60 grid grid-cols-3 divide-x overflow-hidden rounded-lg border'>
                            <div className='px-2.5 py-2'>
                              <div className='text-muted-foreground truncate text-[11px]'>
                                {t('Success Rate')}
                              </div>
                              <div className='mt-0.5 font-mono text-sm font-semibold tabular-nums'>
                                {row.successRate != null
                                  ? `${formatNumber(Math.round(row.successRate), locale)}%`
                                  : '—'}
                              </div>
                            </div>
                            <div className='px-2.5 py-2'>
                              <div className='text-muted-foreground truncate text-[11px]'>
                                {t('Anomalies')}
                              </div>
                              <div
                                className={cn(
                                  'mt-0.5 font-mono text-sm font-semibold tabular-nums',
                                  row.anomalyCount > 0 &&
                                    'text-rose-600 dark:text-rose-400'
                                )}
                              >
                                {formatNumber(row.anomalyCount, locale)}
                              </div>
                            </div>
                            <div className='px-2.5 py-2'>
                              <div className='text-muted-foreground truncate text-[11px]'>
                                {t('Avg Latency')}
                              </div>
                              <div className='mt-0.5 font-mono text-sm font-semibold tabular-nums'>
                                {formatCompactLatency(row.avgLatencyMs, locale)}
                              </div>
                            </div>
                          </div>
                        </div>

                        {/* Middle column: 48-window historical uptime bars */}
                        <div className='min-w-0 space-y-2.5'>
                          {row.logicTrack ? (
                            <DegradationTrackStrip
                              track={row.logicTrack}
                              rowLabel={row.groupLabel}
                              caseMap={caseMap}
                              locale={locale}
                              selectedRunId={selectedRunId}
                              onSelectRun={(runId) =>
                                handleSelectWindow(row.targetKey, runId)
                              }
                            />
                          ) : null}

                          {row.svgTrack ? (
                            <DegradationTrackStrip
                              track={row.svgTrack}
                              rowLabel={row.groupLabel}
                              caseMap={caseMap}
                              locale={locale}
                              selectedRunId={selectedRunId}
                              onSelectRun={(runId) =>
                                handleSelectWindow(row.targetKey, runId)
                              }
                            />
                          ) : null}

                          {axis.startLabel ? (
                            <div className='text-muted-foreground pt-0.5 font-mono text-[11px] tabular-nums sm:pr-14 sm:pl-[7.75rem]'>
                              <div className='relative flex items-center justify-between'>
                                <span>{axis.startLabel}</span>
                                {axis.midLabels[0] ? (
                                  <span className='hidden sm:absolute sm:left-1/2 sm:inline sm:-translate-x-1/2'>
                                    {axis.midLabels[0]}
                                  </span>
                                ) : null}
                                {axis.midLabels[1] ? (
                                  <span className='hidden sm:absolute sm:left-3/4 sm:inline sm:-translate-x-1/2'>
                                    {axis.midLabels[1]}
                                  </span>
                                ) : null}
                                <span>{axis.endLabel}</span>
                              </div>
                            </div>
                          ) : null}
                        </div>

                        {/* Right column: latest SVG artwork thumbnail */}
                        <div className='min-w-0'>
                          {svgResult?.artifact_content ? (
                            <div className='space-y-2'>
                              <button
                                type='button'
                                onClick={() => handleToggleRow(row)}
                                aria-label={`${row.groupLabel} ${svgTitle}`}
                                className='group focus-visible:ring-ring relative block w-full cursor-pointer overflow-hidden rounded-lg border text-left focus-visible:ring-2 focus-visible:outline-none'
                              >
                                <SvgSandboxFrame
                                  svg={svgResult.artifact_content}
                                  title={`${row.groupLabel} ${svgTitle}`}
                                  heightClassName='aspect-[16/10] w-full'
                                  compact
                                  interactive={false}
                                  className='rounded-none border-0'
                                />
                                <span
                                  className='bg-background/85 text-foreground absolute top-2 right-2 flex size-6 items-center justify-center rounded-md border opacity-0 shadow-xs backdrop-blur-xs transition-opacity group-hover:opacity-100'
                                  aria-hidden='true'
                                >
                                  <Maximize2 className='size-3' />
                                </span>
                              </button>
                              <div className='space-y-0.5 text-xs'>
                                <div className='flex items-center justify-between gap-2'>
                                  <span
                                    className='text-foreground truncate font-medium'
                                    title={svgTitle}
                                  >
                                    {svgTitle}
                                  </span>
                                  <span className='text-muted-foreground shrink-0 font-mono tabular-nums'>
                                    {formatCompactLatency(
                                      svgResult.latency_ms,
                                      locale
                                    )}
                                  </span>
                                </div>
                                <div className='text-muted-foreground flex items-center justify-between gap-2 text-[11px] tabular-nums'>
                                  <span>
                                    {formatShortDateTime(
                                      svgResult.created_at,
                                      locale
                                    )}
                                  </span>
                                  <span
                                    className='truncate'
                                    title={row.groupLabel}
                                  >
                                    {row.groupLabel}
                                  </span>
                                </div>
                              </div>
                            </div>
                          ) : (
                            <button
                              type='button'
                              onClick={() => handleToggleRow(row)}
                              className='bg-muted/20 hover:bg-muted/40 flex h-28 w-full flex-col items-center justify-center gap-1 rounded-lg border border-dashed text-center transition-colors'
                            >
                              <span className='text-muted-foreground text-xs'>
                                {t('Inspect latest window')}
                              </span>
                              <span className='text-foreground font-mono text-xs font-medium tabular-nums'>
                                {formatShortDateTime(
                                  row.latestTimestamp,
                                  locale
                                )}
                              </span>
                            </button>
                          )}
                        </div>
                      </div>

                      {isExpanded && selectedRunId ? (
                        <DegradationRowDetail
                          key={`${row.targetKey}-${selectedRunId}`}
                          row={row}
                          runId={selectedRunId}
                          caseMap={caseMap}
                          onClose={() => setExpanded(null)}
                        />
                      ) : null}
                    </article>
                  )
                })}
              </div>
            )}
          </div>
        ) : null}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
