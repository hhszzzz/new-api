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
import { Activity } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { IconBadge } from '@/components/ui/icon-badge'
import { cn } from '@/lib/utils'

import { ChannelAdmissionLiveRefreshSelect } from '../channel-admission-live-refresh'
import { ChannelAdmissionQueuePanel } from './channel-admission-queue-panel'
import { ChannelAdmissionRpmPanel } from './channel-admission-rpm-panel'
import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionLivePanel(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    | 'liveHeaderTone'
    | 'live'
    | 'showLiveStatusBadge'
    | 'liveStatusDotClass'
    | 'liveStatusLabel'
    | 'hasQueue'
    | 'liveStatus'
    | 'waitingCount'
    | 'formatCount'
    | 'rpmBlocked'
    | 'liveRefreshSeconds'
    | 'handleLiveRefreshChange'
    | 'rpmConfigured'
    | 'limit'
    | 'activeCount'
    | 'concurrencyMeterClass'
    | 'concurrencyPercent'
    | 'activeUsers'
    | 'admittedPills'
    | 'activePillRefs'
    | 'waitingLabel'
    | 'waitingUsers'
    | 'rpmLabel'
    | 'rpmPercent'
    | 'rpmMeterClass'
    | 'rpmUsers'
    | 'userRpmLimits'
    | 'waitingRequests'
    | 'queuedRowRefs'
    | 'rpmRows'
    | 'rpmLimit'
    | 'rpm'
  >
}) {
  const { t } = useTranslation()
  return (
    <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <header className='flex flex-wrap items-center gap-2 border-b px-4 py-3 sm:px-5'>
        <IconBadge tone={props.view.liveHeaderTone} size='sm'>
          <Activity />
        </IconBadge>
        <h2 className='text-sm font-semibold'>{t('Live')}</h2>
        {props.view.live?.rate_limit_scope === 'aggregate' && (
          <Badge variant='secondary'>{t('Aggregate')}</Badge>
        )}
        {props.view.showLiveStatusBadge && (
          <Badge variant='outline' className='gap-1.5 font-normal'>
            <span
              aria-hidden='true'
              className={cn(
                'size-1.5 shrink-0 rounded-full',
                props.view.liveStatusDotClass
              )}
            />
            {props.view.liveStatusLabel}
          </Badge>
        )}
        {props.view.hasQueue &&
          props.view.liveStatus === 'running' &&
          props.view.waitingCount > 0 && (
            <Badge variant='warning' className='tabular-nums'>
              {t('Queued')} {props.view.formatCount(props.view.waitingCount)}
            </Badge>
          )}
        {props.view.rpmBlocked && (
          <Badge variant='destructive'>{t('RPM limit reached')}</Badge>
        )}
        <div className='ml-auto'>
          <ChannelAdmissionLiveRefreshSelect
            seconds={props.view.liveRefreshSeconds}
            onChange={props.view.handleLiveRefreshChange}
          />
        </div>
      </header>
      {props.view.hasQueue || !props.view.rpmConfigured ? (
        <ChannelAdmissionQueuePanel view={props.view} />
      ) : (
        <ChannelAdmissionRpmPanel view={props.view} />
      )}
    </section>
  )
}
