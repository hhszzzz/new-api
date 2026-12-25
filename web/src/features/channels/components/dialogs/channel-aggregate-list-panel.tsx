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
import { Filter, Plus, RefreshCw, Search, Trash2 } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import type { ChannelAggregate } from '@/features/channels/types'
import { cn } from '@/lib/utils'

export function ChannelAggregateListPanel(props: {
  aggregates: ChannelAggregate[]
  searchKeyword: string
  onSearchKeywordChange: (value: string) => void
  selectedId: number | null
  loading: boolean
  failed: boolean
  fetching: boolean
  canEdit: boolean
  onRetry: () => void
  onCreate: () => void
  onSelect: (aggregate: ChannelAggregate) => void
  onFilter: (aggregate: ChannelAggregate) => void
  onDelete: (aggregate: ChannelAggregate) => void
}) {
  const { t } = useTranslation()
  const filteredAggregates = useMemo(() => {
    const keyword = props.searchKeyword.trim().toLowerCase()
    if (!keyword) return props.aggregates
    return props.aggregates.filter(
      (aggregate) =>
        aggregate.name.toLowerCase().includes(keyword) ||
        aggregate.base_url.toLowerCase().includes(keyword) ||
        aggregate.remark.toLowerCase().includes(keyword)
    )
  }, [props.aggregates, props.searchKeyword])

  return (
    <div className='flex min-w-0 flex-col gap-3 rounded-lg border p-3'>
      <div className='flex items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>{t('Existing aggregates')}</h3>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={!props.canEdit}
          onClick={props.onCreate}
        >
          <Plus className='h-3.5 w-3.5' />
          {t('New')}
        </Button>
      </div>
      <div className='relative'>
        <Search className='text-muted-foreground absolute top-2.5 left-2.5 h-3.5 w-3.5' />
        <Input
          value={props.searchKeyword}
          onChange={(event) => props.onSearchKeywordChange(event.target.value)}
          placeholder={t('Search aggregate name or URL...')}
          className='h-8 pl-8 text-xs'
        />
      </div>
      {props.loading && (
        <div className='text-muted-foreground text-xs'>{t('Loading...')}</div>
      )}
      {props.failed && (
        <Alert variant='destructive'>
          <AlertDescription>{t('Failed to load')}</AlertDescription>
          <AlertAction>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={props.onRetry}
            >
              <RefreshCw
                className={props.fetching ? 'animate-spin' : undefined}
              />
              {t('Retry')}
            </Button>
          </AlertAction>
        </Alert>
      )}
      <div className='max-h-[420px] space-y-2 overflow-y-auto pr-1'>
        {!props.loading && !props.failed && filteredAggregates.length === 0 && (
          <div className='text-muted-foreground py-6 text-center text-xs'>
            {t('No channel aggregates')}
          </div>
        )}
        {filteredAggregates.map((aggregate) => (
          <div
            key={aggregate.id}
            className={cn(
              'cursor-pointer rounded-md border p-2.5 transition-colors',
              props.selectedId === aggregate.id
                ? 'border-primary bg-primary/5'
                : 'hover:bg-muted/50'
            )}
            onClick={() => props.onSelect(aggregate)}
          >
            <div className='flex items-start justify-between gap-2'>
              <div className='min-w-0 flex-1'>
                <div className='flex items-center gap-1.5'>
                  <span className='truncate text-sm font-medium'>
                    {aggregate.name}
                  </span>
                  <StatusBadge
                    label={`${aggregate.active_count}/${aggregate.child_count}`}
                    variant={aggregate.active_count > 0 ? 'success' : 'neutral'}
                    size='sm'
                    copyable={false}
                  />
                </div>
                {aggregate.base_url && (
                  <div className='text-muted-foreground mt-0.5 truncate font-mono text-[11px]'>
                    {aggregate.base_url}
                  </div>
                )}
                <div className='mt-1.5 flex flex-wrap gap-1'>
                  {aggregate.base_url && (
                    <StatusBadge label={t('URL')} variant='blue' size='sm' copyable={false} />
                  )}
                  {aggregate.proxy && (
                    <StatusBadge label={t('Proxy')} variant='purple' size='sm' copyable={false} />
                  )}
                  {aggregate.client_policy && (
                    <StatusBadge label={t('Policy')} variant='warning' size='sm' copyable={false} />
                  )}
                  {aggregate.header_override && (
                    <StatusBadge label={t('Headers')} variant='neutral' size='sm' copyable={false} />
                  )}
                  {aggregate.auto_disabled_count > 0 && (
                    <StatusBadge
                      label={t('{{count}} auto-disabled', {
                        count: aggregate.auto_disabled_count,
                      })}
                      variant='danger'
                      size='sm'
                      copyable={false}
                    />
                  )}
                </div>
              </div>
              <div
                className='flex shrink-0 items-center gap-0.5'
                onClick={(event) => event.stopPropagation()}
              >
                <Button
                  variant='ghost'
                  size='icon-xs'
                  onClick={() => props.onFilter(aggregate)}
                  aria-label={t('Filter channels by this aggregate')}
                >
                  <Filter className='h-3.5 w-3.5' />
                </Button>
                <Button
                  disabled={!props.canEdit}
                  variant='ghost'
                  size='icon-xs'
                  className='text-destructive'
                  onClick={() => props.onDelete(aggregate)}
                  aria-label={t('Delete aggregate')}
                >
                  <Trash2 className='h-3.5 w-3.5' />
                </Button>
              </div>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
