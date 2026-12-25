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
import { ChevronDown, Maximize2, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { ModelIdentityCell } from '../../components/model-identity-cell'
import { SvgSandboxFrame } from '../../components/svg-sandbox-frame'
import { modelLabCaseTitle, modelLabProbeLabel } from '../../lib/display'
import {
  buildTimelineAxisLabels,
  formatCompactLatency,
  formatShortDateTime,
  formatShortTime,
  type DegradationHealthStatus,
  type DegradationTargetRow,
} from '../../lib/timeline'
import type { ModelLabSelfTestCase } from '../../types'
import { DegradationRowDetail } from '../degradation-row-detail'
import { DegradationTrackStrip } from './degradation-track-strip'

function healthBadgeStyle(status: DegradationHealthStatus): {
  box: string
  dot: string
  labelKey: string
} {
  if (status === 'healthy') {
    return {
      box: 'bg-success/10 text-success',
      dot: 'bg-success',
      labelKey: 'No Degradation',
    }
  }
  if (status === 'fluctuating') {
    return {
      box: 'bg-warning/10 text-warning',
      dot: 'bg-warning',
      labelKey: 'Fluctuating',
    }
  }
  if (status === 'degraded') {
    return {
      box: 'bg-destructive/10 text-destructive',
      dot: 'bg-destructive',
      labelKey: 'Suspected Degradation',
    }
  }
  return {
    box: 'bg-muted/60 text-muted-foreground',
    dot: 'bg-muted-foreground/60',
    labelKey: 'Pending',
  }
}

export function DegradationTargetList(props: {
  rows: DegradationTargetRow[]
  caseMap: Map<string, ModelLabSelfTestCase>
  locale?: string
  cadencePill: string | null
  nextRunAt: number
  expanded: { targetKey: string; runId: string } | null
  onToggleRow: (row: DegradationTargetRow) => void
  onSelectWindow: (targetKey: string, runId: string) => void
  onCloseDetails: () => void
}) {
  const { t } = useTranslation()
  const targetRows = props.rows
  const caseMap = props.caseMap
  const locale = props.locale
  const cadencePill = props.cadencePill
  const nextRunAt = props.nextRunAt
  const expanded = props.expanded
  const handleToggleRow = props.onToggleRow
  const handleSelectWindow = props.onSelectWindow
  return targetRows.length === 0 ? (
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
        const axis = buildTimelineAxisLabels(row.axisSlots, locale, t('Now'))
        const svgResult = row.latestSvgResult
        const svgCase = svgResult ? caseMap.get(svgResult.probe_key) : undefined
        let svgTitle = ''
        if (svgResult) {
          svgTitle = svgCase
            ? modelLabCaseTitle(svgCase.title, t)
            : modelLabProbeLabel(svgResult.probe_key, svgResult.probe_label, t)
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
                      className={cn('size-1.5 rounded-[2px]', health.dot)}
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
                        row.anomalyCount > 0 && 'text-destructive'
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
                          {formatCompactLatency(svgResult.latency_ms, locale)}
                        </span>
                      </div>
                      <div className='text-muted-foreground flex items-center justify-between gap-2 text-[11px] tabular-nums'>
                        <span>
                          {formatShortDateTime(svgResult.created_at, locale)}
                        </span>
                        <span className='truncate' title={row.groupLabel}>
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
                      {formatShortDateTime(row.latestTimestamp, locale)}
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
                onClose={props.onCloseDetails}
              />
            ) : null}
          </article>
        )
      })}
    </div>
  )
}
