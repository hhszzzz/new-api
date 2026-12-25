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

import { Badge } from '@/components/ui/badge'

import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionScopeSummary(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    | 'selectedChannel'
    | 'hasQueue'
    | 'limit'
    | 'formatCount'
    | 'rpmConfigured'
    | 'rpmLimit'
  >
}) {
  const { t } = useTranslation()
  return props.view.selectedChannel ? (
    <div className='text-muted-foreground flex flex-wrap items-center gap-1.5 text-sm'>
      <span className='text-foreground font-medium'>
        {props.view.selectedChannel.name}
      </span>
      <span className='font-mono text-xs'>
        #{props.view.selectedChannel.id}
      </span>
      {props.view.hasQueue && (
        <Badge
          variant='secondary'
          className='font-mono font-normal tabular-nums'
        >
          {t('Concurrency')}{' '}
          {props.view.limit > 0
            ? props.view.formatCount(props.view.limit)
            : t('Per-user limits')}
        </Badge>
      )}
      {props.view.rpmConfigured && (
        <Badge
          variant='secondary'
          className='font-mono font-normal tabular-nums'
        >
          {t('RPM')}{' '}
          {props.view.rpmLimit > 0
            ? props.view.formatCount(props.view.rpmLimit)
            : t('Per-user limits')}
        </Badge>
      )}
      {(props.view.selectedChannel.priority ?? 0) !== 0 && (
        <Badge variant='outline' className='font-mono font-normal tabular-nums'>
          {t('Priority')} {props.view.selectedChannel.priority}
        </Badge>
      )}
    </div>
  ) : (
    <p className='text-muted-foreground text-sm'>
      {t('Current queue and seven-day admission history')}
    </p>
  )
}
