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
import { GripVertical, Plus, Search } from 'lucide-react'
import type { KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ScrollArea } from '@/components/ui/scroll-area'
import { cn } from '@/lib/utils'

import type { ParamOverrideEditorState } from './param-override-state'
import {
  getModeTagTailwind,
  OPERATION_MODE_LABEL_MAP,
  getOperationSummary,
} from './param-override-utils'

export function ParamOverrideRuleList(props: {
  state: ParamOverrideEditorState
}) {
  const { t } = useTranslation()
  const state = props.state
  const {
    addOperation,
    dragOverOperationId,
    dragOverPosition,
    draggedOperationId,
    filteredOperations,
    handleDragOver,
    handleDragStart,
    handleDrop,
    operationCount,
    operations,
    operationSearch,
    resetDragState,
    selectedOperationId,
    setOperationSearch,
    setSelectedOperationId,
    topOperationModes,
  } = state
  return (
    <div className='flex w-[280px] flex-shrink-0 flex-col border-r'>
      <div className='flex items-center justify-between border-b px-3 py-2'>
        <div className='flex items-center gap-2'>
          <span className='text-sm font-medium'>{t('Rules')}</span>
          <Badge variant='secondary'>
            {operationCount}/{operations.length}
          </Badge>
        </div>
        <Button type='button' variant='ghost' size='sm' onClick={addOperation}>
          <Plus className='h-4 w-4' />
        </Button>
      </div>
      {topOperationModes.length > 0 && (
        <div className='flex flex-wrap gap-1 border-b px-3 py-2'>
          {topOperationModes.map(([mode, count]) => (
            <span
              key={`mode_stat_${mode}`}
              className={cn(
                'inline-flex items-center rounded-md border px-1.5 py-0.5 text-[10px] font-medium',
                getModeTagTailwind(mode)
              )}
            >
              {t(OPERATION_MODE_LABEL_MAP[mode] || mode)} · {count}
            </span>
          ))}
        </div>
      )}
      <div className='px-3 py-2'>
        <div className='relative'>
          <Search className='text-muted-foreground absolute top-2.5 left-2.5 h-3.5 w-3.5' />
          <Input
            value={operationSearch}
            onChange={(event) => setOperationSearch(event.target.value)}
            placeholder={t('Search rules...')}
            className='h-8 pl-8 text-xs'
          />
        </div>
      </div>
      <ScrollArea className='flex-1'>
        <div className='flex flex-col gap-1 px-3 pb-3'>
          {filteredOperations.length === 0 ? (
            <p className='text-muted-foreground py-4 text-center text-xs'>
              {t('No matching rules')}
            </p>
          ) : (
            filteredOperations.map((operation) => {
              const index = operations.findIndex(
                (item) => item.id === operation.id
              )
              const isActive = operation.id === selectedOperationId
              const isDragging = operation.id === draggedOperationId
              const isDropTarget =
                operation.id === dragOverOperationId &&
                draggedOperationId !== '' &&
                draggedOperationId !== operation.id
              return (
                <div
                  key={operation.id}
                  role='button'
                  tabIndex={0}
                  draggable={operations.length > 1}
                  onClick={() => setSelectedOperationId(operation.id)}
                  onDragStart={(event) => handleDragStart(event, operation.id)}
                  onDragOver={(event) => handleDragOver(event, operation.id)}
                  onDrop={(event) => handleDrop(event, operation.id)}
                  onDragEnd={resetDragState}
                  onKeyDown={(event: KeyboardEvent) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault()
                      setSelectedOperationId(operation.id)
                    }
                  }}
                  className={cn(
                    'cursor-pointer rounded-lg border p-2.5 transition-colors',
                    isActive
                      ? 'border-primary bg-primary/5'
                      : 'hover:bg-muted/50',
                    isDragging && 'opacity-50',
                    isDropTarget &&
                      dragOverPosition === 'before' &&
                      'border-t-primary border-t-2',
                    isDropTarget &&
                      dragOverPosition === 'after' &&
                      'border-b-primary border-b-2'
                  )}
                >
                  <div className='flex items-start gap-2'>
                    <GripVertical
                      className={cn(
                        'text-muted-foreground mt-0.5 h-3.5 w-3.5 flex-shrink-0',
                        operations.length > 1 ? 'cursor-grab' : 'cursor-default'
                      )}
                    />
                    <div className='min-w-0 flex-1'>
                      <div className='flex items-center justify-between gap-1'>
                        <span className='text-xs font-semibold'>
                          #{index + 1}
                        </span>
                        <Badge variant='outline' className='text-[10px]'>
                          {operation.conditions.length}
                        </Badge>
                      </div>
                      <p className='text-muted-foreground mt-0.5 line-clamp-1 text-[11px]'>
                        {getOperationSummary(operation, index)}
                      </p>
                      {operation.description.trim() && (
                        <p className='text-muted-foreground mt-0.5 line-clamp-2 text-[10px]'>
                          {operation.description}
                        </p>
                      )}
                      <span
                        className={cn(
                          'mt-1 inline-flex items-center rounded-md border px-1.5 py-0.5 text-[10px] font-medium',
                          getModeTagTailwind(operation.mode || 'set')
                        )}
                      >
                        {t(
                          OPERATION_MODE_LABEL_MAP[operation.mode || 'set'] ||
                            operation.mode ||
                            'set'
                        )}
                      </span>
                    </div>
                  </div>
                </div>
              )
            })
          )}
        </div>
      </ScrollArea>
    </div>
  )
}
