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

import { Progress } from '@/components/ui/progress'
import { cn } from '@/lib/utils'

import {
  ChannelAdmissionRpmUserCard,
  type AdmissionRpmUserRow,
} from '../channel-admission-rpm-user-card'
import { MetricCell } from './channel-admission-metric-cell'
import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionRpmPanel(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    | 'rpmBlocked'
    | 'formatCount'
    | 'rpm'
    | 'rpmLimit'
    | 'rpmPercent'
    | 'rpmMeterClass'
    | 'limit'
    | 'rpmRows'
    | 'userRpmLimits'
  >
}) {
  const { t } = useTranslation()
  return (
    <div className='grid lg:h-[288px] lg:grid-cols-[256px_minmax(0,1fr)]'>
      <div className='flex min-h-0 flex-col p-4 max-lg:border-b sm:p-5 lg:border-r'>
        <div className='text-muted-foreground text-xs font-medium'>
          {t('RPM')}
        </div>
        <div
          className={cn(
            'mt-1 font-mono text-3xl font-semibold tracking-tight tabular-nums',
            props.view.rpmBlocked && 'text-destructive'
          )}
        >
          <span>{props.view.formatCount(props.view.rpm)}</span>
          {props.view.rpmLimit > 0 && (
            <span className='text-muted-foreground text-xl font-medium'>
              {' / '}
              {props.view.formatCount(props.view.rpmLimit)}
            </span>
          )}
        </div>
        <Progress
          value={props.view.rpmPercent}
          aria-label={t('RPM')}
          className='mt-2.5 w-full'
          trackClassName='h-2 bg-foreground/10'
          indicatorClassName={props.view.rpmMeterClass}
        />
        {(props.view.rpmLimit > 0 || props.view.rpmPercent > 0) && (
          <div className='text-muted-foreground mt-1.5 font-mono text-xs tabular-nums'>
            {props.view.rpmPercent}%
          </div>
        )}
        <div className='border-border/60 text-muted-foreground mt-auto flex flex-col gap-1.5 border-t pt-3 text-xs'>
          <div className='flex items-center justify-between gap-2'>
            <span className='truncate'>{t('Concurrency limit')}</span>
            <span className='shrink-0 font-mono'>
              {props.view.limit > 0
                ? props.view.formatCount(props.view.limit)
                : t('Unlimited')}
            </span>
          </div>
        </div>
      </div>

      <div className='flex min-h-0 min-w-0 flex-col gap-3 p-4'>
        <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'>
          <MetricCell
            label={t('RPM limit')}
            value={
              props.view.rpmLimit > 0
                ? props.view.formatCount(props.view.rpmLimit)
                : t('Unlimited')
            }
          />
          <MetricCell
            label={t('RPM users')}
            value={props.view.formatCount(props.view.rpmRows.length)}
          />
          <MetricCell
            label={t('Concurrency limit')}
            value={
              props.view.limit > 0
                ? props.view.formatCount(props.view.limit)
                : t('Unlimited')
            }
          />
          <MetricCell
            label={t('Status')}
            value={props.view.rpmBlocked ? t('Limited') : t('Healthy')}
            valueClassName={
              props.view.rpmBlocked ? 'text-destructive' : 'text-success'
            }
          />
        </div>

        <div className='bg-muted/35 flex min-h-0 flex-1 flex-col rounded-xl p-3'>
          <header className='flex items-center gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {t('RPM users')}
            </span>
            <span className='text-muted-foreground ml-auto font-mono text-xs tabular-nums'>
              {props.view.rpmRows.length}
            </span>
          </header>
          <div className='hover-scrollbar mt-2 flex min-h-0 flex-1 flex-col overflow-y-auto pr-0.5'>
            {props.view.rpmRows.length > 0 ? (
              <div
                className={cn(
                  'grid shrink-0 content-start gap-2',
                  props.view.rpmRows.length <= 2
                    ? 'sm:grid-cols-2'
                    : 'sm:grid-cols-2 lg:grid-cols-3'
                )}
              >
                {props.view.rpmRows.map((row: AdmissionRpmUserRow) => (
                  <ChannelAdmissionRpmUserCard
                    key={row.user_id}
                    row={row}
                    userLimit={props.view.userRpmLimits.get(row.user_id) ?? 0}
                    rpmLimit={props.view.rpmLimit}
                    formatCount={props.view.formatCount}
                  />
                ))}
              </div>
            ) : (
              <div className='text-muted-foreground m-auto text-xs'>
                {t('No RPM usage this minute')}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
