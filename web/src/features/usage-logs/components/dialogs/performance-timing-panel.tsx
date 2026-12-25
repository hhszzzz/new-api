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

import { formatUseTime } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { UsageLog } from '../../data/schema'
import {
  getFirstResponseTimeColor,
  getResponseTimeColor,
} from '../../lib/format'
import type { LogOtherData } from '../../types'
import { DetailRow } from './log-detail-layout'

type Props = {
  log: UsageLog
  other: LogOtherData | null
  timing: ReturnType<typeof import('../../lib/format').resolveLogTimingMetrics>
  showTiming: boolean
  transportLabel: string
}

export function PerformanceTimingPanel(props: Props) {
  const { t } = useTranslation()
  const { other, timing, showTiming, transportLabel } = props
  const timingTextColorClass = (variant: 'success' | 'warning' | 'danger') => {
    if (variant === 'success') return 'text-emerald-600'
    if (variant === 'warning') return 'text-amber-600'
    return 'text-rose-600'
  }
  return (
    <>
      {showTiming && timing.durationSeconds > 0 && (
        <DetailRow
          label={t('Response Time')}
          value={
            <span
              className={cn(
                'font-medium',
                timingTextColorClass(
                  getResponseTimeColor(
                    timing.durationSeconds,
                    props.log.completion_tokens
                  )
                )
              )}
            >
              {formatUseTime(timing.durationSeconds)}
              {timing.isStreaming && other?.frt != null && other.frt > 0 && (
                <span
                  className={cn(
                    'font-normal',
                    timingTextColorClass(
                      getFirstResponseTimeColor(other.frt / 1000)
                    )
                  )}
                >
                  {' '}
                  ({t('First token')}: {formatUseTime(other.frt / 1000)})
                </span>
              )}
            </span>
          }
        />
      )}

      {showTiming && (
        <DetailRow label={t('Connection Type')} value={transportLabel} mono />
      )}
    </>
  )
}
