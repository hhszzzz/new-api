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
/* eslint-disable react-refresh/only-export-components */
import { useQueryClient } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  ListOrdered,
  Shuffle,
  SlidersHorizontal,
} from 'lucide-react'
import { useState, useMemo, useContext, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ClientPolicyIndicator } from '@/components/client-policy-indicator'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { BadgeListCell } from '@/components/data-table'
import { GroupBadge } from '@/components/group-badge'
import { ProviderBadge } from '@/components/provider-badge'
import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { TableId } from '@/components/table-id'
import { TruncatedText } from '@/components/truncated-text'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatCurrencyFromUSD,
  formatQuotaWithCurrency,
  getCurrencyLabel,
} from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { truncateText } from '@/lib/utils'

import { getCodexUsage, updateChannelBalance } from '../api'
import {
  CHANNEL_EFFECTIVE_STATUS_CONFIG,
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_VLLM,
  CHANNEL_TYPE_SGLANG,
} from '../constants'
import {
  useChannelBalanceQueryable,
  useChannelModelFetchable,
} from '../hooks/use-task-plugin-option'
import {
  formatRelativeTime,
  formatResponseTime,
  getBalanceVariant,
  getChannelTypeIcon,
  getChannelTypeLabel,
  getChannelEffectiveStatus,
  isChannelEffectivelyEnabled,
  getResponseTimeConfig,
  isMultiKeyChannel,
  parseModelsList,
  parseGroupsList,
  parseChannelSettings,
  parseChannelOtherSettings,
  channelsQueryKeys,
  handleUpdateChannelField,
  handleUpdateTagField,
  handleUpdateAggregateField,
  createChannelFieldUpdateScheduler,
  hasAdmissionMonitor,
  isTagAggregateRow,
  isChannelAggregateRow,
  type ChannelAggregateRow,
  type TagRow,
} from '../lib'
import {
  formatChannelBalanceSummary,
  getChannelBalanceUsedPercent,
} from '../lib/channel-balance'
import {
  disabledGroupsForModel,
  parseDisabledModels,
} from '../lib/disabled-models'
import { parseUpstreamUpdateMeta } from '../lib/upstream-update-utils'
import type { Channel } from '../types'
import { AggregateUpstreamUpdateTags } from './aggregate-upstream-update-tags'
import { ChannelAdmissionSummaryCell } from './channel-admission-summary-cell'
import { ChannelBalanceDetails } from './channel-balance-details'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'
import { TaskPluginChannelBadge } from './channel-type-badge'
import { useChannels } from './channels-provider'
import { DataTableAggregateRowActions } from './data-table-aggregate-row-actions'
import { DataTableRowActions } from './data-table-row-actions'
import { DataTableTagRowActions } from './data-table-tag-row-actions'
import { BalanceQueryDialog } from './dialogs/balance-query-dialog'
import {
  CodexUsageDialog,
  type CodexUsageDialogData,
} from './dialogs/codex-usage-dialog'
import { NumericSpinnerInput } from './numeric-spinner-input'

const SCHEDULE_REASON_LABELS = {
  none: 'Available now',
  before_start: 'Not started',
  paused: 'Temporarily paused',
  expired: 'Expired',
  outside_weekly_window: 'Outside weekly window',
} as const

function parseIonetMeta(otherInfo: string | null | undefined): null | {
  source?: string
  deployment_id?: string
} {
  if (!otherInfo) {
    return null
  }
  try {
    const parsed = JSON.parse(otherInfo)
    if (parsed && typeof parsed === 'object') {
      return parsed
    }
  } catch {
    return null
  }
  return null
}

/**
 * Upstream update tags (+N / -N) shown on channel name for model-fetchable channels
 */
function UpstreamUpdateTags({ channel }: { channel: Channel }) {
  const { upstream, setCurrentRow } = useChannels()
  const modelFetchable = useChannelModelFetchable(channel)
  if (!modelFetchable) {
    return null
  }

  const meta = parseUpstreamUpdateMeta(channel.settings)
  if (!meta.enabled) {
    return null
  }

  const addCount = meta.pendingAddModels.length
  const removeCount = meta.pendingRemoveModels.length
  if (addCount === 0 && removeCount === 0) {
    return null
  }

  return (
    <div className='flex items-center gap-0.5'>
      {addCount > 0 && (
        <StatusBadge
          label={`+${addCount}`}
          variant='success'
          size='sm'
          copyable={false}
          className='cursor-pointer'
          onClick={(e: React.MouseEvent) => {
            e.stopPropagation()
            setCurrentRow(channel)
            upstream.openModal(
              channel,
              meta.pendingAddModels,
              meta.pendingRemoveModels,
              'add'
            )
          }}
        />
      )}
      {removeCount > 0 && (
        <StatusBadge
          label={`-${removeCount}`}
          variant='danger'
          size='sm'
          copyable={false}
          className='cursor-pointer'
          onClick={(e: React.MouseEvent) => {
            e.stopPropagation()
            setCurrentRow(channel)
            upstream.openModal(
              channel,
              meta.pendingAddModels,
              meta.pendingRemoveModels,
              'remove'
            )
          }}
        />
      )}
    </div>
  )
}

/**
 * Priority cell component with inline editing
 */
function PriorityCell({ channel }: { channel: Channel }) {
  if (isTagAggregateRow(channel)) {
    return <TagPriorityCell channel={channel} />
  }

  if (isChannelAggregateRow(channel)) {
    return <AggregatePriorityCell channel={channel} />
  }

  return (
    <ChannelFieldCell
      channelId={channel.id}
      value={channel.priority}
      field='priority'
      min={-999}
    />
  )
}

function AggregatePriorityCell({ channel }: { channel: ChannelAggregateRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const priority = channel.priority
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const childIds = (channel.children || []).map((child) => child.id)
  const name = channel.aggregate_name || t('Aggregate')

  return (
    <>
      <NumericSpinnerInput
        value={priority ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={-999}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the priority to {{value}} for all {{count}} channel(s) in aggregate "{{name}}". Continue?',
          { value: pendingValue, count: childIds.length, name }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            void handleUpdateAggregateField(
              childIds,
              'priority',
              pendingValue,
              queryClient
            )
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

function AggregateWeightCell({ channel }: { channel: ChannelAggregateRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const weight = channel.weight
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const childIds = (channel.children || []).map((child) => child.id)
  const name = channel.aggregate_name || t('Aggregate')

  return (
    <>
      <NumericSpinnerInput
        value={weight ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={0}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the weight to {{value}} for all {{count}} channel(s) in aggregate "{{name}}". Continue?',
          { value: pendingValue, count: childIds.length, name }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            void handleUpdateAggregateField(
              childIds,
              'weight',
              pendingValue,
              queryClient
            )
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

function TagPriorityCell({ channel }: { channel: TagRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const priority = channel.priority
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const tag = channel.tag || ''
  const channelCount = channel.children?.length || 0

  return (
    <>
      <NumericSpinnerInput
        value={priority ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={-999}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the priority to {{value}} for all {{count}} channel(s) with tag "{{tag}}". Continue?',
          { value: pendingValue, count: channelCount, tag }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            handleUpdateTagField(tag, 'priority', pendingValue, queryClient)
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

function ChannelFieldCell({
  channelId,
  value,
  field,
  min,
}: {
  channelId: number
  value: number | null | undefined
  field: 'priority' | 'weight'
  min: number
}) {
  const queryClient = useQueryClient()
  const fieldUpdateScheduler = useMemo(
    () =>
      createChannelFieldUpdateScheduler((nextValue) => {
        void handleUpdateChannelField(channelId, field, nextValue, queryClient)
      }),
    [channelId, field, queryClient]
  )

  useEffect(() => () => fieldUpdateScheduler.flush(), [fieldUpdateScheduler])

  return (
    <NumericSpinnerInput
      value={value ?? 0}
      onChange={fieldUpdateScheduler.schedule}
      onCommit={fieldUpdateScheduler.flush}
      min={min}
    />
  )
}

/**
 * Weight cell component with inline editing
 */
function WeightCell({ channel }: { channel: Channel }) {
  if (isTagAggregateRow(channel)) {
    return <TagWeightCell channel={channel} />
  }

  if (isChannelAggregateRow(channel)) {
    return <AggregateWeightCell channel={channel} />
  }

  return (
    <ChannelFieldCell
      channelId={channel.id}
      value={channel.weight}
      field='weight'
      min={0}
    />
  )
}

function TagWeightCell({ channel }: { channel: TagRow }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const weight = channel.weight
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [pendingValue, setPendingValue] = useState<number | null>(null)
  const tag = channel.tag || ''
  const channelCount = channel.children?.length || 0

  return (
    <>
      <NumericSpinnerInput
        value={weight ?? 0}
        onChange={(value) => {
          setPendingValue(value)
          setConfirmOpen(true)
        }}
        min={0}
      />
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Confirm Batch Update')}
        desc={t(
          'This will update the weight to {{value}} for all {{count}} channel(s) with tag "{{tag}}". Continue?',
          { value: pendingValue, count: channelCount, tag }
        )}
        confirmText={t('Update')}
        handleConfirm={() => {
          if (pendingValue !== null) {
            handleUpdateTagField(tag, 'weight', pendingValue, queryClient)
          }
          setConfirmOpen(false)
        }}
      />
    </>
  )
}

/**
 * Inline balance/used values longer than this switch to locale-aware compact
 * notation (e.g. "$28万"); the precise value stays available in the tooltip.
 */
const MAX_INLINE_BALANCE_CHARS = 8
const SENSITIVE_MASK = '••••'

/**
 * Balance cell component with click to update
 */
export function BalanceCell({ channel }: { channel: Channel }) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const layout = useContext(ChannelRowActionsLayoutContext)
  const { sensitiveVisible, setCurrentRow, setOpen } = useChannels()
  const isTagRow = isTagAggregateRow(channel)
  const isChannelAggregate = isChannelAggregateRow(channel)
  const balance = channel.balance || 0
  const usedQuota = channel.used_quota || 0
  const balanceQueryable = useChannelBalanceQueryable(channel)
  const detail = channel.balance_detail
  const usedPercent = getChannelBalanceUsedPercent(detail?.windows)
  const ownCurrency =
    detail?.amount != null &&
    Boolean(detail.currency?.trim()) &&
    detail.currency?.trim().toUpperCase() !== 'USD'
  const [isUpdating, setIsUpdating] = useState(false)
  const [rawBalanceResponse, setRawBalanceResponse] = useState<string | null>(
    null
  )
  const [codexUsageOpen, setCodexUsageOpen] = useState(false)
  const [codexUsageResponse, setCodexUsageResponse] =
    useState<CodexUsageDialogData | null>(null)
  const currencyLabel = getCurrencyLabel()
  const tokenSuffix = currencyLabel === 'Tokens' ? ' Tokens' : ''
  const withSuffix = (value: string) =>
    tokenSuffix && value !== '-' ? `${value}${tokenSuffix}` : value

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const balanceFormatOptions = {
    digitsLarge: 2,
    digitsSmall: 4,
    abbreviate: false,
    showSymbol: layout !== 'card',
  } as const
  // Precise values are kept for the tooltip; long values are shown compactly inline.
  const usedFull = withSuffix(
    formatQuotaWithCurrency(usedQuota, {
      digitsLarge: 2,
      digitsSmall: 4,
      abbreviate: true,
      showSymbol: layout !== 'card',
    })
  )
  const usedDisplay =
    usedFull.length > MAX_INLINE_BALANCE_CHARS
      ? withSuffix(
          formatQuotaWithCurrency(usedQuota, {
            compact: true,
            locale,
            showSymbol: layout !== 'card',
          })
        )
      : usedFull
  let remainingFull = withSuffix(
    formatCurrencyFromUSD(balance, balanceFormatOptions)
  )
  let remainingDisplay =
    remainingFull.length > MAX_INLINE_BALANCE_CHARS
      ? withSuffix(
          formatCurrencyFromUSD(balance, {
            compact: true,
            locale,
            showSymbol: layout !== 'card',
          })
        )
      : remainingFull
  if (!balanceQueryable) {
    remainingFull = '-'
    remainingDisplay = '-'
  } else if (
    detail?.unlimited ||
    ownCurrency ||
    (detail?.amount == null && usedPercent !== null)
  ) {
    // The upstream's own currency, an unlimited balance or its limits
    // replace the USD amount when the upstream reports them.
    remainingFull = formatChannelBalanceSummary(detail, balance, {
      ...balanceFormatOptions,
      locale,
    })
    remainingDisplay =
      remainingFull.length > MAX_INLINE_BALANCE_CHARS
        ? formatChannelBalanceSummary(detail, balance, {
            compact: true,
            locale,
          })
        : remainingFull
  }
  const usedLabel = `${t('Used:')} ${usedFull}`
  const remainingLabel = `${t('Remaining:')} ${remainingFull}`
  const maskedUsedLabel = `${t('Used:')} ${SENSITIVE_MASK}`
  const maskedRemainingLabel = `${t('Remaining:')} ${SENSITIVE_MASK}`

  // Synthetic summary rows only show cumulative usage; balance refresh and
  // provider-specific actions remain available on concrete child channels.
  if (isTagRow || isChannelAggregate) {
    return (
      <TooltipProvider>
        <Tooltip>
          <TooltipTrigger
            render={
              <StatusBadge
                label={sensitiveVisible ? usedDisplay : SENSITIVE_MASK}
                variant='neutral'
                size='sm'
                copyable={false}
                showDot={false}
                className='-ml-1.5 cursor-help'
              />
            }
          />
          <TooltipContent>
            <p>{sensitiveVisible ? usedLabel : maskedUsedLabel}</p>
          </TooltipContent>
        </Tooltip>
      </TooltipProvider>
    )
  }

  // Regular channel row: show used and remaining with click to update
  const variant = getBalanceVariant(balance)
  const isInferenceChannel =
    channel.type === CHANNEL_TYPE_VLLM || channel.type === CHANNEL_TYPE_SGLANG
  const inferenceStatusLabel =
    channel.type === CHANNEL_TYPE_SGLANG ? t('SGLang status') : t('vLLM status')

  const handleClickUpdate = async () => {
    if (isInferenceChannel) {
      setCurrentRow(channel)
      setOpen('inference-status')
      return
    }
    if (isUpdating) {
      return
    }

    setIsUpdating(true)
    if (channel.type === 57) {
      try {
        const res = await getCodexUsage(channel.id)
        if (!res.success) {
          throw createServerError(res, t('Failed to fetch usage'))
        }
        setCodexUsageResponse(res)
        setCodexUsageOpen(true)
      } catch (error) {
        handleServerError(error, t('Failed to fetch usage'))
      } finally {
        setIsUpdating(false)
      }
      return
    }

    try {
      const response = await updateChannelBalance(channel.id)
      if (response.success && response.balance !== undefined) {
        toast.success(
          t('Balance updated: {{balance}}', {
            balance: formatChannelBalanceSummary(
              response.balance_detail,
              response.balance,
              { digitsLarge: 2, digitsSmall: 4, abbreviate: false, locale }
            ),
          })
        )
        void queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.lists(),
        })
      } else if (response.success && response.raw_response !== undefined) {
        setCurrentRow(channel)
        setRawBalanceResponse(response.raw_response)
      } else {
        handleServerError(response, t('Failed to update balance'))
      }
    } catch (error: unknown) {
      handleServerError(error, t('Failed to update balance'))
    } finally {
      setIsUpdating(false)
    }
  }
  let remainingBadgeLabel = sensitiveVisible ? remainingDisplay : SENSITIVE_MASK
  if (sensitiveVisible && isUpdating) {
    remainingBadgeLabel = t('Updating...')
  } else if (sensitiveVisible && channel.type === 57) {
    remainingBadgeLabel = t('Account Info')
  } else if (sensitiveVisible && isInferenceChannel) {
    remainingBadgeLabel = inferenceStatusLabel
  }
  let remainingTooltipLabel = remainingLabel
  if (!sensitiveVisible) {
    remainingTooltipLabel = maskedRemainingLabel
  } else if (channel.type === 57) {
    remainingTooltipLabel = t('Click to view Codex usage')
  } else if (isInferenceChannel) {
    remainingTooltipLabel = inferenceStatusLabel
  }
  let remainingBadgeVariant: StatusBadgeProps['variant'] = variant
  if (channel.type === 57 || isInferenceChannel) {
    remainingBadgeVariant = 'info'
  } else if (isUpdating || !balanceQueryable) {
    remainingBadgeVariant = 'neutral'
  } else if (detail?.unlimited) {
    remainingBadgeVariant = 'success'
  } else if (detail?.amount == null && usedPercent !== null) {
    remainingBadgeVariant = 'success'
    if (usedPercent >= 70) remainingBadgeVariant = 'warning'
    if (usedPercent >= 90) remainingBadgeVariant = 'danger'
  }
  const balanceClickable = !isInferenceChannel && balanceQueryable
  const remainingBadge = (
    <StatusBadge
      label={remainingBadgeLabel}
      variant={remainingBadgeVariant}
      icon={sensitiveVisible && detail?.error ? AlertTriangle : undefined}
      size='sm'
      copyable={false}
      showDot={false}
      className={balanceClickable ? 'cursor-pointer' : 'cursor-help'}
      onClick={balanceClickable ? handleClickUpdate : undefined}
    />
  )
  const balanceQueryHint = balanceClickable && channel.type !== 57

  return (
    <TooltipProvider>
      <div className='-ml-1.5 flex items-center gap-1'>
        <Tooltip>
          <TooltipTrigger
            render={
              <StatusBadge
                label={sensitiveVisible ? usedDisplay : SENSITIVE_MASK}
                variant='neutral'
                size='sm'
                copyable={false}
                showDot={false}
                className='cursor-help'
              />
            }
          />
          <TooltipContent>
            <p>{sensitiveVisible ? usedLabel : maskedUsedLabel}</p>
          </TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger
            render={
              isInferenceChannel ? (
                <Button
                  variant='ghost'
                  size='sm'
                  className='h-auto rounded-full p-0'
                  aria-haspopup='dialog'
                  onClick={handleClickUpdate}
                >
                  {remainingBadge}
                </Button>
              ) : (
                remainingBadge
              )
            }
          />
          <TooltipContent className='flex-col items-start'>
            <p>{remainingTooltipLabel}</p>
            {sensitiveVisible && balanceQueryHint && (
              <ChannelBalanceDetails
                result={detail}
                updatedTime={channel.balance_updated_time}
              />
            )}
            {balanceQueryHint && <p>{t('Click to update balance')}</p>}
          </TooltipContent>
        </Tooltip>
      </div>

      <CodexUsageDialog
        open={codexUsageOpen}
        onOpenChange={setCodexUsageOpen}
        channelName={channel.name}
        channelId={channel.id}
        channelDisplayName={sensitiveVisible ? undefined : SENSITIVE_MASK}
        channelDisplayId={sensitiveVisible ? undefined : SENSITIVE_MASK}
        response={codexUsageResponse}
        onRefresh={async () => {
          if (isUpdating) {
            return
          }
          setIsUpdating(true)
          try {
            const res = await getCodexUsage(channel.id)
            if (!res.success) {
              throw createServerError(res, t('Failed to fetch usage'))
            }
            setCodexUsageResponse(res)
          } catch (error) {
            handleServerError(error, t('Failed to fetch usage'))
          } finally {
            setIsUpdating(false)
          }
        }}
        isRefreshing={isUpdating}
      />
      {rawBalanceResponse !== null && (
        <BalanceQueryDialog
          initialRawResponse={rawBalanceResponse}
          open
          onOpenChange={(open) => {
            if (!open) {
              setRawBalanceResponse(null)
            }
          }}
        />
      )}
    </TooltipProvider>
  )
}

/**
 * Generate channels columns configuration
 */
export function useChannelsColumns(
  options: {
    enableSelection?: boolean
    aggregatesWithAdmissionLimits?: ReadonlySet<number>
    onBatchEditAggregate?: (ids: number[]) => void
    onAggregateFilter?: (aggregateId: number) => void
  } = {}
): ColumnDef<Channel>[] {
  const { t, i18n } = useTranslation()
  const { sensitiveVisible } = useChannels()
  const enableSelection = options.enableSelection ?? true
  const aggregatesWithAdmissionLimits = options.aggregatesWithAdmissionLimits
  const onBatchEditAggregate = options.onBatchEditAggregate
  const onAggregateFilter = options.onAggregateFilter
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  // The column definitions only depend on the translation function, the active
  // locale, and sensitive-data visibility. Memoizing keeps the array (and every
  // cell renderer reference) stable across unrelated re-renders, so react-table
  // does not invalidate the whole row model on each parent render.
  return useMemo<ColumnDef<Channel>[]>(
    () => [
      // Checkbox column
      ...(enableSelection
        ? [
            {
              id: 'select',
              header: ({ table }) => (
                <Checkbox
                  checked={table.getIsAllPageRowsSelected()}
                  indeterminate={table.getIsSomePageRowsSelected()}
                  onCheckedChange={(value) =>
                    table.toggleAllPageRowsSelected(!!value)
                  }
                  aria-label={t('Select all')}
                />
              ),
              cell: ({ row }) => {
                const isTagRow = isTagAggregateRow(row.original)
                const isChannelAggregate = isChannelAggregateRow(row.original)

                if (isTagRow) return null

                const checked = isChannelAggregate
                  ? row.subRows.length > 0 &&
                    row.subRows.every((child) => child.getIsSelected())
                  : row.getIsSelected()
                const indeterminate = isChannelAggregate
                  ? !checked &&
                    row.subRows.some(
                      (child) =>
                        child.getIsSelected() || child.getIsSomeSelected()
                    )
                  : row.getIsSomeSelected()

                return (
                  <Checkbox
                    checked={checked}
                    indeterminate={indeterminate}
                    onCheckedChange={(value) => {
                      if (isChannelAggregate) {
                        row.subRows.forEach((child) =>
                          child.toggleSelected(!!value, {
                            selectChildren: true,
                          })
                        )
                        return
                      }
                      row.toggleSelected(!!value, { selectChildren: true })
                    }}
                    aria-label={
                      isChannelAggregate
                        ? t('Select all channels in this aggregate')
                        : t('Select row')
                    }
                  />
                )
              },
              enableSorting: false,
              enableHiding: false,
              enableResizing: false,
              size: 40,
            } satisfies ColumnDef<Channel>,
          ]
        : []),

      // ID column
      {
        accessorKey: 'id',
        header: t('ID'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const id = row.getValue('id') as number
          return <TableId value={sensitiveVisible ? id : SENSITIVE_MASK} />
        },
        size: 80,
      },
      // Name column
      {
        accessorKey: 'name',
        header: t('Name'),
        meta: { mobileTitle: true },
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)
          const isChannelAggregate = isChannelAggregateRow(row.original)
          const name = row.getValue('name') as string
          const channel = row.original

          // Tag row with expand/collapse
          if (isTagRow) {
            const tag = (row.original as TagRow).tag || name
            const childrenCount = (row.original as TagRow).children?.length || 0

            return (
              <div className='flex items-center gap-2'>
                <Button
                  variant='ghost'
                  size='sm'
                  className='h-6 w-6 p-0'
                  onClick={row.getToggleExpandedHandler()}
                >
                  {row.getIsExpanded() ? (
                    <ChevronDown className='h-4 w-4' />
                  ) : (
                    <ChevronRight className='h-4 w-4' />
                  )}
                </Button>
                <div className='flex items-center gap-1.5'>
                  <span className='font-semibold'>Tag：{tag}</span>
                  <StatusBadge
                    label={`${childrenCount} channels`}
                    variant='blue'
                    size='sm'
                    copyable={false}
                  />
                </div>
              </div>
            )
          }

          if (isChannelAggregate) {
            const aggregateChannel = channel as ChannelAggregateRow
            const aggregateName =
              aggregateChannel.aggregate_name || t('Aggregate')
            const isExpanded = row.getIsExpanded()
            const sharedURL = aggregateChannel.aggregate_base_url?.trim()
            return (
              <div className='flex max-w-full min-w-0 items-center gap-2'>
                <div className='flex max-w-full min-w-0 flex-col gap-0.5'>
                  <div className='flex min-w-0 items-center gap-1.5'>
                    <Button
                      variant={isExpanded ? 'secondary' : 'outline'}
                      size='icon-xs'
                      onClick={row.getToggleExpandedHandler()}
                      data-state={isExpanded ? 'open' : 'closed'}
                      aria-label={isExpanded ? t('Collapse') : t('Expand')}
                      aria-expanded={isExpanded}
                    >
                      {isExpanded ? (
                        <ChevronDown className='h-4 w-4' />
                      ) : (
                        <ChevronRight className='h-4 w-4' />
                      )}
                    </Button>
                    <button
                      type='button'
                      className='truncate font-semibold hover:underline'
                      onClick={() => {
                        if (aggregateChannel.aggregate_id) {
                          onAggregateFilter?.(aggregateChannel.aggregate_id)
                        }
                      }}
                    >
                      {sensitiveVisible ? aggregateName : SENSITIVE_MASK}
                    </button>
                    <AggregateUpstreamUpdateTags
                      channels={aggregateChannel.children}
                    />
                  </div>
                  {(sharedURL || aggregateChannel.aggregate_remark) && (
                    <div className='text-muted-foreground flex min-w-0 items-center gap-2 pl-7 text-xs'>
                      {sharedURL && (
                        <span className='truncate font-mono'>
                          {sensitiveVisible ? sharedURL : SENSITIVE_MASK}
                        </span>
                      )}
                      {aggregateChannel.aggregate_remark && (
                        <span className='truncate'>
                          {truncateText(aggregateChannel.aggregate_remark, 32)}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )
          }

          // Regular channel row
          const settings = parseChannelSettings(channel.setting)
          const otherSettings = parseChannelOtherSettings(channel.settings)
          const isPassThrough = settings?.pass_through_body_enabled === true
          const hasParamOverride =
            channel.has_param_override ??
            Boolean(channel.param_override?.trim())

          return (
            <div className='flex max-w-full min-w-0 items-center gap-2'>
              <div className='flex max-w-full min-w-0 flex-col gap-1'>
                <div className='flex max-w-full min-w-0 items-center gap-1.5'>
                  <TruncatedText
                    text={sensitiveVisible ? name : SENSITIVE_MASK}
                    className='font-medium'
                    maxWidth='max-w-full'
                  />
                  <ClientPolicyIndicator policy={otherSettings.client_policy} />
                  {isPassThrough && (
                    <TooltipProvider delay={100}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <AlertTriangle className='h-3.5 w-3.5 flex-shrink-0 text-amber-500' />
                          }
                        />
                        <TooltipContent side='top'>
                          {t(
                            'Request body pass-through is enabled. The request body will be sent directly to the upstream without any conversion.'
                          )}
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}
                  {hasParamOverride && (
                    <TooltipProvider delay={100}>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <SlidersHorizontal
                              aria-label={t('Override request parameters')}
                              className='text-info h-3.5 w-3.5 flex-shrink-0'
                            />
                          }
                        />
                        <TooltipContent side='top'>
                          {t('Override request parameters')}
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}
                  <UpstreamUpdateTags channel={channel} />
                </div>
                {channel.remark && (
                  <TooltipProvider delay={200}>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <span className='text-muted-foreground text-xs' />
                        }
                      >
                        {truncateText(channel.remark, 40)}
                      </TooltipTrigger>
                      <TooltipContent side='bottom' className='max-w-xs'>
                        {channel.remark}
                      </TooltipContent>
                    </Tooltip>
                  </TooltipProvider>
                )}
              </div>
            </div>
          )
        },
        size: 260,
        minSize: 200,
      },

      // Admission monitor summary stays beside the channel identity so it is
      // visible without colliding with the pinned actions column.
      {
        id: 'admission-monitor',
        header: t('Monitor'),
        // Display-only column; the accessor keeps it in the table's View menu
        // so its visibility and position remain user-configurable.
        accessorFn: () => null,
        cell: ({ row }) => {
          const channel = row.original
          if (isTagAggregateRow(channel)) {
            return null
          }
          const parentChannel = row.getParentRow()?.original
          let aggregate: ChannelAggregateRow | undefined
          if (isChannelAggregateRow(channel)) {
            aggregate = channel
          } else if (
            parentChannel !== undefined &&
            isChannelAggregateRow(parentChannel)
          ) {
            aggregate = parentChannel
          }
          const hasAggregateLimits = aggregate
            ? hasAdmissionMonitor({
                rpm_limit: aggregate.aggregate_rpm_limit ?? 0,
                concurrency_limit: aggregate.aggregate_concurrency_limit ?? 0,
                user_rate_limits: aggregate.aggregate_user_rate_limits ?? [],
              })
            : (aggregatesWithAdmissionLimits?.has(channel.aggregate_id ?? 0) ??
              false)
          // Aggregate membership alone is not a reason to show a monitor.
          // Members still show their own monitor when they have their own caps;
          // otherwise they share the monitor only if the aggregate has limits.
          const hasMonitor =
            (isChannelAggregateRow(channel) && hasAggregateLimits) ||
            (!isChannelAggregateRow(channel) &&
              (hasAdmissionMonitor(channel) || hasAggregateLimits))
          if (!hasMonitor) {
            return <span className='text-muted-foreground text-xs'>—</span>
          }

          return <ChannelAdmissionSummaryCell channel={channel} />
        },
        enableSorting: false,
        size: 220,
        minSize: 190,
        meta: { mobileHidden: true },
      },

      {
        accessorKey: 'aggregate_name',
        header: t('Aggregate'),
        cell: ({ row }) => {
          const channel = row.original
          if (isTagAggregateRow(channel) || isChannelAggregateRow(channel)) {
            return null
          }
          return channel.aggregate_name ? (
            <div className='max-w-[12rem]'>
              <TruncatedText text={channel.aggregate_name} />
            </div>
          ) : (
            <span className='text-muted-foreground'>—</span>
          )
        },
        size: 160,
        minSize: 120,
      },

      // Type column
      {
        accessorKey: 'type',
        header: t('Type'),
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)
          const isChannelAggregate = isChannelAggregateRow(row.original)

          if (isTagRow) {
            return (
              <StatusBadge
                label={t('Tag Aggregate')}
                variant='blue'
                size='sm'
                copyable={false}
                className='-ml-1.5'
              />
            )
          }

          if (isChannelAggregate) {
            const aggregateChannel = row.original as ChannelAggregateRow
            const childCount = aggregateChannel.children?.length || 0
            const autoDisabledCount = aggregateChannel.auto_disabled_count || 0
            const channelCountBadge = (
              <StatusBadge
                label={t('{{count}} channels', {
                  count: formatNumber(childCount, locale),
                })}
                variant='neutral'
                size='sm'
                copyable={false}
              />
            )

            return (
              <div className='flex max-w-full min-w-0 items-center gap-1.5'>
                <StatusBadge
                  label={t('Channel Aggregate')}
                  variant='neutral'
                  size='sm'
                  copyable={false}
                />
                {autoDisabledCount > 0 ? (
                  <TooltipProvider delay={100}>
                    <Tooltip>
                      <TooltipTrigger render={<span className='inline-flex' />}>
                        {channelCountBadge}
                      </TooltipTrigger>
                      <TooltipContent side='top'>
                        {t('{{count}} auto-disabled', {
                          count: formatNumber(autoDisabledCount, locale),
                        })}
                      </TooltipContent>
                    </Tooltip>
                  </TooltipProvider>
                ) : (
                  channelCountBadge
                )}
              </div>
            )
          }

          const type = row.getValue('type') as number
          const typeNameKey = getChannelTypeLabel(type)
          const typeName = t(typeNameKey)
          const iconName = getChannelTypeIcon(type)
          const channel = row.original as Channel
          const isMultiKey = isMultiKeyChannel(channel)
          const multiKeyMode = channel.channel_info?.multi_key_mode ?? 'random'
          const MultiKeyModeIcon =
            multiKeyMode === 'random' ? Shuffle : ListOrdered
          const multiKeyTooltip =
            multiKeyMode === 'random'
              ? t('Multi-key: Random rotation')
              : t('Multi-key: Polling rotation')

          const ionetMeta = parseIonetMeta(channel.other_info)
          const isIonet = ionetMeta?.source === 'ionet'
          const deploymentId =
            typeof ionetMeta?.deployment_id === 'string'
              ? ionetMeta?.deployment_id
              : undefined

          return (
            <div className='flex max-w-full min-w-0 items-center gap-2 overflow-hidden'>
              {isMultiKey && (
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <span className='border-border bg-muted text-primary inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-md border' />
                      }
                    >
                      <MultiKeyModeIcon className='h-3 w-3' />
                    </TooltipTrigger>
                    <TooltipContent side='top'>
                      {multiKeyTooltip}
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
              {type === CHANNEL_TYPE_TASK_PLUGIN ? (
                <TaskPluginChannelBadge
                  pluginKey={
                    parseChannelSettings(channel.setting)?.task_plugin_key
                  }
                />
              ) : (
                <TooltipProvider delay={300}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <div className='max-w-full min-w-0 overflow-hidden' />
                      }
                    >
                      <ProviderBadge
                        iconKey={iconName}
                        iconSize={18}
                        label={typeName}
                        colorText={false}
                        copyable={false}
                        showDot={false}
                        className='max-w-full min-w-0 overflow-hidden'
                      />
                    </TooltipTrigger>
                    <TooltipContent side='top'>{typeName}</TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
              {isIonet && (
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <span
                          className='flex cursor-pointer items-center gap-1.5 text-xs font-medium'
                          onClick={(e) => {
                            e.stopPropagation()
                            if (!deploymentId) {
                              return
                            }
                            const targetUrl = `/models/deployments?dFilter=${encodeURIComponent(String(deploymentId))}`
                            window.open(targetUrl, '_blank', 'noopener')
                          }}
                        />
                      }
                    >
                      <StatusBadge
                        label='IO.NET'
                        variant='purple'
                        size='sm'
                        copyable={false}
                        className='cursor-pointer'
                      />
                    </TooltipTrigger>
                    <TooltipContent side='top'>
                      <div className='max-w-xs space-y-1'>
                        <div className='text-xs'>
                          {t('From IO.NET deployment')}
                        </div>
                        {deploymentId && (
                          <div className='text-muted-foreground font-mono text-xs'>
                            {t('Deployment ID')}: {deploymentId}
                          </div>
                        )}
                        <div className='text-muted-foreground text-xs'>
                          {t('Click to open deployment')}
                        </div>
                      </div>
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              )}
            </div>
          )
        },
        filterFn: (row, id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          return value.includes(String(row.getValue(id)))
        },
        size: 220,
        enableSorting: false,
      },

      // Status column
      {
        accessorKey: 'status',
        header: t('Status'),
        meta: { mobileBadge: true },
        cell: ({ row }) => {
          const isTagRow = isTagAggregateRow(row.original)
          const isChannelAggregate = isChannelAggregateRow(row.original)
          const channel = row.original as Channel

          // Tag row: show aggregated status
          if (isTagRow) {
            const tagRow = row.original as TagRow
            const childrenCount = tagRow.children?.length || 0
            const hasEnabled = tagRow.children.some(isChannelEffectivelyEnabled)

            if (hasEnabled) {
              return (
                <StatusBadge
                  label={`Active (${childrenCount})`}
                  variant='success'
                  size='sm'
                  copyable={false}
                  className='-ml-1.5'
                />
              )
            } else {
              return (
                <StatusBadge
                  label={`Inactive (${childrenCount})`}
                  variant='neutral'
                  size='sm'
                  copyable={false}
                  className='-ml-1.5'
                />
              )
            }
          }

          if (isChannelAggregate) {
            const aggRow = channel as ChannelAggregateRow
            const activeCount = aggRow.active_count
            const totalCount = aggRow.children?.length || 0
            const hasEnabled = activeCount > 0
            return (
              <StatusBadge
                label={t(
                  hasEnabled
                    ? 'Active ({{active}}/{{total}})'
                    : 'Inactive ({{active}}/{{total}})',
                  {
                    active: activeCount,
                    total: totalCount,
                  }
                )}
                variant={hasEnabled ? 'success' : 'neutral'}
                size='sm'
                copyable={false}
              />
            )
          }

          // Regular channel row
          const effectiveStatus = getChannelEffectiveStatus(channel)
          const config = CHANNEL_EFFECTIVE_STATUS_CONFIG[effectiveStatus]

          const isMultiKey = isMultiKeyChannel(channel)
          const keySize = channel.channel_info?.multi_key_size ?? 0
          const disabledCount = channel.channel_info?.multi_key_status_list
            ? Object.keys(channel.channel_info.multi_key_status_list).length
            : 0
          const enabledCount = Math.max(0, keySize - disabledCount)
          const label =
            isMultiKey && keySize > 0
              ? `${t(config.label)} (${enabledCount}/${keySize})`
              : t(config.label)

          const disableReasons = channel.disable_reasons ?? []
          let statusReason = disableReasons
            .map((reason) => {
              if (reason.source === 'schedule') {
                return t(
                  SCHEDULE_REASON_LABELS[
                    reason.reason as keyof typeof SCHEDULE_REASON_LABELS
                  ] ?? 'Scheduled Disabled'
                )
              }
              if (reason.source === 'quota_cooldown') {
                const modelLabel = reason.model ? ` (${reason.model})` : ''
                const reasonLabel = reason.reason ? t(reason.reason) : ''
                return `${t('Quota cooldown')}${modelLabel}${reasonLabel ? `: ${reasonLabel}` : ''}`
              }
              if (reason.source === 'manual') {
                return reason.reason
                  ? `${t('Manually disabled')}: ${reason.reason}`
                  : t('Manually disabled')
              }
              if (reason.source === 'automatic') {
                return reason.reason
                  ? `${t('Automatically disabled')}: ${reason.reason}`
                  : t('Automatically disabled')
              }
              return reason.reason || t('Channel disabled')
            })
            .join(' · ')
          let statusTime = ''
          if (
            disableReasons.length === 0 &&
            effectiveStatus === 'auto_disabled'
          ) {
            try {
              const otherInfo = channel.other_info
                ? JSON.parse(channel.other_info)
                : null
              if (otherInfo) {
                statusReason = otherInfo.status_reason || ''
                statusTime = otherInfo.status_time
                  ? formatTimestampToDate(otherInfo.status_time)
                  : ''
              }
            } catch {
              /* empty */
            }
          }
          const nextTransition = disableReasons
            .map((reason) => reason.until)
            .filter(
              (until): until is number => typeof until === 'number' && until > 0
            )
            .sort((a, b) => a - b)[0]
          if (nextTransition) {
            statusTime = formatTimestampToDate(nextTransition)
          }

          if (statusReason || statusTime) {
            return (
              <TooltipProvider delay={100}>
                <Tooltip>
                  <TooltipTrigger render={<span />}>
                    <StatusBadge
                      label={label}
                      variant={config.variant}
                      size='sm'
                      copyable={false}
                    />
                  </TooltipTrigger>
                  <TooltipContent side='top' className='max-w-xs'>
                    <div className='space-y-1 text-xs'>
                      {statusReason && (
                        <div className='wrap-anywhere'>
                          {t('Reason:')} {statusReason}
                        </div>
                      )}
                      {statusTime && (
                        <div>
                          {t('Next status change:')} {statusTime}
                        </div>
                      )}
                    </div>
                  </TooltipContent>
                </Tooltip>
              </TooltipProvider>
            )
          }

          return (
            <StatusBadge
              label={label}
              variant={config.variant}
              size='sm'
              copyable={false}
            />
          )
        },
        filterFn: (row, _id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          let enabled: boolean
          if (isTagAggregateRow(row.original)) {
            enabled = row.original.children.some(isChannelEffectivelyEnabled)
          } else if (isChannelAggregateRow(row.original)) {
            enabled = row.original.active_count > 0
          } else {
            enabled = isChannelEffectivelyEnabled(row.original as Channel)
          }
          if (value.includes('enabled')) {
            return enabled
          }
          if (value.includes('disabled')) {
            return !enabled
          }
          return false
        },
        size: 120,
        enableSorting: false,
      },

      // Models column
      {
        accessorKey: 'models',
        header: t('Models'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const models = row.getValue('models') as string
          const modelArray = parseModelsList(models)
          const channel = row.original
          const channelGroups = parseGroupsList(channel.group || '')
          const disabledEntries = parseDisabledModels(channel.other_info)
          return (
            <BadgeListCell
              items={modelArray.map((model) => {
                const disabledGroups = disabledGroupsForModel(
                  disabledEntries,
                  model,
                  channelGroups
                )
                if (disabledGroups.length === 0) {
                  return (
                    <StatusBadge
                      key={model}
                      label={model}
                      autoColor={model}
                      size='sm'
                      className='font-mono'
                    />
                  )
                }
                const fullyDisabled =
                  channelGroups.length === 0 ||
                  disabledGroups.length >= channelGroups.length
                return (
                  <Tooltip key={model}>
                    <TooltipTrigger
                      render={
                        <StatusBadge
                          label={model}
                          autoColor={model}
                          size='sm'
                          className={
                            fullyDisabled
                              ? 'font-mono line-through'
                              : 'font-mono'
                          }
                        />
                      }
                    />
                    <TooltipContent>
                      {fullyDisabled
                        ? t('Disabled on this channel')
                        : t('Disabled in groups: {{groups}}', {
                            groups: disabledGroups.join(', '),
                          })}
                    </TooltipContent>
                  </Tooltip>
                )
              })}
            />
          )
        },
        size: 200,
        enableSorting: false,
      },

      // Group column
      {
        accessorKey: 'group',
        header: t('Groups'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const group = row.getValue('group') as string
          const groupArray = parseGroupsList(group)
          return (
            <BadgeListCell
              items={groupArray.map((g) => (
                <GroupBadge
                  key={g}
                  group={g}
                  label={sensitiveVisible ? undefined : SENSITIVE_MASK}
                  size='sm'
                />
              ))}
            />
          )
        },
        filterFn: (row, id, value) => {
          if (!value || value.length === 0 || value.includes('all')) {
            return true
          }
          const group = row.getValue(id) as string
          const groupArray = parseGroupsList(group)
          return groupArray.some((g) => value.includes(g))
        },
        size: 150,
        enableSorting: false,
      },

      // Tag column
      {
        accessorKey: 'tag',
        header: t('Tag'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const tag = row.getValue('tag') as string | null
          if (!tag) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }

          return (
            <StatusBadge
              label={tag}
              autoColor={tag}
              size='sm'
              className='-ml-1.5'
            />
          )
        },
        size: 120,
        enableSorting: false,
      },

      // Priority column
      {
        accessorKey: 'priority',
        header: t('Priority'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <PriorityCell channel={row.original} />,
        size: 100,
      },

      // Weight column
      {
        accessorKey: 'weight',
        header: t('Weight'),
        meta: { mobileHidden: true },
        cell: ({ row }) => <WeightCell channel={row.original} />,
        size: 90,
        enableSorting: false,
      },

      // Balance column (Used/Remaining)
      {
        accessorKey: 'balance',
        header: t('Used / Remaining'),
        cell: ({ row }) => <BalanceCell channel={row.original} />,
        size: 180,
      },

      // Response Time column
      {
        accessorKey: 'response_time',
        header: t('Response'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const responseTime = row.getValue('response_time') as number
          const config = getResponseTimeConfig(responseTime)

          return (
            <StatusBadge
              label={formatResponseTime(responseTime, t)}
              variant={config.variant}
              size='sm'
              copyable={false}
              className='-ml-1.5'
            />
          )
        },
        size: 110,
      },

      // Test Time column
      {
        accessorKey: 'test_time',
        header: t('Last Tested'),
        meta: { mobileHidden: true },
        cell: ({ row }) => {
          const testTime = row.getValue('test_time') as number

          // For invalid timestamps, show "Never" badge
          if (!testTime || testTime === 0) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }

          const timeText = formatRelativeTime(testTime, locale)
          const fullDate = formatTimestampToDate(testTime)

          // For valid timestamps, show tooltip with full date
          return (
            <TooltipProvider>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <StatusBadge
                      label={timeText}
                      variant='neutral'
                      size='sm'
                      copyable={false}
                      className='-ml-1.5 cursor-pointer'
                    />
                  }
                />
                <TooltipContent side='top'>
                  <p className='font-mono text-sm'>{fullDate}</p>
                </TooltipContent>
              </Tooltip>
            </TooltipProvider>
          )
        },
        size: 120,
        enableSorting: false,
      },

      // Actions column
      {
        id: 'actions',
        header: () => t('Actions'),
        cell: ({ row }) => {
          // Check if this is a tag row (has children)
          const isTagRow = isTagAggregateRow(row.original)
          const isChannelAggregate = isChannelAggregateRow(row.original)

          if (isTagRow) {
            return (
              <DataTableTagRowActions
                // eslint-disable-next-line @typescript-eslint/no-explicit-any
                row={row as any}
              />
            )
          }

          if (isChannelAggregate) {
            return (
              <DataTableAggregateRowActions
                // eslint-disable-next-line @typescript-eslint/no-explicit-any
                row={row as any}
                onBatchEdit={onBatchEditAggregate}
              />
            )
          }

          return <DataTableRowActions row={row} />
        },
        enableSorting: false,
        enableHiding: false,
        meta: { pinned: 'right' as const },
      },
    ],
    [
      enableSelection,
      t,
      locale,
      sensitiveVisible,
      onAggregateFilter,
      onBatchEditAggregate,
      aggregatesWithAdmissionLimits,
    ]
  )
}
