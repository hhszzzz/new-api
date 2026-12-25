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
import { Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { IconBadge } from '@/components/ui/icon-badge'

import { formatAdmissionWaitMs } from '../../lib/admission'
import { MetricCell } from './channel-admission-metric-cell'
import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionStatisticsSummary(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    'rangeLabel' | 'bucketWidth' | 'formatCount' | 'stats'
  >
}) {
  const { t } = useTranslation()
  return (
    <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <header className='flex flex-wrap items-center gap-2 border-b px-4 py-3 sm:px-5'>
        <IconBadge tone='info' size='sm'>
          <Clock />
        </IconBadge>
        <h2 className='text-sm font-semibold'>{t('Selected range')}</h2>
        <span className='text-muted-foreground ml-auto font-mono text-xs tabular-nums'>
          {props.view.rangeLabel} ·{' '}
          {t('Aggregated every {{interval}}', {
            interval: props.view.bucketWidth,
          })}
        </span>
      </header>
      <div className='grid grid-cols-2 gap-2.5 p-4 sm:grid-cols-4 sm:p-5'>
        <MetricCell
          label={t('Grants')}
          value={props.view.formatCount(props.view.stats?.grants)}
        />
        <MetricCell
          label={t('Waited requests')}
          value={props.view.formatCount(props.view.stats?.waited_grants)}
        />
        <MetricCell
          label={t('Timeouts')}
          value={props.view.formatCount(props.view.stats?.timeouts)}
          valueClassName={
            (props.view.stats?.timeouts ?? 0) > 0
              ? 'text-destructive'
              : undefined
          }
        />
        <MetricCell
          label={t('Queue full')}
          value={props.view.formatCount(props.view.stats?.queue_full)}
          valueClassName={
            (props.view.stats?.queue_full ?? 0) > 0 ? 'text-warning' : undefined
          }
        />
        <MetricCell
          label={t('Lower-priority grants')}
          value={props.view.formatCount(props.view.stats?.soup_grants)}
        />
        <MetricCell
          label={t('Priority grants')}
          value={props.view.formatCount(props.view.stats?.priority_grants)}
        />
        <MetricCell
          label={t('Wait p50')}
          value={formatAdmissionWaitMs(props.view.stats?.wait_p50_ms)}
        />
        <MetricCell
          label={t('Wait p95')}
          value={formatAdmissionWaitMs(props.view.stats?.wait_p95_ms)}
        />
      </div>
    </section>
  )
}
