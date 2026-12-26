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
import {
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { formatTimestampToDate } from '@/lib/format'

import { promptAuditRequestKindLabel, type PromptAuditOutcome } from '../lib'
import type { PromptAuditEvent } from '../types'

export function PromptAuditDetailHeader(props: {
  event?: PromptAuditEvent
  outcome: PromptAuditOutcome
}) {
  const { t } = useTranslation()
  const { event, outcome } = props

  return (
    <SheetHeader className='shrink-0 gap-2 border-b p-4 pr-12 sm:px-6 sm:pr-14'>
      <SheetTitle>{t('Content moderation log details')}</SheetTitle>
      <div className='flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1'>
        {event && (
          <>
            <Badge variant={outcome.variant}>{t(outcome.key)}</Badge>
            <Badge variant='outline'>
              {event.direction === 'output'
                ? t('Model reply')
                : promptAuditRequestKindLabel(event.request_kind, t)}
            </Badge>
          </>
        )}
        <SheetDescription className='min-w-0 text-xs [overflow-wrap:anywhere] break-words tabular-nums'>
          {event ? formatTimestampToDate(event.created_at) : t('Loading...')}
        </SheetDescription>
      </div>
    </SheetHeader>
  )
}
