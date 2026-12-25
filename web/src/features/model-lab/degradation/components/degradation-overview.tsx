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
import { useTranslation } from 'react-i18next'

import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  BoardOverviewBanner,
  type BoardOverviewTone,
} from '../../components/board-overview-banner'
import {
  formatCompactLatency,
  formatShortDateTime,
  formatShortTime,
  type DegradationTargetRow,
} from '../../lib/timeline'
import type { DegradationSummaryMeta } from '../use-degradation-test-board'

export function DegradationOverview(props: {
  rows: DegradationTargetRow[]
  summaryMeta: DegradationSummaryMeta
  scheduleSummary: string | null
  nextRunAt: number
  locale?: string
}) {
  const { t } = useTranslation()
  const targetRows = props.rows
  const summaryMeta = props.summaryMeta
  const locale = props.locale
  const scheduleSummary = props.scheduleSummary
  const nextRunAt = props.nextRunAt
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
  if (targetRows.length === 0) return null
  return (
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
              <span className='text-success'>
                {formatNumber(healthyDisplayCount, locale)}
              </span>
              <span className='text-muted-foreground mx-1 font-normal'>/</span>
              <span
                className={cn(
                  summaryMeta.degradedCount > 0 && 'text-destructive',
                  summaryMeta.degradedCount === 0 &&
                    summaryMeta.fluctuatingCount > 0 &&
                    'text-warning',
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
          value: formatCompactLatency(summaryMeta.avgLatencyMs, locale),
          caption:
            summaryMeta.lastUpdated > 0
              ? t('Last test {{time}}', {
                  time: formatShortTime(summaryMeta.lastUpdated, locale),
                })
              : undefined,
        },
      ]}
    />
  )
}
