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
import { useQueryClient } from '@tanstack/react-query'
import type { Row } from '@tanstack/react-table'
import {
  Edit,
  Plus,
  Pencil,
  Power,
  PowerOff,
  Play,
  AlertTriangle,
  RotateCcw,
  RefreshCw,
  Unlink,
  Trash2,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import {
  handleBatchEnable,
  handleBatchDisable,
  handleTestAggregateChannels,
  handleUpdateAggregateBalance,
  handleDetachAggregateChannels,
  handleDeleteChannelAggregate,
  type ChannelAggregateRow,
} from '../lib'
import { CHANNEL_STATUS } from '../constants'
import { useChannels } from './channels-provider'

interface DataTableAggregateRowActionsProps {
  row: Row<ChannelAggregateRow>
  onBatchEdit?: (ids: number[]) => void
}

export function DataTableAggregateRowActions(
  props: DataTableAggregateRowActionsProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { setOpen, setCurrentAggregateId, setPrefillAggregateId } =
    useChannels()
  const [detachConfirmOpen, setDetachConfirmOpen] = useState(false)
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)

  const aggregate = props.row.original
  const aggregateId = aggregate.aggregate_id
  if (!aggregateId || aggregateId <= 0) {
    return null
  }

  const children = aggregate.children || []
  const childIds = children.map((child) => child.id)
  const autoDisabledIds = children
    .filter(
      (child) =>
        child.status === CHANNEL_STATUS.AUTO_DISABLED ||
        child.effective_status === 'auto_disabled'
    )
    .map((child) => child.id)

  const handleEditAggregate = () => {
    setCurrentAggregateId(aggregateId)
    setOpen('channel-aggregates')
  }

  const handleAddChildChannel = () => {
    setPrefillAggregateId(aggregateId)
    setOpen('create-channel')
  }

  return (
    <div className='-ml-1.5 flex items-center gap-1'>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant='ghost'
              size='icon-sm'
              onClick={handleEditAggregate}
              aria-label={t('Edit Aggregate')}
            />
          }
        >
          <Edit />
        </TooltipTrigger>
        <TooltipContent>{t('Edit Aggregate')}</TooltipContent>
      </Tooltip>

      <DataTableRowActionMenu ariaLabel={t('Open menu')}>
        <DropdownMenuItem onClick={handleEditAggregate}>
          {t('Edit Aggregate')}
          <DropdownMenuShortcut>
            <Edit size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuItem onClick={handleAddChildChannel}>
          {t('Add Child Channel')}
          <DropdownMenuShortcut>
            <Plus size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        {props.onBatchEdit && childIds.length > 0 && (
          <DropdownMenuItem onClick={() => props.onBatchEdit?.(childIds)}>
            {t('Batch Edit Children')}
            <DropdownMenuShortcut>
              <Pencil size={16} />
            </DropdownMenuShortcut>
          </DropdownMenuItem>
        )}

        <DropdownMenuSeparator />

        <DropdownMenuItem
          disabled={childIds.length === 0}
          onClick={() => void handleBatchEnable(childIds, queryClient)}
        >
          {t('Enable All')}
          <DropdownMenuShortcut>
            <Power size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuItem
          disabled={childIds.length === 0}
          onClick={() => void handleBatchDisable(childIds, queryClient)}
        >
          {t('Disable All')}
          <DropdownMenuShortcut>
            <PowerOff size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuItem
          disabled={childIds.length === 0}
          onClick={() =>
            void handleTestAggregateChannels(childIds, queryClient)
          }
        >
          {t('Test All Channels')}
          <DropdownMenuShortcut>
            <Play size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        {autoDisabledIds.length > 0 && (
          <>
            <DropdownMenuItem
              onClick={() =>
                void handleTestAggregateChannels(autoDisabledIds, queryClient)
              }
            >
              {t('Test Auto-Disabled ({{count}})', {
                count: autoDisabledIds.length,
              })}
              <DropdownMenuShortcut>
                <AlertTriangle size={16} />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuItem
              onClick={() =>
                void handleBatchEnable(autoDisabledIds, queryClient)
              }
            >
              {t('Recover Auto-Disabled ({{count}})', {
                count: autoDisabledIds.length,
              })}
              <DropdownMenuShortcut>
                <RotateCcw size={16} />
              </DropdownMenuShortcut>
            </DropdownMenuItem>
          </>
        )}

        <DropdownMenuItem
          disabled={childIds.length === 0}
          onClick={() =>
            void handleUpdateAggregateBalance(childIds, queryClient)
          }
        >
          {t('Refresh Balance')}
          <DropdownMenuShortcut>
            <RefreshCw size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuSeparator />

        <DropdownMenuItem
          disabled={childIds.length === 0}
          onClick={() => setDetachConfirmOpen(true)}
        >
          {t('Detach All Children')}
          <DropdownMenuShortcut>
            <Unlink size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuItem
          variant='destructive'
          onClick={() => setDeleteConfirmOpen(true)}
        >
          {t('Delete Aggregate')}
          <DropdownMenuShortcut>
            <Trash2 size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
      </DataTableRowActionMenu>

      <ConfirmDialog
        open={detachConfirmOpen}
        onOpenChange={setDetachConfirmOpen}
        title={t('Detach All Children')}
        desc={t(
          'This will detach all {{count}} channel(s) from "{{name}}". Inherited settings will be materialized to each channel. Continue?',
          {
            count: childIds.length,
            name: aggregate.aggregate_name || `#${aggregateId}`,
          }
        )}
        confirmText={t('Detach')}
        handleConfirm={() => {
          void handleDetachAggregateChannels(childIds, queryClient)
          setDetachConfirmOpen(false)
        }}
      />

      <ConfirmDialog
        open={deleteConfirmOpen}
        onOpenChange={setDeleteConfirmOpen}
        destructive
        title={t('Delete Aggregate')}
        desc={t(
          'Delete aggregate "{{name}}"? All child channels will be unlinked and keep their effective settings.',
          {
            name: aggregate.aggregate_name || `#${aggregateId}`,
          }
        )}
        confirmText={t('Delete')}
        handleConfirm={() => {
          void handleDeleteChannelAggregate(aggregateId, queryClient)
          setDeleteConfirmOpen(false)
        }}
      />
    </div>
  )
}
