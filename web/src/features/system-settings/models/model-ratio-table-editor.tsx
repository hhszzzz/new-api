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

import type { Table } from '@tanstack/react-table'
import { Copy, Plus } from 'lucide-react'
import type { ReactNode, RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableBulkActions,
  DataTableToolbar,
  DataTablePagination,
  DataTableRow,
  DataTableView,
} from '@/components/data-table'
import { Button } from '@/components/ui/button'
import type {
  ModelPricingEntry,
  ModelPricingPluginVariant,
} from '@/features/model-pricing/api'
import type { BillingUsageSchema } from '@/features/pricing/types'

import type {
  ModelPricingEditorPanelHandle,
  ModelRatioData,
} from './model-pricing-core'
import { ModelPricingIssueSummary } from './model-pricing-issue-alerts'
import {
  ModelPricingEditorPanel,
  ModelPricingSheet,
} from './model-pricing-sheet'
import type { ModelRow } from './model-pricing-snapshots'
import {
  PRICE_ATTENTION_FILTER,
  TASK_PRICING_MODE_FILTER,
} from './model-ratio-table-columns'

export type ModelRatioTableEditorProps = {
  filterMode: 'all' | 'unset'
  attentionCount: number
  showingAttention: boolean
  toolbarVersion: number
  table: Table<ModelRow>
  modeCounts: Record<string, number>
  handleAdd: () => void
  hasRows: boolean
  emptyStateText: string
  editorOpen: boolean
  editData: ModelRatioData | null
  editorPanelRef: RefObject<ModelPricingEditorPanelHandle | null>
  scrollHeader?: ReactNode
  pricingEntry?: ModelPricingEntry
  pluginVariants?: ModelPricingPluginVariant[]
  usageSchema?: BillingUsageSchema
  onSave?: () => void | Promise<void>
  isSaving: boolean
  onEditorDirtyChange: (dirty: boolean) => void
  isMobile: boolean
  sheetOpen: boolean
  onSheetOpenChange: (open: boolean) => void
  onBatchCopy: () => Promise<void>
  onShowAll: () => void
  onReview: () => void
  onEdit: (model: ModelRow) => void
}

export function ModelRatioTableEditor(props: ModelRatioTableEditorProps) {
  const { t } = useTranslation()
  const {
    filterMode,
    attentionCount,
    showingAttention,
    toolbarVersion,
    table,
    modeCounts,
    handleAdd,
    hasRows,
    emptyStateText,
    editorOpen,
    editData,
    editorPanelRef,
    scrollHeader,
    pricingEntry,
    pluginVariants,
    usageSchema,
    onSave,
    isSaving,
    onEditorDirtyChange,
    isMobile,
    sheetOpen,
    onSheetOpenChange,
    onBatchCopy,
    onShowAll,
    onReview,
    onEdit,
  } = props
  return (
    <div className='flex min-h-0 flex-1 flex-col gap-4'>
      {filterMode === 'all' && (
        <ModelPricingIssueSummary
          count={attentionCount}
          showingAttention={showingAttention}
          onShowAll={onShowAll}
          onReview={onReview}
        />
      )}
      <div
        role='region'
        aria-label={t('Model prices')}
        className='grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)] gap-4 md:grid-cols-[minmax(300px,0.72fr)_minmax(520px,1.28fr)] xl:grid-cols-[minmax(320px,0.68fr)_minmax(640px,1.32fr)]'
      >
        <div className='flex min-h-0 min-w-0 flex-col gap-3'>
          <DataTableToolbar
            key={toolbarVersion}
            table={table}
            searchPlaceholder={t('Search models...')}
            searchDebounceMs={250}
            filters={[
              {
                columnId: 'billingMode',
                title: t('Mode'),
                options: [
                  {
                    label: 'Per-token (deprecated)',
                    value: 'per-token',
                    count: modeCounts['per-token'],
                  },
                  {
                    label: 'Per-request (deprecated)',
                    value: 'per-request',
                    count: modeCounts['per-request'],
                  },
                  {
                    label: 'Expression',
                    value: 'tiered_expr',
                    count: modeCounts.tiered_expr,
                  },
                  {
                    label: 'Expression - Task pricing',
                    value: TASK_PRICING_MODE_FILTER,
                    count: modeCounts[TASK_PRICING_MODE_FILTER],
                  },
                ],
              },
              {
                columnId: 'name',
                title: t('Price status'),
                options: [
                  {
                    label: 'Price needs attention',
                    value: PRICE_ATTENTION_FILTER,
                    count: attentionCount,
                  },
                ],
              },
            ]}
            preActions={
              filterMode === 'unset' ? undefined : (
                <Button onClick={handleAdd}>
                  <Plus data-icon='inline-start' />
                  {t('Add model')}
                </Button>
              )
            }
          />

          {!hasRows ? (
            <div className='text-muted-foreground rounded-lg border border-dashed p-8 text-center'>
              {emptyStateText}
            </div>
          ) : (
            <DataTableView
              table={table}
              containerClassName='min-h-0 flex-1 rounded-md'
              tableContainerClassName='h-full'
              tableClassName='min-w-[852px] table-fixed'
              tableHeaderClassName='[&_tr]:border-b-0'
              splitHeaderScrollClassName='h-full'
              bodyContainerClassName='[scrollbar-gutter:stable]'
              splitHeader
              pinnedColumns={[
                {
                  columnId: 'actions',
                  side: 'right',
                },
              ]}
              colgroup={
                <colgroup>
                  <col className='w-9' />
                  <col className='w-[300px]' />
                  <col className='w-[120px]' />
                  <col className='w-[300px]' />
                  <col className='w-auto' />
                </colgroup>
              }
              renderRow={(row, { getCellClassName }) => (
                <DataTableRow
                  key={row.id}
                  row={row}
                  className={
                    editData?.name === row.original.name
                      ? 'bg-muted/45 hover:bg-muted/50 data-[state=selected]:bg-muted group'
                      : 'group'
                  }
                  getColumnClassName={(columnId) =>
                    columnId === 'actions' &&
                    editData?.name === row.original.name
                      ? getCellClassName(columnId, 'bg-muted')
                      : getCellClassName(columnId)
                  }
                  onClick={(event) => {
                    const target = event.target as HTMLElement
                    // Clicks in the portaled row menu bubble here too; Delete
                    // must not reopen the row it just deleted.
                    if (!event.currentTarget.contains(target)) return
                    if (target.closest('button, [role="checkbox"]')) return
                    onEdit(row.original)
                  }}
                />
              )}
            />
          )}

          {hasRows && <DataTablePagination table={table} />}
        </div>

        <div className='hidden min-h-0 min-w-0 md:block'>
          {editorOpen ? (
            <ModelPricingEditorPanel
              ref={editorPanelRef}
              editData={editData}
              scrollHeader={scrollHeader}
              onDirtyChange={onEditorDirtyChange}
              pricingEntry={pricingEntry}
              pluginVariants={pluginVariants}
              usageSchema={usageSchema}
              onSave={onSave}
              isSaving={isSaving}
              className='h-full min-h-0'
            />
          ) : (
            <div className='bg-card text-muted-foreground flex h-full min-h-0 flex-col items-center justify-center gap-3 rounded-xl border border-dashed p-6 text-center'>
              <div className='text-foreground text-base font-medium'>
                {t('Select a model to edit pricing')}
              </div>
              <p className='max-w-sm text-sm'>
                {t(
                  'Use the full-width table to scan prices, then select a row to edit it here.'
                )}
              </p>
              {filterMode !== 'unset' && (
                <Button variant='outline' onClick={handleAdd}>
                  <Plus data-icon='inline-start' />
                  {t('Add model')}
                </Button>
              )}
            </div>
          )}
        </div>
      </div>

      <DataTableBulkActions table={table} entityName={t('model')}>
        <Button size='sm' disabled={!editData} onClick={onBatchCopy}>
          <Copy data-icon='inline-start' />
          {editData
            ? t('Copy {{name}} pricing', { name: editData.name })
            : t('Open a source model first')}
        </Button>
      </DataTableBulkActions>

      {isMobile && (
        <ModelPricingSheet
          ref={editorPanelRef}
          open={sheetOpen}
          onOpenChange={onSheetOpenChange}
          editData={editData}
          scrollHeader={scrollHeader}
          onDirtyChange={onEditorDirtyChange}
          pricingEntry={pricingEntry}
          pluginVariants={pluginVariants}
          usageSchema={usageSchema}
          onSave={onSave}
          isSaving={isSaving}
        />
      )}
    </div>
  )
}
