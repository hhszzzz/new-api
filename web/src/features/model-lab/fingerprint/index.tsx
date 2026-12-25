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
  Fingerprint,
  Info,
  Loader2,
  RefreshCw,
  Settings2,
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
import { CandidateBars } from '../components/candidate-bars'
import { ModelIdentityCell } from '../components/model-identity-cell'
import { ModelLabNavigation } from '../components/model-lab-navigation'
import { FingerprintVerdictBadge } from '../components/result-status-badge'
import {
  buildFingerprintTargetRows,
  formatCompactLatency,
  formatShortDateTime,
  formatShortTime,
  type FingerprintSlotStatus,
  type FingerprintTargetRow,
} from '../lib/timeline'
import type { BoardResultDTO, FingerprintDetails, ModelLabTab } from '../types'
import { FingerprintRowDetail } from './fingerprint-row-detail'

function asFingerprintDetails(
  details: BoardResultDTO['details']
): FingerprintDetails | null {
  if (!details || typeof details !== 'object') return null
  return details as FingerprintDetails
}

function fingerprintSlotBarClass(status: FingerprintSlotStatus): string {
  if (status === 'match') {
    return 'bg-emerald-500 hover:bg-emerald-400'
  }
  if (status === 'family_match') {
    return 'bg-sky-500 hover:bg-sky-400'
  }
  if (status === 'tier_downgrade') {
    return 'bg-orange-500 hover:bg-orange-400'
  }
  if (status === 'mismatch') {
    return 'bg-rose-500 hover:bg-rose-400'
  }
  if (status === 'inconclusive') {
    return 'bg-amber-500 hover:bg-amber-400'
  }
  return 'bg-muted/60'
}

function fingerprintVerdictLabelKey(verdict?: string): string {
  if (verdict === 'match') return 'Match'
  if (verdict === 'family_match') return 'Same Family'
  if (verdict === 'tier_downgrade') return 'Tier Downgrade'
  if (verdict === 'mismatch') return 'Suspected Mismatch'
  if (verdict === 'insufficient_data') return 'Insufficient Data'
  return 'Inconclusive'
}

export function FingerprintTestPage(props?: {
  activeTab?: ModelLabTab
  onTabChange?: (tab: ModelLabTab) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const boardQuery = useQuery({
    queryKey: ['model-lab', 'board', 'fingerprint'],
    queryFn: () => getModelLabBoard('fingerprint'),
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
    mutationFn: () => triggerModelLabInspect('fingerprint'),
    onSuccess: (data) => {
      toast.success(
        t('Inspection task queued ({{taskId}})', { taskId: data.task_id })
      )
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'board', 'fingerprint'],
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to trigger inspection'))
    },
  })

  const targetRows = useMemo<FingerprintTargetRow[]>(() => {
    if (!boardData) return []
    return buildFingerprintTargetRows(boardData)
  }, [boardData])

  const [expanded, setExpanded] = useState<{
    targetKey: string
    runId: string
  } | null>(null)

  const summaryStats = useMemo(() => {
    let matched = 0
    let mismatched = 0
    let consistentChecks = 0
    let totalChecks = 0
    for (const row of targetRows) {
      const v = row.latestResult.verdict
      if (v === 'match' || v === 'family_match') matched++
      if (v === 'tier_downgrade' || v === 'mismatch') mismatched++
      consistentChecks += row.consistentWindows
      totalChecks += row.totalWindows
    }
    const lastUpdated =
      boardData?.run?.finished_at || boardData?.run?.started_at || 0
    const consistencyRate =
      totalChecks > 0 ? (consistentChecks / totalChecks) * 100 : null
    const windowCount = Math.max(
      boardData?.timeline_runs?.length ?? 0,
      boardData?.run ? 1 : 0
    )
    return {
      total: targetRows.length,
      matched,
      mismatched,
      consistentChecks,
      totalChecks,
      consistencyRate,
      windowCount,
      lastUpdated,
      bankBuiltAt:
        boardData?.bank_built_at || boardData?.run?.bank_built_at || '',
    }
  }, [
    boardData?.bank_built_at,
    boardData?.run,
    boardData?.timeline_runs?.length,
    targetRows,
  ])

  const scheduleSummary = useMemo(() => {
    const enabled = boardData?.schedule?.enabled
    const minutes = boardData?.schedule?.interval_minutes
    if (!enabled || !minutes || minutes <= 0) return null
    if (minutes >= 60 && minutes % 60 === 0) {
      return t('Auto-tested every {{hours}}h', { hours: minutes / 60 })
    }
    return t('Auto-tested every {{minutes}} min', { minutes })
  }, [boardData?.schedule?.enabled, boardData?.schedule?.interval_minutes, t])

  const nextRunAt =
    boardData?.schedule?.enabled && (boardData.schedule.next_run_at ?? 0) > 0
      ? boardData.schedule.next_run_at
      : 0
  let topTimeText: string | null = null
  if (nextRunAt > 0) {
    topTimeText = t('Next test {{time}}', {
      time: formatShortTime(nextRunAt, locale),
    })
  } else if (summaryStats.lastUpdated > 0) {
    topTimeText = t('Last test {{time}}', {
      time: formatShortDateTime(summaryStats.lastUpdated, locale),
    })
  }
  const overviewSubtitle = [scheduleSummary, topTimeText]
    .filter(Boolean)
    .join(' · ')
  const overviewTone: BoardOverviewTone =
    summaryStats.mismatched > 0 ? 'warning' : 'healthy'
  const overviewTitle =
    summaryStats.mismatched > 0
      ? t('{{count}} models suspected mismatch', {
          count: summaryStats.mismatched,
        })
      : t('All model fingerprints verified')

  const handleToggleRow = (row: FingerprintTargetRow) => {
    setExpanded((prev) =>
      prev?.targetKey === row.targetKey
        ? null
        : { targetKey: row.targetKey, runId: row.latestResult.run_id }
    )
  }

  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>
        {t('Fingerprint Detection')}
      </SectionPageLayout.Title>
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
                    value: formatNumber(summaryStats.total, locale),
                    caption: t('{{count}} windows', {
                      count: summaryStats.windowCount,
                    }),
                  },
                  {
                    key: 'verdict',
                    label: t('Matched / Alerts'),
                    value: (
                      <span>
                        <span className='text-emerald-600 dark:text-emerald-400'>
                          {formatNumber(summaryStats.matched, locale)}
                        </span>
                        <span className='text-muted-foreground mx-1 font-normal'>
                          /
                        </span>
                        <span
                          className={cn(
                            summaryStats.mismatched > 0
                              ? 'text-orange-600 dark:text-orange-400'
                              : 'text-muted-foreground'
                          )}
                        >
                          {formatNumber(summaryStats.mismatched, locale)}
                        </span>
                      </span>
                    ),
                    caption: t('Top-probability match'),
                  },
                  {
                    key: 'consistency',
                    label: t('Consistency Rate'),
                    value:
                      summaryStats.consistencyRate != null
                        ? `${formatNumber(
                            Math.round(summaryStats.consistencyRate * 10) / 10,
                            locale
                          )}%`
                        : '—',
                    caption: t('{{count}} checks', {
                      count: summaryStats.totalChecks,
                    }),
                  },
                  {
                    key: 'bank',
                    label: t('Reference Bank'),
                    value: summaryStats.bankBuiltAt || '—',
                    caption: 'lm-detector',
                  },
                ]}
              />
            ) : null}

            {targetRows.length === 0 ? (
              <EmptyState
                bordered
                icon={Fingerprint}
                title={t('No fingerprint inspection data yet')}
                description={t(
                  'Configure inspection targets with the fingerprint suite enabled and run an inspection.'
                )}
              />
            ) : (
              <div className='bg-card divide-y overflow-hidden rounded-xl border'>
                {/* Subtle desktop column headers */}
                <div className='bg-muted/25 text-muted-foreground hidden items-center gap-4 px-5 py-2.5 text-xs font-medium lg:grid lg:grid-cols-[224px_180px_minmax(0,1fr)_228px_104px_32px]'>
                  <span>{t('Group & Model')}</span>
                  <span>{t('Predicted Identity')}</span>
                  <span>{t('Confidence & Top Candidates')}</span>
                  <span>{t('48-Window Consistency')}</span>
                  <span>{t('Tokenizer')}</span>
                  <span aria-hidden='true' />
                </div>

                {targetRows.map((row) => {
                  const res = row.latestResult
                  const details = asFingerprintDetails(res.details)
                  const topCands = (details?.candidates ?? []).slice(0, 3)
                  const isExpanded = expanded?.targetKey === row.targetKey
                  const selectedRunId = isExpanded ? expanded.runId : null

                  return (
                    <article key={row.targetKey}>
                      <div className='hover:bg-muted/20 grid items-center gap-4 px-5 py-4 transition-colors lg:grid-cols-[224px_180px_minmax(0,1fr)_228px_104px_32px]'>
                        {/* Col 1: Group & Model ID */}
                        <div className='flex items-center justify-between gap-2 lg:block'>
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
                            className='text-muted-foreground size-7 shrink-0 lg:hidden'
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

                        {/* Col 2: Predicted identity + verdict */}
                        <div className='flex flex-wrap items-center gap-2 lg:flex-col lg:items-start lg:gap-1.5'>
                          <span className='truncate text-sm font-medium'>
                            {details?.prediction_name ||
                              res.detected_model ||
                              '—'}
                          </span>
                          <FingerprintVerdictBadge verdict={res.verdict} />
                        </div>

                        {/* Col 3: Confidence + Top-3 candidate bars */}
                        <div className='min-w-0 space-y-1.5'>
                          {topCands.length > 0 ? (
                            <CandidateBars
                              candidates={topCands}
                              maxItems={3}
                              locale={locale}
                              verdict={res.verdict}
                              compact
                            />
                          ) : (
                            <div className='flex items-center justify-between text-xs'>
                              <span className='text-muted-foreground lg:hidden'>
                                {t('Confidence')}
                              </span>
                              <span className='font-mono font-semibold tabular-nums'>
                                {res.confidence != null
                                  ? `${formatNumber(
                                      Math.round(res.confidence * 1000) / 10,
                                      locale
                                    )}%`
                                  : '—'}
                              </span>
                            </div>
                          )}
                        </div>

                        {/* Col 4: 48-window consistency mini bar strip */}
                        <div className='min-w-0 space-y-1.5'>
                          <div className='grid grid-cols-[repeat(48,minmax(0,1fr))] gap-[1.5px]'>
                            {row.slots.map((slot) => {
                              if (slot.status === 'empty' || !slot.runId) {
                                return (
                                  <span
                                    key={slot.index}
                                    className='bg-muted/60 h-5 rounded-[1.5px]'
                                    aria-hidden='true'
                                  />
                                )
                              }
                              const runId = slot.runId
                              const isSelected = selectedRunId === runId
                              const timeText = formatShortDateTime(
                                slot.startedAt,
                                locale
                              )
                              const verdictText = t(
                                fingerprintVerdictLabelKey(slot.verdict)
                              )
                              return (
                                <button
                                  key={slot.index}
                                  type='button'
                                  title={`${timeText} · ${verdictText}`}
                                  aria-label={`${row.groupLabel} ${timeText} ${verdictText}`}
                                  aria-pressed={isSelected}
                                  onClick={() =>
                                    setExpanded({
                                      targetKey: row.targetKey,
                                      runId,
                                    })
                                  }
                                  className={cn(
                                    'focus-visible:ring-ring h-5 cursor-pointer rounded-[1.5px] transition-all focus-visible:ring-2 focus-visible:outline-none',
                                    fingerprintSlotBarClass(slot.status),
                                    isSelected &&
                                      'ring-primary ring-offset-card scale-y-110 ring-2 ring-offset-1'
                                  )}
                                />
                              )
                            })}
                          </div>
                          <div className='text-muted-foreground flex items-center justify-between font-mono text-[11px] tabular-nums'>
                            <span>
                              <span className='text-foreground font-medium'>
                                {row.consistentWindows}
                              </span>
                              /{row.totalWindows}
                            </span>
                            <span>
                              {formatCompactLatency(row.avgLatencyMs, locale)}
                            </span>
                          </div>
                        </div>

                        {/* Col 5: Tokenizer */}
                        <div className='min-w-0'>
                          {details?.tokenizer_probe?.top_family ? (
                            <span
                              className='text-muted-foreground block truncate font-mono text-xs'
                              title={details.tokenizer_probe.top_family}
                            >
                              {details.tokenizer_probe.top_family}
                            </span>
                          ) : (
                            <span className='text-muted-foreground text-xs'>
                              —
                            </span>
                          )}
                        </div>

                        {/* Col 6: Desktop expand chevron */}
                        <div className='hidden justify-end lg:flex'>
                          <Button
                            type='button'
                            size='icon'
                            variant='ghost'
                            className='text-muted-foreground size-7'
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
                      </div>

                      {isExpanded && selectedRunId ? (
                        <FingerprintRowDetail
                          key={`${row.targetKey}-${selectedRunId}`}
                          row={row}
                          runId={selectedRunId}
                          onClose={() => setExpanded(null)}
                        />
                      ) : null}
                    </article>
                  )
                })}
              </div>
            )}

            <p className='text-muted-foreground flex items-start gap-2 px-1 text-xs leading-relaxed'>
              <Info className='mt-0.5 size-3.5 shrink-0' aria-hidden='true' />
              <span>
                {t(
                  'Fingerprint detection compares first-instinct integer distributions against the lm-detector reference bank (plus optional tokenizer signals). New releases, quantized checkpoints, or reasoning modes not yet in the bank may yield inconclusive or family-level verdicts.'
                )}
              </span>
            </p>
          </div>
        ) : null}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
