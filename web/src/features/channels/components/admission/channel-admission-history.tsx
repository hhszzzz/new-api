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
import { Activity, BarChart3, Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import { ChannelAdmissionTrendChart } from '../channel-admission-trend-chart'
import { ChannelAdmissionStatisticsSummary } from './channel-admission-statistics-summary'
import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionHistory(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    | 'hasQueue'
    | 'rpmConfigured'
    | 'stats'
    | 'formatCount'
    | 'rangeLabel'
    | 'bucketWidth'
  >
}) {
  const { t } = useTranslation()
  return props.view.hasQueue || !props.view.rpmConfigured ? (
    <>
      <ChannelAdmissionStatisticsSummary view={props.view} />

      <div className='grid gap-4 lg:grid-cols-2'>
        <ChannelAdmissionTrendChart
          title='Admissions'
          icon={Activity}
          iconTone='chart-1'
          filled
          points={props.view.stats?.minute_series ?? []}
          bucketSeconds={props.view.stats?.bucket_seconds ?? 60}
          series={[
            { key: 'grants', label: 'Grants', color: '#0ea5e9' },
            {
              key: 'waited',
              label: 'Waited requests',
              color: '#f59e0b',
            },
          ]}
        />
        <ChannelAdmissionTrendChart
          title='Queue wait time'
          icon={Clock}
          iconTone='chart-2'
          points={props.view.stats?.minute_series ?? []}
          bucketSeconds={props.view.stats?.bucket_seconds ?? 60}
          series={[
            { key: 'wait_p50_ms', label: 'Wait p50', color: '#10b981' },
            { key: 'wait_p95_ms', label: 'Wait p95', color: '#e11d48' },
          ]}
          unit='ms'
        />
        <ChannelAdmissionTrendChart
          title='Queue pressure'
          icon={BarChart3}
          iconTone='chart-3'
          className='lg:col-span-2'
          points={props.view.stats?.minute_series ?? []}
          bucketSeconds={props.view.stats?.bucket_seconds ?? 60}
          series={[
            { key: 'queue_full', label: 'Queue full', color: '#f59e0b' },
            { key: 'timeouts', label: 'Timeouts', color: '#ef4444' },
            {
              key: 'soup_grants',
              label: 'Lower-priority grants',
              color: '#8b5cf6',
            },
            {
              key: 'priority_grants',
              label: 'Priority grants',
              color: '#10b981',
            },
          ]}
        />
      </div>
    </>
  ) : (
    <ChannelAdmissionTrendChart
      title='Admissions'
      icon={Activity}
      iconTone='chart-1'
      filled
      summary={
        <Badge
          variant='secondary'
          className='font-mono font-normal tabular-nums'
        >
          {t('Grants')} {props.view.formatCount(props.view.stats?.grants)}
        </Badge>
      }
      points={props.view.stats?.minute_series ?? []}
      bucketSeconds={props.view.stats?.bucket_seconds ?? 60}
      series={[{ key: 'grants', label: 'Grants', color: '#0ea5e9' }]}
    />
  )
}
