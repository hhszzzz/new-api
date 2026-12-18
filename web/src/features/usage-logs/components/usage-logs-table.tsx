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
import { useQuery } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import type { ColumnDef, OnChangeFn, SortingState } from '@tanstack/react-table'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePage,
  DataTableRow,
  useDataTable,
  usePersistedTableSorting,
} from '@/components/data-table'
import {
  getAdminPlans,
  getSelfSubscriptionFull,
} from '@/features/subscriptions/api'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  DEFAULT_LOGS_DATA,
  LOG_TYPE_ALL_VALUE,
  LOG_TYPE_ENUM,
} from '../constants'
import { shouldShowBillingSource } from '../lib/billing-source'
import { useColumnsByCategory } from '../lib/columns'
import { parseLogOther } from '../lib/format'
import { isSameUsageLogsQueryScope } from '../lib/query-params'
import { fetchLogsByCategory } from '../lib/utils'
import type { LogCategory, LogSortOrder, UsageLogSortBy } from '../types'
import { CommonLogsFilterBar } from './common-logs-filter-bar'
import { TaskLogsFilterBar } from './task-logs-filter-bar'
import { UsageLogsMobileList } from './usage-logs-mobile-card'
import { useLogsViewScope, type LogsViewAccess } from './usage-logs-provider'

const route = getRouteApi('/_authenticated/usage-logs/$section')

const logTypeRowTint: Record<number, string> = {
  [LOG_TYPE_ENUM.ERROR]: 'bg-rose-50/40 dark:bg-rose-950/20',
  [LOG_TYPE_ENUM.REFUND]: 'bg-blue-50/30 dark:bg-blue-950/15',
}

// A no-output upstream failure is tinted apart from ordinary errors.
const emptyFailureRowTint = 'bg-amber-50 dark:bg-amber-950/30'

// Warning tint for logs where a quota conversion saturated (admin-only marker).
// Takes precedence over the per-type tint since it flags a billing anomaly.
const quotaSaturationRowTint = 'bg-amber-50/60 dark:bg-amber-950/25'

const LOG_SORTABLE_COLUMNS: Record<LogCategory, Set<UsageLogSortBy>> = {
  common: new Set([
    'created_at',
    'channel',
    'user',
    'token_name',
    'model_name',
    'is_stream',
    'prompt_tokens',
    'quota',
    'use_time',
  ]),
  drawing: new Set([
    'submit_time',
    'channel_id',
    'action',
    'mj_id',
    'code',
    'progress',
  ]),
  task: new Set([
    'submit_time',
    'channel_id',
    'user',
    'task_id',
    'status',
    'progress',
  ]),
}

function getColumnVisibilityStorageKey(
  logCategory: LogCategory,
  viewAccess: LogsViewAccess
): string {
  return `usage-logs:${logCategory}:${viewAccess}:column-visibility`
}

function deserializeLogTypeFilter(value: unknown): unknown[] {
  let values: unknown[] = []
  if (Array.isArray(value)) {
    values = value
  } else if (value) {
    values = [value]
  }
  return values.filter((item) => String(item) !== LOG_TYPE_ALL_VALUE)
}

interface UsageLogsTableProps {
  logCategory: LogCategory
}

export function UsageLogsTable({ logCategory }: UsageLogsTableProps) {
  const { t } = useTranslation()
  const getColumnClassName = useCallback(
    () => (logCategory === 'common' ? 'py-2' : 'py-3.5'),
    [logCategory]
  )
  const {
    isAdminView,
    isRootView: isRoot,
    viewAccess,
    canViewModelRoute,
  } = useLogsViewScope()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const defaultPageSize = isMobile ? 20 : 100
  const searchParams = route.useSearch()
  const tableStateStorageKey = `usage-logs:${logCategory}:${viewAccess}`
  const sortableColumns = useMemo(() => {
    const configured = LOG_SORTABLE_COLUMNS[logCategory]
    if (logCategory !== 'common' || canViewModelRoute) return configured

    const publicColumns = new Set(configured)
    publicColumns.delete('channel')
    publicColumns.delete('model_name')
    return publicColumns
  }, [canViewModelRoute, logCategory])
  const [sorting, setSorting] = usePersistedTableSorting(
    tableStateStorageKey,
    sortableColumns
  )
  const userId = useAuthStore((state) => state.auth.user?.id)
  const { data: showBillingSource = false } = useQuery({
    queryKey: ['usage-log-billing-source', isAdminView, userId],
    enabled: logCategory === 'common' && userId != null,
    queryFn: async () => {
      if (isAdminView) {
        const plansResult = await getAdminPlans()
        return shouldShowBillingSource({
          isAdmin: isAdminView,
          plans: plansResult.success ? plansResult.data : undefined,
          subscriptions: undefined,
        })
      }

      const selfResult = await getSelfSubscriptionFull()
      return shouldShowBillingSource({
        isAdmin: isAdminView,
        plans: undefined,
        subscriptions: selfResult.success
          ? selfResult.data?.subscriptions
          : undefined,
      })
    },
  })

  const {
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: route.useSearch(),
    navigate: route.useNavigate(),
    pagination: {
      defaultPage: 1,
      defaultPageSize,
      pageSizeStorageKey: `usage-logs:${logCategory}:${viewAccess}:page-size`,
    },
    globalFilter: { enabled: false },
    columnFilters: [
      {
        columnId: 'created_at',
        searchKey: 'type',
        type: 'array' as const,
        deserialize: deserializeLogTypeFilter,
      },
      { columnId: 'model_name', searchKey: 'model', type: 'string' as const },
      { columnId: 'token_name', searchKey: 'token', type: 'string' as const },
      { columnId: 'group', searchKey: 'group', type: 'string' as const },
      ...(isAdminView
        ? [
            {
              columnId: 'channel',
              searchKey: 'channel',
              type: 'string' as const,
            },
            {
              columnId: 'username',
              searchKey: 'username',
              type: 'string' as const,
            },
          ]
        : []),
    ],
  })

  const activeSort = sorting[0]
  const sortBy =
    activeSort && sortableColumns.has(activeSort.id as UsageLogSortBy)
      ? (activeSort.id as UsageLogSortBy)
      : undefined
  let sortOrder: LogSortOrder | undefined
  if (sortBy) {
    sortOrder = activeSort?.desc ? 'desc' : 'asc'
  }
  const queryScope = [
    'logs',
    logCategory,
    viewAccess,
    canViewModelRoute,
  ] as const

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting(updater)
    if (pagination.pageIndex > 0) {
      onPaginationChange({ ...pagination, pageIndex: 0 })
    }
  }

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      ...queryScope,
      pagination.pageIndex + 1,
      pagination.pageSize,
      columnFilters,
      sorting,
      searchParams,
      t,
    ],
    queryFn: async () => {
      const result = await fetchLogsByCategory({
        logCategory,
        isAdmin: isAdminView,
        page: pagination.pageIndex + 1,
        pageSize: pagination.pageSize,
        searchParams,
        columnFilters,
        sortBy,
        sortOrder,
      })

      if (!result?.success) {
        throw createServerError(result, t('Failed to load logs'))
      }

      return result.data || DEFAULT_LOGS_DATA
    },
    placeholderData: (previousData, previousQuery) => {
      if (isSameUsageLogsQueryScope(previousQuery?.queryKey, queryScope)) {
        return previousData
      }
      return undefined
    },
  })

  const logs = data?.items || []
  const rawColumns = useColumnsByCategory(
    logCategory,
    isAdminView,
    isRoot,
    canViewModelRoute,
    showBillingSource
  )
  const columns = useMemo(
    () =>
      rawColumns.map((column) => {
        let columnId = column.id
        if (!columnId && 'accessorKey' in column) {
          const accessorKey = column.accessorKey
          if (typeof accessorKey === 'string') columnId = accessorKey
        }
        return {
          ...column,
          enableSorting: Boolean(
            columnId && sortableColumns.has(columnId as UsageLogSortBy)
          ),
        }
      }),
    [rawColumns, sortableColumns]
  )
  const isLoadingData = isLoading || (isFetching && !data)

  const { table } = useDataTable({
    data: logs as Record<string, unknown>[],
    columns: columns as ColumnDef<Record<string, unknown>>[],
    tableStateStorageKey,
    columnFilters,
    columnVisibilityStorageKey: getColumnVisibilityStorageKey(
      logCategory,
      viewAccess
    ),
    initialColumnVisibility:
      logCategory === 'common'
        ? { client: false, protocol: false, ip: false }
        : undefined,
    pagination,
    sorting,
    initialPagination: { pageIndex: 0, pageSize: defaultPageSize },
    enableRowSelection: false,
    onPaginationChange,
    onColumnFiltersChange,
    onSortingChange: handleSortingChange,
    manualPagination: true,
    manualSorting: true,
    manualFiltering: true,
    totalCount: data?.total || 0,
    ensurePageInRange,
  })

  const isCommon = logCategory === 'common'

  return (
    <DataTablePage
      table={table}
      compactPagination={isMobile && isCommon}
      columns={columns as ColumnDef<Record<string, unknown>>[]}
      isLoading={isLoadingData}
      isFetching={isFetching}
      emptyTitle={t('No Logs Found')}
      emptyDescription={t(
        'No usage logs available. Logs will appear here once API calls are made.'
      )}
      skeletonKeyPrefix='usage-log-skeleton'
      applyHeaderSize
      tableClassName={cn(
        '[&_[data-slot=table]]:text-[13px] [&_[data-slot=table]_td]:text-[13px] [&_[data-slot=table]_td_*]:text-[13px] [&_[data-slot=table]_th]:text-[13px] [&_[data-slot=table]_th_*]:text-[13px]'
      )}
      mobile={
        <UsageLogsMobileList
          table={table}
          isLoading={isLoadingData}
          logCategory={logCategory}
        />
      }
      toolbar={
        isCommon ? (
          <CommonLogsFilterBar table={table} />
        ) : (
          <TaskLogsFilterBar table={table} logCategory={logCategory} />
        )
      }
      renderRow={(row) => {
        const logType = (row.original as Record<string, unknown>).type as
          | number
          | undefined
        let tintClass =
          isCommon && logType != null ? (logTypeRowTint[logType] ?? '') : ''
        if (isCommon) {
          const other = parseLogOther(
            ((row.original as Record<string, unknown>).other as string) ?? ''
          )
          if (other?.empty_failure) {
            tintClass = emptyFailureRowTint
          }
          if (isAdminView && other?.admin_info?.quota_saturation) {
            tintClass = quotaSaturationRowTint
          }
        }

        return (
          <DataTableRow
            key={row.id}
            row={row}
            className={cn('transition-colors', tintClass)}
            getColumnClassName={getColumnClassName}
            cellRenderColumns={table.options.columns}
          />
        )
      }}
    />
  )
}
