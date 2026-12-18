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
import type {
  ColumnDef,
  OnChangeFn,
  Row,
  SortingState,
} from '@tanstack/react-table'
import { AlertTriangle, Eye, EyeOff, Pencil, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDebouncedColumnFilter,
  useDataTable,
  useDataTableViewMode,
} from '@/components/data-table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { hasPermission } from '@/lib/admin-permissions'
import { getLobeIcon } from '@/lib/lobe-icon'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  getChannels,
  searchChannels,
  getGroups,
  getChannelAggregates,
} from '../api'
import { DEFAULT_PAGE_SIZE, CHANNEL_STATUS_OPTIONS } from '../constants'
import { useChannelPriorityDrag } from '../hooks/use-channel-priority-drag'
import { useChannelPriorityOrder } from '../hooks/use-channel-priority-order'
import {
  channelsQueryKeys,
  aggregateChannelsByAggregate,
  aggregateChannelsByTag,
  isChannelAggregateRow,
  getChannelTableRowId,
  isTagAggregateRow,
  getChannelTypeIcon,
  getChannelTypeLabel,
  hasAdmissionMonitor,
  isChannelEffectivelyEnabled,
} from '../lib'
import type { Channel, ChannelBatchFilter, ChannelSortBy } from '../types'
import { ChannelCard } from './channel-card'
import { ChannelPriorityContext } from './channel-priority-context'
import {
  ChannelPriorityHandle,
  ChannelPriorityModeToggle,
  ChannelPriorityStatus,
} from './channel-priority-controls'
import { ChannelPriorityDropHint } from './channel-priority-drop-hint'
import { useChannelsColumns } from './channels-columns'
import { useChannels } from './channels-provider'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { ChannelBatchEditDialog } from './dialogs/channel-batch-edit-dialog'

const route = getRouteApi('/_authenticated/channels/')
const CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY = 'channels:column-visibility'
const CHANNELS_COLUMN_SIZING_STORAGE_KEY = 'channels:column-sizing'
const CHANNELS_VIEW_MODE_STORAGE_KEY = 'channels:view-mode'
const CHANNELS_TABLE_STATE_STORAGE_KEY = 'channels:admin'

const CHANNEL_SORTABLE_COLUMNS = new Set<ChannelSortBy>([
  'id',
  'name',
  'priority',
  'balance',
  'response_time',
  'test_time',
])

function isDisabledChannelRow(channel: Channel) {
  return (
    !isTagAggregateRow(channel) &&
    !isChannelAggregateRow(channel) &&
    !isChannelEffectivelyEnabled(channel)
  )
}

export function ChannelsTable() {
  const { t } = useTranslation()
  const navigate = route.useNavigate()
  const {
    enableTagMode,
    sorting,
    setSorting,
    batchMode,
    sensitiveVisible,
    setSensitiveVisible,
    priorityActionContainer,
  } = useChannels()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const idSort = sorting[0]?.id === 'id'
  const defaultPageSize = isMobile ? 10 : DEFAULT_PAGE_SIZE
  const [showFilteredBatchEdit, setShowFilteredBatchEdit] = useState(false)
  const [aggregateBatchEditIds, setAggregateBatchEditIds] = useState<number[]>(
    []
  )
  const [showAggregateBatchEdit, setShowAggregateBatchEdit] = useState(false)

  // URL state management
  const {
    globalFilter,
    onGlobalFilterChange,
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
      pageSizeStorageKey: 'channels:admin:page-size',
    },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      {
        columnId: 'status',
        searchKey: 'status',
        type: 'array',
      },
      { columnId: 'type', searchKey: 'type', type: 'array' },
      { columnId: 'group', searchKey: 'group', type: 'array' },
      { columnId: 'aggregate_id', searchKey: 'aggregate_id', type: 'array' },
      { columnId: 'model', searchKey: 'model', type: 'string' },
    ],
  })
  const handleAggregateFilter = useCallback(
    (aggregateId: number) => {
      navigate({
        search: (previous) => ({
          ...previous,
          page: undefined,
          aggregate_id: [String(aggregateId)],
        }),
      })
    },
    [navigate]
  )

  // Extract filters from column filters
  const statusFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'status')?.value as string[]) || [],
    [columnFilters]
  )
  const typeFilter = useMemo(
    () => (columnFilters.find((f) => f.id === 'type')?.value as string[]) || [],
    [columnFilters]
  )
  const groupFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'group')?.value as string[]) || [],
    [columnFilters]
  )
  const aggregateColumnFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'aggregate_id')?.value as string[]) ||
      [],
    [columnFilters]
  )
  const activeAggregateId = useMemo(() => {
    const selected = aggregateColumnFilter.find((v) => v !== 'all')
    if (selected === undefined) return undefined
    const parsed = Number(selected)
    return Number.isFinite(parsed) && parsed >= 0 ? parsed : undefined
  }, [aggregateColumnFilter])
  const {
    value: modelFilter,
    inputValue: modelFilterInput,
    onChange: onModelFilterInputChange,
    onCompositionStart: onModelFilterCompositionStart,
    onCompositionEnd: onModelFilterCompositionEnd,
    resetInput: resetModelFilterInput,
  } = useDebouncedColumnFilter({
    columnFilters,
    columnId: 'model',
    onColumnFiltersChange,
  })

  // Determine whether to use search or regular list API
  const shouldSearch = Boolean(globalFilter?.trim() || modelFilter.trim())

  const batchFilter = useMemo<ChannelBatchFilter>(
    () => ({
      keyword: globalFilter?.trim() || '',
      model: modelFilter.trim(),
      group:
        groupFilter.length > 0 && !groupFilter.includes('all')
          ? groupFilter[0]
          : '',
      status:
        statusFilter.length > 0 && !statusFilter.includes('all')
          ? statusFilter[0]
          : '',
      type:
        typeFilter.length > 0 && !typeFilter.includes('all')
          ? Number(typeFilter[0])
          : undefined,
      aggregate_id: activeAggregateId,
    }),
    [
      globalFilter,
      groupFilter,
      modelFilter,
      statusFilter,
      typeFilter,
      activeAggregateId,
    ]
  )

  const sortParams = useMemo(() => {
    const activeSort = sorting[0]
    if (
      !activeSort ||
      !CHANNEL_SORTABLE_COLUMNS.has(activeSort.id as ChannelSortBy)
    ) {
      return {}
    }

    return {
      sort_by: activeSort.id as ChannelSortBy,
      sort_order: activeSort.desc ? 'desc' : 'asc',
    } as const
  }, [sorting])

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting(updater)
    if (pagination.pageIndex > 0) {
      onPaginationChange({ ...pagination, pageIndex: 0 })
    }
  }

  // Fetch groups for filter
  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
  })

  const { data: aggregatesData } = useQuery({
    queryKey: channelsQueryKeys.aggregates(),
    queryFn: async () => requireServerSuccess(await getChannelAggregates()),
  })
  const aggregatesWithAdmissionLimits = useMemo(
    () =>
      new Set(
        (aggregatesData?.data ?? [])
          .filter((aggregate) => hasAdmissionMonitor(aggregate))
          .map((aggregate) => aggregate.id)
      ),
    [aggregatesData?.data]
  )

  const groupOptions = useMemo(
    () =>
      (groupsData?.data || []).map((g) => ({
        label: g,
        value: g,
      })),
    [groupsData]
  )

  const aggregateFilterOptions = useMemo(
    () => [
      { label: t('All Aggregates'), value: 'all' },
      { label: t('Standalone (No Aggregate)'), value: '0' },
      ...(aggregatesData?.data || []).map((agg) => ({
        label: sensitiveVisible ? agg.name : '••••',
        value: String(agg.id),
        count: agg.child_count,
      })),
    ],
    [aggregatesData?.data, sensitiveVisible, t]
  )

  // Fetch channels data
  // eslint-disable-next-line @tanstack/query/exhaustive-deps
  const { data, isLoading, isFetching, isError, error, refetch } = useQuery({
    queryKey: channelsQueryKeys.list({
      keyword: globalFilter,
      model: modelFilter,
      group:
        groupFilter.length > 0 && !groupFilter.includes('all')
          ? groupFilter[0]
          : undefined,
      status:
        statusFilter.length > 0 && !statusFilter.includes('all')
          ? statusFilter[0]
          : undefined,
      type:
        typeFilter.length > 0 && !typeFilter.includes('all')
          ? Number(typeFilter[0])
          : undefined,
      aggregate_id: activeAggregateId,
      tag_mode: enableTagMode,
      aggregate_mode: !enableTagMode,
      id_sort: idSort,
      ...sortParams,
      p: pagination.pageIndex + 1,
      page_size: pagination.pageSize,
    }),
    queryFn: async () => {
      if (shouldSearch) {
        return requireServerSuccess(
          await searchChannels({
            keyword: globalFilter,
            model: modelFilter,
            group:
              groupFilter.length > 0 && !groupFilter.includes('all')
                ? groupFilter[0]
                : undefined,
            status:
              statusFilter.length > 0 && !statusFilter.includes('all')
                ? statusFilter[0]
                : undefined,
            type:
              typeFilter.length > 0 && !typeFilter.includes('all')
                ? Number(typeFilter[0])
                : undefined,
            aggregate_id: activeAggregateId,
            tag_mode: enableTagMode,
            aggregate_mode: !enableTagMode,
            id_sort: idSort,
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      } else {
        return requireServerSuccess(
          await getChannels({
            group:
              groupFilter.length > 0 && !groupFilter.includes('all')
                ? groupFilter[0]
                : undefined,
            status:
              statusFilter.length > 0 && !statusFilter.includes('all')
                ? statusFilter[0]
                : undefined,
            type:
              typeFilter.length > 0 && !typeFilter.includes('all')
                ? Number(typeFilter[0])
                : undefined,
            aggregate_id: activeAggregateId,
            tag_mode: enableTagMode,
            aggregate_mode: !enableTagMode,
            id_sort: idSort,
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      }
    },
    placeholderData: (previousData) => previousData,
  })

  // Apply tag aggregation if tag mode is enabled
  const channels = useMemo(() => {
    const rawChannels = data?.data?.items || []

    if (enableTagMode && rawChannels.length > 0) {
      return aggregateChannelsByTag(rawChannels)
    }

    if (!enableTagMode && rawChannels.length > 0) {
      return aggregateChannelsByAggregate(rawChannels, aggregatesData?.data)
    }

    return rawChannels
  }, [data, enableTagMode, aggregatesData?.data])

  const totalCount = data?.data?.total || 0
  const typeCounts = data?.data?.type_counts
  const [viewMode, setViewMode] = useDataTableViewMode({
    storageKey: CHANNELS_VIEW_MODE_STORAGE_KEY,
    defaultMode: 'card',
  })
  const user = useAuthStore((state) => state.auth.user)
  const sortField = (sorting[0]?.id ??
    (idSort ? 'id' : 'priority')) as ChannelSortBy
  const sortDesc = sorting[0]?.desc ?? true
  const [reorderEnabled, setReorderEnabled] = useState(false)
  const canReorder =
    sortField === 'priority' &&
    !enableTagMode &&
    hasPermission(user, 'channel', 'write')
  const reorderActive = reorderEnabled && canReorder
  useEffect(() => {
    // eslint-disable-next-line react/set-state-in-effect -- Revoke reorder mode when permission or sort scope disallows it.
    if (!canReorder) setReorderEnabled(false)
  }, [canReorder])
  const reorderScope = JSON.stringify([
    viewMode,
    reorderActive,
    sorting,
    idSort,
    enableTagMode,
    columnFilters,
    globalFilter,
    pagination,
    channels.map((channel) => [channel.id, channel.priority]),
  ])
  const priorityOrder = useChannelPriorityOrder({
    channels,
    desc: sortDesc,
    scope: reorderScope,
    enabled: reorderActive,
  })
  const drag = useChannelPriorityDrag({
    items: channels,
    desc: sortDesc,
    enabled: reorderActive && !priorityOrder.saving && !isFetching,
    scope: reorderScope,
    begin: priorityOrder.begin,
    select: priorityOrder.select,
    commit: priorityOrder.commit,
    cancel: priorityOrder.cancel,
    previewStore: priorityOrder.previewStore,
  })
  let dragReason: 'sort' | 'tag' | 'permission' | 'busy' | null = null
  if (sortField !== 'priority') dragReason = 'sort'
  else if (enableTagMode) dragReason = 'tag'
  else if (!hasPermission(user, 'channel', 'write')) dragReason = 'permission'
  else if (priorityOrder.saving || isFetching) dragReason = 'busy'
  const dragControls = useMemo(
    () => ({ reason: dragReason, start: drag.start, keyDown: drag.keyDown }),
    [dragReason, drag.start, drag.keyDown]
  )

  useEffect(() => {
    const now = Date.now() / 1000
    let next: number | undefined
    for (const channel of data?.data?.items || []) {
      const transition = channel.schedule_state?.next_transition_at
      if (!transition || transition <= now) continue
      if (!next || transition < next) next = transition
    }
    if (!next) return
    const delay = Math.min(
      Math.max((next - Date.now() / 1000) * 1000 + 250, 250),
      2_147_000_000
    )
    const timer = window.setTimeout(() => void refetch(), delay)
    return () => window.clearTimeout(timer)
  }, [data, refetch])

  // Reuse the same handle cell in the table and channel cards.
  const baseColumns = useChannelsColumns({
    enableSelection: batchMode,
    aggregatesWithAdmissionLimits,
    onBatchEditAggregate: (ids) => {
      setAggregateBatchEditIds(ids)
      setShowAggregateBatchEdit(true)
    },
    onAggregateFilter: handleAggregateFilter,
  })
  const columns = useMemo<ColumnDef<Channel>[]>(
    () =>
      reorderActive
        ? [
            {
              id: 'reorder',
              header: '',
              size: 40,
              minSize: 40,
              maxSize: 40,
              enableSorting: false,
              enableHiding: false,
              enableResizing: false,
              meta: { mobileHidden: true },
              cell: ({ row }) => <ChannelPriorityHandle id={row.original.id} />,
            },
            ...baseColumns,
          ]
        : baseColumns,
    [baseColumns, reorderActive]
  )

  // React Table instance
  const { table } = useDataTable({
    data: priorityOrder.items,
    columns,
    tableStateStorageKey: CHANNELS_TABLE_STATE_STORAGE_KEY,
    totalCount,
    sorting,
    initialPagination: { pageIndex: 0, pageSize: defaultPageSize },
    initialColumnVisibility: {
      models: false,
      tag: false,
    },
    columnVisibilityStorageKey: CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY,
    columnSizingStorageKey: isMobile
      ? false
      : CHANNELS_COLUMN_SIZING_STORAGE_KEY,
    columnFilters,
    pagination,
    globalFilter,
    enableRowSelection: batchMode
      ? (row: Row<Channel>) =>
          !isTagAggregateRow(row.original) &&
          !isChannelAggregateRow(row.original)
      : false,
    onSortingChange: handleSortingChange,
    onColumnFiltersChange,
    onPaginationChange,
    onGlobalFilterChange,
    getRowId: getChannelTableRowId,
    getSubRows: (row: Channel & { children?: Channel[] }) => row.children,
    manualPagination: true,
    manualSorting: true,
    manualFiltering: true,
    withExpandedRowModel: true,
    enableColumnResizing: !isMobile,
    ensurePageInRange,
  })

  useEffect(() => {
    table.setColumnOrder((current) => {
      const orderWithoutSelection = current.filter((id) => id !== 'select')
      const nextOrder = batchMode
        ? ['select', ...orderWithoutSelection]
        : orderWithoutSelection

      const isUnchanged =
        current.length === nextOrder.length &&
        current.every((id, index) => id === nextOrder[index])
      return isUnchanged ? current : nextOrder
    })
  }, [batchMode, table])

  useEffect(() => {
    if (!batchMode) table.resetRowSelection()
  }, [batchMode, table])

  // Prepare filter options from existing channel types only.
  const typeFilterOptions = useMemo(() => {
    const counts = typeCounts || {}
    const typeIds = Object.entries(counts)
      .map(([type, count]) => ({
        type: Number(type),
        count: Number(count) || 0,
      }))
      .filter((item) => item.type > 0 && item.count > 0)
      .sort((a, b) => {
        const labelA = t(getChannelTypeLabel(a.type))
        const labelB = t(getChannelTypeLabel(b.type))
        return labelA.localeCompare(labelB)
      })

    const selectedType = typeFilter.find((value) => value !== 'all')
    if (selectedType) {
      const selectedTypeId = Number(selectedType)
      const alreadyIncluded = typeIds.some(
        (item) => item.type === selectedTypeId
      )
      if (selectedTypeId > 0 && !alreadyIncluded) {
        typeIds.push({
          type: selectedTypeId,
          count: Number(counts[selectedType]) || 0,
        })
      }
    }

    const totalTypes = Object.values(counts).reduce(
      (sum, count) => sum + (Number(count) || 0),
      0
    )

    return [
      {
        label: 'All Types',
        value: 'all',
        count: totalTypes,
      },
      ...typeIds.map((item) => {
        const iconName = getChannelTypeIcon(item.type)
        return {
          label: getChannelTypeLabel(item.type),
          value: String(item.type),
          count: item.count,
          iconNode: getLobeIcon(iconName, 16),
        }
      }),
    ]
  }, [t, typeCounts, typeFilter])

  const groupFilterOptions = [
    { label: t('All Groups'), value: 'all' },
    ...groupOptions.map((option) => ({
      ...option,
      label: sensitiveVisible ? option.label : '••••',
    })),
  ]

  const isLoadingData = isLoading || (isFetching && !data)
  const errorMessage =
    error instanceof Error ? error.message : t('Failed to load channels')

  const tablePage = (
    <>
      <DataTablePage
        table={table}
        columns={columns}
        isLoading={isLoadingData}
        isFetching={isFetching}
        emptyTitle={t('No Channels Found')}
        emptyDescription={t(
          'No channels available. Create your first channel to get started.'
        )}
        skeletonKeyPrefix='channel-skeleton'
        enableCardView
        viewModeStorageKey={CHANNELS_VIEW_MODE_STORAGE_KEY}
        renderCard={(row, { isSelected }) => (
          <ChannelCard
            row={row}
            isSelected={isSelected}
            reorderEnabled={reorderActive}
          />
        )}
        cardGridClassName='grid grid-cols-1 gap-3 sm:gap-4 lg:grid-cols-3'
        viewMode={viewMode}
        onViewModeChange={setViewMode}
        applyHeaderSize
        afterTable={<ChannelPriorityStatus order={priorityOrder} />}
        toolbarProps={{
          collapsibleOnMobile: true,
          searchPlaceholder: t('Filter by name, ID, or key...'),
          searchDebounceMs: 500,
          onReset: () => {
            resetModelFilterInput()
          },
          additionalSearch: (
            <Input
              placeholder={t('Filter by model...')}
              value={modelFilterInput}
              onChange={onModelFilterInputChange}
              onCompositionStart={onModelFilterCompositionStart}
              onCompositionEnd={onModelFilterCompositionEnd}
              className='w-full sm:w-[150px] lg:w-[180px]'
            />
          ),
          filters: [
            {
              columnId: 'status',
              title: t('Status'),
              options: [...CHANNEL_STATUS_OPTIONS],
              singleSelect: true,
            },
            {
              columnId: 'type',
              title: t('Type'),
              options: typeFilterOptions,
              singleSelect: true,
            },
            {
              columnId: 'group',
              title: t('Group'),
              options: groupFilterOptions,
              singleSelect: true,
              translateOptionLabels: false,
            },
            {
              columnId: 'aggregate_id',
              title: t('Aggregate'),
              options: aggregateFilterOptions,
              singleSelect: true,
            },
          ],
          preActions: (
            <>
              {batchMode && (
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        variant='ghost'
                        size='icon'
                        onClick={() => setShowFilteredBatchEdit(true)}
                        aria-label={t('Batch Edit Channels')}
                        className='text-muted-foreground hover:text-foreground size-8'
                      />
                    }
                  >
                    <Pencil />
                  </TooltipTrigger>
                  <TooltipContent>{t('Batch Edit Channels')}</TooltipContent>
                </Tooltip>
              )}
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      variant='ghost'
                      size='icon'
                      onClick={() => setSensitiveVisible(!sensitiveVisible)}
                      aria-label={sensitiveVisible ? t('Hide') : t('Show')}
                      className='text-muted-foreground hover:text-foreground size-8'
                    />
                  }
                >
                  {sensitiveVisible ? <Eye /> : <EyeOff />}
                </TooltipTrigger>
                <TooltipContent>
                  {sensitiveVisible ? t('Hide') : t('Show')}
                </TooltipContent>
              </Tooltip>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      variant='ghost'
                      size='icon'
                      onClick={() => void refetch()}
                      aria-label={t('Refresh')}
                      aria-busy={isFetching}
                      className='text-muted-foreground hover:text-foreground size-8'
                    />
                  }
                >
                  <RefreshCw
                    aria-hidden
                    className={cn(isFetching && 'animate-spin')}
                  />
                </TooltipTrigger>
                <TooltipContent>{t('Refresh')}</TooltipContent>
              </Tooltip>
            </>
          ),
        }}
        getRowClassName={(row, { isMobile }) => {
          if (!isDisabledChannelRow(row.original)) {
            return undefined
          }
          if (isMobile) {
            return DISABLED_ROW_MOBILE
          }
          return DISABLED_ROW_DESKTOP
        }}
        bulkActions={
          batchMode ? (
            <DataTableBulkActions table={table} filter={batchFilter} />
          ) : null
        }
        bulkActionsOnMobile
      />
      <ChannelBatchEditDialog
        open={showFilteredBatchEdit}
        onOpenChange={setShowFilteredBatchEdit}
        selectedIds={[]}
        filter={batchFilter}
        onSuccess={() => table.resetRowSelection()}
      />
      <ChannelBatchEditDialog
        open={showAggregateBatchEdit}
        onOpenChange={setShowAggregateBatchEdit}
        selectedIds={aggregateBatchEditIds}
        filter={batchFilter}
        onSuccess={() => setAggregateBatchEditIds([])}
      />
    </>
  )

  if (isError && !data) {
    return (
      <div className='flex min-h-56 items-center justify-center'>
        <Alert className='max-w-lg'>
          <AlertTriangle className='h-4 w-4' />
          <AlertDescription className='flex items-center justify-between gap-3'>
            <span>{errorMessage}</span>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => void refetch()}
            >
              <RefreshCw className='h-4 w-4' />
              {t('Retry')}
            </Button>
          </AlertDescription>
        </Alert>
      </div>
    )
  }

  return (
    <ChannelPriorityContext.Provider value={dragControls}>
      {priorityActionContainer &&
        createPortal(
          <ChannelPriorityModeToggle
            active={reorderActive}
            viewMode={viewMode}
            reason={dragReason}
            onChange={() => setReorderEnabled((value) => !value)}
          />,
          priorityActionContainer
        )}
      <ChannelPriorityDropHint
        container={drag.feedbackContainer}
        order={priorityOrder}
        channels={channels}
      />
      {/* eslint-disable react/refs -- The drag hook supplies its DOM ref and pointer handlers to this root. */}
      <div
        ref={drag.root}
        role='region'
        aria-label={t('Channels')}
        {...drag.rootEvents}
        className='relative h-full min-h-0 data-[priority-dragging=true]:select-none data-[priority-dragging=true]:[&_[data-sortable-id]]:pointer-events-none'
      >
        <div className='flex h-full min-h-0 flex-col gap-2'>
          {isError && (
            <Alert>
              <AlertTriangle className='h-4 w-4' />
              <AlertDescription className='flex items-center justify-between gap-3'>
                <span>{errorMessage}</span>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => void refetch()}
                >
                  <RefreshCw className='h-4 w-4' />
                  {t('Retry')}
                </Button>
              </AlertDescription>
            </Alert>
          )}
          {tablePage}
        </div>
      </div>
      {/* eslint-enable react/refs */}
    </ChannelPriorityContext.Provider>
  )
}
