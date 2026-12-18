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
import type { ColumnDef } from '@tanstack/react-table'
import { Eye } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { formatTimestampToDate } from '@/lib/format'

import {
  getPromptAuditProtocolName,
  isPromptAuditContinuation,
  promptAuditDetectorLabel,
  promptAuditOutcome,
  promptAuditRequestKindLabel,
} from '../lib'
import type { PromptAuditEvent } from '../types'

export function usePromptAuditColumns(options: {
  canDelete: boolean
  onOpen: (eventID: number) => void
}): ColumnDef<PromptAuditEvent>[] {
  const { t } = useTranslation()
  const canDelete = options.canDelete
  const onOpen = options.onOpen
  return useMemo(() => {
    const columns: ColumnDef<PromptAuditEvent>[] = []
    if (canDelete) {
      columns.push({
        id: 'select',
        size: 44,
        enableHiding: false,
        header: ({ table }) => (
          <Checkbox
            checked={table.getIsAllPageRowsSelected()}
            indeterminate={table.getIsSomePageRowsSelected()}
            onCheckedChange={(value) =>
              table.toggleAllPageRowsSelected(Boolean(value))
            }
            aria-label={t('Select current page')}
          />
        ),
        cell: ({ row }) => (
          <Checkbox
            checked={row.getIsSelected()}
            onCheckedChange={(value) => row.toggleSelected(Boolean(value))}
            aria-label={t('Select audit record')}
          />
        ),
        meta: { mobileHidden: true },
      })
    }

    columns.push(
      {
        accessorKey: 'created_at',
        header: t('Time'),
        size: 150,
        cell: ({ row }) => (
          <span className='font-mono text-xs tabular-nums'>
            {formatTimestampToDate(row.original.created_at)}
          </span>
        ),
        meta: { label: t('Time'), mobileOrder: 3 },
      },
      {
        id: 'result',
        header: t('Result'),
        size: 190,
        cell: ({ row }) => {
          const event = row.original
          const outcome = promptAuditOutcome(event)
          return (
            <div className='min-w-0'>
              <div className='flex flex-wrap items-center gap-1'>
                <Badge variant={outcome.variant}>{t(outcome.key)}</Badge>
                {event.status !== 'stored' && (
                  <Badge variant='outline'>
                    {promptAuditDetectorLabel(event.inspection_type, t)}
                  </Badge>
                )}
                <Badge variant='outline'>
                  {event.direction === 'output'
                    ? t('Generated output')
                    : t('Request input')}
                </Badge>
                {isPromptAuditContinuation(event.request_kind) && (
                  <Badge variant='outline'>
                    {promptAuditRequestKindLabel(event.request_kind, t)}
                  </Badge>
                )}
              </div>
              {event.categories.length > 0 && (
                <p className='text-muted-foreground mt-1 max-w-48 truncate text-xs'>
                  {event.categories.map((category) => t(category)).join(', ')}
                </p>
              )}
            </div>
          )
        },
        meta: { label: t('Result'), mobileBadge: true },
      },
      {
        id: 'identity',
        header: t('Identity'),
        size: 190,
        cell: ({ row }) => {
          const event = row.original
          return (
            <div className='min-w-0'>
              <TruncatedCell className='max-w-52 font-medium'>
                {event.username || `#${event.user_id}`}
              </TruncatedCell>
              <TruncatedCell className='text-muted-foreground max-w-52 text-xs'>
                {t('Group')}: {event.group || '—'}
              </TruncatedCell>
              <TruncatedCell className='text-muted-foreground max-w-52 text-xs'>
                {t('Key')}: {event.token_name || `#${event.token_id}`}
              </TruncatedCell>
            </div>
          )
        },
        meta: { label: t('Identity'), mobileOrder: 1 },
      },
      {
        id: 'request',
        header: t('Request'),
        size: 230,
        cell: ({ row }) => {
          const event = row.original
          return (
            <div className='min-w-0'>
              <TruncatedCell className='max-w-56 font-medium'>
                {event.model || '—'}
              </TruncatedCell>
              <TruncatedCell className='text-muted-foreground max-w-56 text-xs'>
                {t('Protocol')}: {t(getPromptAuditProtocolName(event.protocol))}
              </TruncatedCell>
              {event.status !== 'stored' && (
                <TruncatedCell className='text-muted-foreground max-w-56 text-xs'>
                  {t('Audit model')}: {event.endpoint_model || '—'}
                </TruncatedCell>
              )}
            </div>
          )
        },
        meta: { label: t('Request'), mobileTitle: true },
      },
      {
        id: 'client',
        header: t('Client'),
        size: 200,
        cell: ({ row }) => {
          const event = row.original
          return (
            <div className='min-w-0'>
              <TruncatedCell className='max-w-56 font-mono text-xs'>
                {event.ip || '—'}
              </TruncatedCell>
              <TruncatedCell className='text-muted-foreground max-w-52 text-xs'>
                {event.user_agent || '—'}
              </TruncatedCell>
            </div>
          )
        },
        meta: { label: t('Client'), mobileHidden: true },
      },
      {
        id: 'prompt',
        header: t('Prompt'),
        size: 340,
        cell: ({ row }) => (
          <div className='max-w-96 min-w-48'>
            <p className='line-clamp-2 break-words whitespace-normal'>
              {row.original.redacted_preview || '—'}
            </p>
          </div>
        ),
        meta: { label: t('Prompt'), mobileOrder: 2 },
      },
      {
        id: 'actions',
        header: t('Details'),
        size: 72,
        enableHiding: false,
        cell: ({ row }) => (
          <div className='text-right'>
            <Button
              variant='ghost'
              size='icon-sm'
              aria-label={t('View details')}
              onClick={() => onOpen(row.original.id)}
            >
              <Eye />
            </Button>
          </div>
        ),
        meta: { label: t('Details'), mobileOrder: 4 },
      }
    )

    return columns
  }, [canDelete, onOpen, t])
}
