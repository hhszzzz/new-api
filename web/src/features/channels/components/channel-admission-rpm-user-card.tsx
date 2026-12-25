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

export type AdmissionRpmUserRow = {
  user_id: number
  username?: string
  count: number
}

export function ChannelAdmissionRpmUserCard(props: {
  row: AdmissionRpmUserRow
  userLimit: number
  rpmLimit: number
  formatCount: (value: number | undefined) => string
}) {
  const { t } = useTranslation()
  const name = props.row.username || `${t('User')} #${props.row.user_id}`
  const atLimit = props.userLimit > 0 && props.row.count >= props.userLimit
  let ratio = 0
  let barClass = 'bg-success'
  let sharePercent: number | null = null
  if (props.userLimit > 0) {
    ratio = Math.min(100, Math.round((props.row.count / props.userLimit) * 100))
    if (atLimit) {
      barClass = 'bg-destructive'
    } else if (ratio >= 80) {
      barClass = 'bg-warning'
    }
  } else if (props.rpmLimit > 0) {
    ratio = Math.min(100, Math.round((props.row.count / props.rpmLimit) * 100))
    sharePercent = ratio
    barClass = 'bg-primary/80'
  }
  return (
    <div
      key={props.row.user_id}
      className='bg-background/85 shrink-0 rounded-lg px-2.5 py-1.5 shadow-2xs'
    >
      <div className='flex items-center gap-2'>
        <span className='min-w-0 flex-1 truncate text-xs font-medium'>
          {name}
        </span>
        <span
          className={cn(
            'shrink-0 font-mono text-[11px] tabular-nums',
            atLimit ? 'text-destructive font-semibold' : 'text-foreground'
          )}
        >
          {props.formatCount(props.row.count)}
          {props.userLimit > 0 && (
            <span className='text-muted-foreground'>
              {' / '}
              {props.formatCount(props.userLimit)}
            </span>
          )}
          {sharePercent !== null && (
            <span className='text-muted-foreground ml-1 text-[10px]'>
              {sharePercent}%
            </span>
          )}
        </span>
      </div>
      {(props.userLimit > 0 || props.rpmLimit > 0) && (
        <Progress
          value={ratio}
          aria-label={name}
          className='mt-1.5 w-full'
          trackClassName='h-1 bg-foreground/10'
          indicatorClassName={barClass}
        />
      )}
    </div>
  )
}
