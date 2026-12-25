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
import { RefreshCw, SlidersHorizontal } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { cn } from '@/lib/utils'

import { ACCOUNT_POOL_PROVIDER_LABELS } from '../constants'
import { useLiveAccountPoolNow } from '../hooks/use-live-account-pool-now'
import {
  formatAccountPoolCountdown,
  getAccountPoolWindowGroupLabelKey,
  getAccountPoolWindowGroups,
} from '../lib/quota'
import type {
  AccountPoolAccount,
  AccountPoolSnapshot,
  AccountPoolSummaryCounts,
  AccountPoolWindow,
  AccountPoolWindowGroup,
} from '../types'
import { AccountPoolMobileList } from './account-pool-mobile-list'
import { AccountStatusBadge } from './account-status-badge'
import { QuotaOverrideBadge } from './quota-override-badge'
import { QuotaWindow } from './quota-window'

type AccountPoolTableProps = {
  snapshot?: AccountPoolSnapshot
  isLoading: boolean
  isFetching: boolean
  isRefreshing: boolean
  manualRefreshAt?: string
  serverTime?: string
  dataUpdatedAt?: number
  now?: number
  refreshDisabled?: boolean
  refreshLabel?: string
  canManage?: boolean
  onRefresh: () => void
  onAdjust?: (account: AccountPoolAccount) => void
}

type StatusFilter = 'all' | AccountPoolAccount['status']
const EMPTY_ACCOUNTS: AccountPoolAccount[] = []
const EMPTY_WINDOW_GROUP: AccountPoolWindowGroup = {
  label: null,
  primary_window: null,
  secondary_window: null,
}

type ProviderTab = {
  provider: string
  summary: AccountPoolSummaryCounts
}

function useProviderTabs(snapshot?: AccountPoolSnapshot): ProviderTab[] {
  return useMemo(() => {
    const summaries = snapshot?.provider_summaries ?? {}
    const tabs: ProviderTab[] = []
    for (const [provider, summary] of Object.entries(summaries)) {
      if (!summary) continue
      tabs.push({ provider, summary })
    }
    const knownOrder = Object.keys(ACCOUNT_POOL_PROVIDER_LABELS)
    tabs.sort((a, b) => {
      const aIndex = knownOrder.indexOf(a.provider)
      const bIndex = knownOrder.indexOf(b.provider)
      if (aIndex !== bIndex) {
        return (
          (aIndex < 0 ? knownOrder.length : aIndex) -
          (bIndex < 0 ? knownOrder.length : bIndex)
        )
      }
      return a.provider.localeCompare(b.provider)
    })
    return tabs
  }, [snapshot?.provider_summaries])
}

function QuotaWindowCell(props: {
  groups: AccountPoolWindowGroup[]
  pick: (group: AccountPoolWindowGroup) => AccountPoolWindow | null
  now?: number
}) {
  const { t } = useTranslation()
  if (props.groups.length <= 1) {
    return (
      <QuotaWindow
        window={props.pick(props.groups[0] ?? EMPTY_WINDOW_GROUP)}
        now={props.now}
      />
    )
  }
  return (
    <div className='space-y-2'>
      {props.groups.map((group, index) => (
        <div key={group.label ?? index} className='space-y-1'>
          {group.label ? (
            <div className='text-muted-foreground text-[11px] leading-none font-medium'>
              {t(getAccountPoolWindowGroupLabelKey(group.label))}
            </div>
          ) : null}
          <QuotaWindow window={props.pick(group)} now={props.now} compact />
        </div>
      ))}
    </div>
  )
}

export function AccountPoolTable(props: AccountPoolTableProps) {
  const { t } = useTranslation()
  const [providerFilter, setProviderFilter] = useState('all')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const providerTabs = useProviderTabs(props.snapshot)
  const activeProvider = providerTabs.some(
    (tab) => tab.provider === providerFilter
  )
    ? providerFilter
    : (providerTabs[0]?.provider ?? 'all')
  const accounts = props.snapshot?.accounts ?? EMPTY_ACCOUNTS
  const filteredAccounts = useMemo(() => {
    return accounts.filter((account) => {
      if (activeProvider !== 'all' && account.provider !== activeProvider) {
        return false
      }
      if (statusFilter !== 'all' && account.status !== statusFilter) {
        return false
      }
      return true
    })
  }, [accounts, activeProvider, statusFilter])
  const activeSummary =
    providerTabs.find((tab) => tab.provider === activeProvider)?.summary ??
    props.snapshot?.summary
  const statusFilterLabel = {
    all: t('All statuses'),
    available: t('Available'),
    limited: t('Quota exhausted'),
    error: t('Error'),
    unavailable: t('Unavailable'),
    disabled: t('Disabled'),
  }[statusFilter]

  const canManage = props.canManage
  const onAdjust = props.onAdjust
  const columns = useMemo<ColumnDef<AccountPoolAccount, unknown>[]>(() => {
    const baseColumns: ColumnDef<AccountPoolAccount, unknown>[] = [
      {
        id: 'account',
        header: t('Account'),
        size: 190,
        cell: ({ row }) => (
          <div className='min-w-0 space-y-1 py-1'>
            <div className='truncate font-medium'>
              {row.original.display_name}
            </div>
            {row.original.email ? (
              <div className='text-muted-foreground max-w-52 truncate text-xs'>
                {row.original.email}
              </div>
            ) : null}
            {row.original.quota_override ? (
              <QuotaOverrideBadge override={row.original.quota_override} />
            ) : null}
          </div>
        ),
      },
      {
        accessorKey: 'status',
        header: t('Status'),
        size: 100,
        cell: ({ row }) => <AccountStatusBadge status={row.original.status} />,
      },
      {
        accessorKey: 'plan',
        header: t('Plan'),
        size: 90,
        cell: ({ row }) => (
          <Badge variant='secondary' className='capitalize'>
            {row.original.plan || t('Unknown')}
          </Badge>
        ),
      },
      {
        id: 'primary-window',
        header: t('5-hour quota'),
        size: 220,
        cell: ({ row }) => (
          <QuotaWindowCell
            groups={getAccountPoolWindowGroups(row.original)}
            pick={(group) => group.primary_window}
            now={props.now}
          />
        ),
      },
      {
        id: 'secondary-window',
        header: t('Weekly / monthly quota'),
        size: 220,
        cell: ({ row }) => (
          <QuotaWindowCell
            groups={getAccountPoolWindowGroups(row.original)}
            pick={(group) => group.secondary_window}
            now={props.now}
          />
        ),
      },
      {
        accessorKey: 'subscription_active_until',
        header: t('Subscription expires'),
        size: 150,
        cell: ({ row }) => (
          <span className='text-muted-foreground text-xs tabular-nums'>
            {row.original.subscription_active_until
              ? new Date(
                  row.original.subscription_active_until
                ).toLocaleString()
              : t('Unknown')}
          </span>
        ),
      },
    ]
    if (canManage) {
      baseColumns.push({
        id: 'actions',
        header: t('Actions'),
        size: 80,
        cell: ({ row }) => (
          <Button
            type='button'
            size='icon'
            variant='ghost'
            aria-label={t('Adjust quota')}
            onClick={() => onAdjust?.(row.original)}
          >
            <SlidersHorizontal className='size-4' aria-hidden='true' />
          </Button>
        ),
      })
    }
    return baseColumns
  }, [canManage, onAdjust, props.now, t])

  const { table } = useDataTable({
    data: filteredAccounts,
    columns,
    totalCount: filteredAccounts.length,
    tableStateStorageKey: 'account-pool-table',
    columnSizingStorageKey: 'account-pool-table:v2:column-sizing',
    initialPagination: { pageIndex: 0, pageSize: 10 },
    enableRowSelection: false,
    enableSorting: false,
    getRowId: (row) => row.public_id,
  })

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={props.isLoading}
      isFetching={props.isFetching}
      emptyTitle={t('No accounts in the pool')}
      emptyDescription={t(
        'Accounts will appear after the first successful sync.'
      )}
      fixedHeight={false}
      applyHeaderSize
      skeletonKeyPrefix='account-pool'
      tableClassName='[&_[data-slot=table-header]]:sticky [&_[data-slot=table-header]]:top-0 [&_[data-slot=table-header]]:z-10'
      toolbar={
        <div className='bg-card flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3 py-2.5 shadow-xs'>
          <div className='flex flex-wrap items-center gap-2'>
            {providerTabs.length > 0 ? (
              <Tabs
                value={activeProvider}
                onValueChange={(value) => setProviderFilter(value)}
              >
                <TabsList className='flex-wrap' aria-label={t('Account kind')}>
                  {providerTabs.map((tab) => (
                    <TabsTrigger key={tab.provider} value={tab.provider}>
                      {ACCOUNT_POOL_PROVIDER_LABELS[
                        tab.provider as keyof typeof ACCOUNT_POOL_PROVIDER_LABELS
                      ] ?? tab.provider}
                      <Badge
                        variant='secondary'
                        className='ml-1.5 tabular-nums'
                      >
                        {tab.summary.total}
                      </Badge>
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            ) : null}
            <Badge variant='outline'>
              {t('{{count}} accounts', { count: activeSummary?.total ?? 0 })}
            </Badge>
            <Badge className='border-success/30 bg-success/10 text-success'>
              {t('{{count}} available', {
                count: activeSummary?.available ?? 0,
              })}
            </Badge>
            <Select
              value={statusFilter}
              onValueChange={(value) => setStatusFilter(value as StatusFilter)}
            >
              <SelectTrigger size='sm' aria-label={t('Filter by status')}>
                <SelectValue>{statusFilterLabel}</SelectValue>
              </SelectTrigger>
              <SelectContent align='start'>
                <SelectItem value='all'>{t('All statuses')}</SelectItem>
                <SelectItem value='available'>{t('Available')}</SelectItem>
                <SelectItem value='limited'>{t('Quota exhausted')}</SelectItem>
                <SelectItem value='error'>{t('Error')}</SelectItem>
                <SelectItem value='unavailable'>{t('Unavailable')}</SelectItem>
                <SelectItem value='disabled'>{t('Disabled')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className='flex flex-wrap items-center justify-end gap-x-3 gap-y-1'>
            {props.snapshot?.updated_at ? (
              <div className='text-muted-foreground text-xs tabular-nums'>
                <span>{t('Updated')}: </span>
                <time dateTime={props.snapshot.updated_at}>
                  {new Date(props.snapshot.updated_at).toLocaleString()}
                </time>
              </div>
            ) : null}
            {props.snapshot?.next_refresh_at ? (
              <time
                dateTime={props.snapshot.next_refresh_at}
                className='text-muted-foreground text-xs tabular-nums'
              >
                <NextRefreshCountdown
                  target={props.snapshot.next_refresh_at}
                  serverTime={props.serverTime}
                  dataUpdatedAt={props.dataUpdatedAt}
                  now={props.now}
                />
              </time>
            ) : null}
            {props.snapshot?.refreshing ? (
              <span
                role='status'
                className='text-muted-foreground flex items-center gap-1.5 text-xs'
              >
                <RefreshCw
                  className='size-3.5 animate-spin'
                  aria-hidden='true'
                />
                {t('Refreshing...')}
              </span>
            ) : null}
            <AccountPoolRefreshButton
              target={props.manualRefreshAt}
              serverTime={props.serverTime}
              dataUpdatedAt={props.dataUpdatedAt}
              now={props.now}
              disabled={props.refreshDisabled}
              label={props.refreshLabel}
              isRefreshing={props.isRefreshing}
              onRefresh={props.onRefresh}
            />
          </div>
        </div>
      }
      mobile={
        <AccountPoolMobileList
          table={table}
          isLoading={props.isLoading}
          now={props.now}
          canManage={props.canManage}
          onAdjust={props.onAdjust}
        />
      }
    />
  )
}

function NextRefreshCountdown(props: {
  target: string
  serverTime?: string
  dataUpdatedAt?: number
  now?: number
}) {
  const { t } = useTranslation()
  const localNow = useLiveAccountPoolNow(
    props.target,
    props.serverTime,
    props.dataUpdatedAt
  )
  const now = props.now ?? localNow
  const countdown = formatAccountPoolCountdown(props.target, now)
  return t('Next refresh in {{time}}', {
    time: countdown,
  })
}

function AccountPoolRefreshButton(props: {
  target?: string
  serverTime?: string
  dataUpdatedAt?: number
  now?: number
  disabled?: boolean
  label?: string
  isRefreshing: boolean
  onRefresh: () => void
}) {
  const { t } = useTranslation()
  const now = useLiveAccountPoolNow(
    props.target,
    props.serverTime,
    props.dataUpdatedAt
  )
  const cooldownActive = Boolean(props.target && Date.parse(props.target) > now)
  const countdown = formatAccountPoolCountdown(props.target ?? null, now)
  const label =
    props.label ??
    (cooldownActive
      ? t('Refresh in {{time}}', {
          time: countdown,
        })
      : t('Refresh all'))
  return (
    <Button
      type='button'
      size='sm'
      variant='outline'
      onClick={props.onRefresh}
      disabled={(props.disabled ?? cooldownActive) || props.isRefreshing}
      aria-label={label}
    >
      <RefreshCw
        className={cn('size-4', props.isRefreshing && 'animate-spin')}
        aria-hidden='true'
      />
      {label}
    </Button>
  )
}
