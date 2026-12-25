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
import { GitBranch, Loader2, Pencil, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import type { UserModelRoute } from '../../types'

function executionGroupsFromRoute(route: UserModelRoute): string[] {
  if (route.execution_groups && route.execution_groups.length > 0) {
    return route.execution_groups
  }
  return route.execution_group ? [route.execution_group] : []
}

export type UserModelRouteListProps = {
  routes: UserModelRoute[]
  loading: boolean
  failed: boolean
  togglingRouteId: number | null
  onRetry: () => void
  onToggle: (route: UserModelRoute, enabled: boolean) => void
  onEdit: (route: UserModelRoute) => void
  onDelete: (route: UserModelRoute) => void
}

export function UserModelRouteList(props: UserModelRouteListProps) {
  const { t } = useTranslation()
  if (props.loading) {
    return (
      <div className='text-muted-foreground flex items-center justify-center py-8 text-sm'>
        <Loader2 className='mr-2 size-4 animate-spin' />
        {t('Loading...')}
      </div>
    )
  }
  if (props.failed) {
    return (
      <ErrorState
        title={t('Failed to load')}
        onRetry={props.onRetry}
        className='min-h-32 py-6'
      />
    )
  }
  if (props.routes.length === 0) {
    return (
      <EmptyState
        icon={GitBranch}
        title={t('No model routes')}
        className='min-h-32 py-6'
        bordered
      />
    )
  }
  return (
    <div className='space-y-2'>
      {props.routes.map((route) => (
        <div
          key={route.id}
          className='flex flex-col gap-3 rounded-md border p-3 sm:flex-row sm:items-center sm:justify-between'
        >
          <div className='min-w-0 space-y-1'>
            <div className='flex min-w-0 items-center gap-2 text-sm font-medium'>
              <span className='truncate'>{route.source_model}</span>
              <span className='text-muted-foreground'>-&gt;</span>
              <span className='truncate'>{route.target_model}</span>
            </div>
            <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
              <span>
                {t('Execution groups')}: {executionGroupsFromRoute(route).join(', ')}
              </span>
              <span>
                {t('Channel pool name')}: {route.pool_name}
              </span>
              <span>
                {route.all_groups
                  ? t('All user groups')
                  : t('{{count}} groups', { count: route.groups?.length || 0 })}
              </span>
              <span>
                {t('{{count}} channels', {
                  count: route.channel_ids?.length || 0,
                })}
                {(route.aggregate_ids?.length || 0) > 0
                  ? ` · ${t('{{count}} aggregates', {
                      count: route.aggregate_ids?.length || 0,
                    })}`
                  : ''}
              </span>
            </div>
          </div>
          <div className='flex items-center gap-2 self-end sm:self-auto'>
            <div className='flex items-center gap-2'>
              <Label
                htmlFor={`route-enabled-${route.id}`}
                className='text-muted-foreground text-xs'
              >
                {route.enabled ? t('Enabled') : t('Disabled')}
              </Label>
              <Switch
                id={`route-enabled-${route.id}`}
                checked={route.enabled}
                disabled={props.togglingRouteId === route.id}
                onCheckedChange={(enabled) => props.onToggle(route, enabled)}
                aria-label={`${t('Enabled')}: ${route.source_model} -> ${route.target_model}`}
              />
            </div>
            <Button
              variant='ghost'
              size='icon-sm'
              onClick={() => props.onEdit(route)}
              aria-label={t('Edit')}
            >
              <Pencil />
            </Button>
            <Button
              variant='ghost'
              size='icon-sm'
              onClick={() => props.onDelete(route)}
              aria-label={t('Delete')}
            >
              <Trash2 className='text-destructive' />
            </Button>
          </div>
        </div>
      ))}
    </div>
  )
}
